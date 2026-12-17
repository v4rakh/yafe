package queue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/engine"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type WorkerConfig struct {
	PollInterval    time.Duration
	CleanupInterval time.Duration
	Workers         int
	// Secrets returns the stored secrets granted to a flow, by name. nil = no secret store
	Secrets func(ctx context.Context, flow string) (map[string]string, error)
	// ToolCleanup prunes the tool cache with every cleanup and returns the removed files and bytes, nil = never
	ToolCleanup func() (int, int64, error)
}

func DefaultWorkerConfig() WorkerConfig {
	return WorkerConfig{
		PollInterval:    time.Second,
		CleanupInterval: time.Hour,
		Workers:         1,
	}
}

type Worker struct {
	queue    Queue
	registry registry.FlowRegistry
	engine   engine.Executor
	config   WorkerConfig
	done     chan struct{}
	wg       sync.WaitGroup
	// stateDirs holds a *sync.Mutex per fixed state-dir, so jobs sharing one don't remove each other's files
	stateDirs sync.Map
}

func NewWorker(q Queue, reg registry.FlowRegistry, e engine.Executor, config WorkerConfig) *Worker {
	return &Worker{
		queue:    q,
		registry: reg,
		engine:   e,
		config:   config,
		done:     make(chan struct{}),
	}
}

// Run starts the worker loops. It blocks until ctx is canceled and the current jobs finish.
func (w *Worker) Run(ctx context.Context) {
	defer close(w.done)

	log.Info().Msgf("Worker started with %d workers, polling every %s", max(w.config.Workers, 1), w.config.PollInterval)

	// Running jobs left by a crash or kill would otherwise stay running forever
	if n, err := w.queue.FailInterrupted(ctx); err != nil {
		log.Error().Err(err).Msg("Failed to mark interrupted jobs as failed")
	} else if n > 0 {
		log.Warn().Int("count", n).Msg("Marked jobs interrupted by the last stop as failed")
	}

	if w.queue.CleanupEnabled() || w.config.ToolCleanup != nil {
		w.wg.Go(func() { w.runCleanup(ctx) })
	}

	for range max(w.config.Workers, 1) {
		w.wg.Go(func() { w.poll(ctx) })
	}

	<-ctx.Done()
	log.Info().Msg("Worker shutting down")
	w.wg.Wait()
}

// poll drains the queue on every tick until ctx is canceled.
func (w *Worker) poll(ctx context.Context) {
	ticker := time.NewTicker(w.config.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.drainQueue(ctx)
		}
	}
}

// Done returns a channel that is closed when the worker has finished.
func (w *Worker) Done() <-chan struct{} {
	return w.done
}

func (w *Worker) drainQueue(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		processed, err := w.processNext(ctx)
		if err != nil {
			log.Error().Err(err).Msg("Error processing job")
			return
		}
		if !processed {
			return // Queue empty
		}
	}
}

func (w *Worker) runCleanup(ctx context.Context) {
	log.Info().Msgf("Cleanup routine started, running every %s", w.config.CleanupInterval)

	w.doCleanup(ctx)

	ticker := time.NewTicker(w.config.CleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.doCleanup(ctx)
		}
	}
}

func (w *Worker) doCleanup(ctx context.Context) {
	if cleaned, err := w.queue.RunCleanup(ctx); err != nil {
		log.Error().Err(err).Msg("Cleanup failed")
	} else if cleaned > 0 {
		log.Info().Int("count", cleaned).Msg("Cleaned up old jobs")
	}

	if w.config.ToolCleanup == nil {
		return
	}
	if removed, freed, err := w.config.ToolCleanup(); err != nil {
		log.Error().Err(err).Msg("Tool cache cleanup failed")
	} else if removed > 0 {
		log.Info().Int("count", removed).Int64("bytes", freed).Msg("Cleaned up unused tool downloads")
	}
}

func (w *Worker) processNext(ctx context.Context) (bool, error) {
	job, err := w.queue.Dequeue(ctx)
	if err != nil {
		return false, fmt.Errorf("dequeue: %w", err)
	}
	if job == nil {
		return false, nil
	}

	// The run continues the trace of the request or schedule which enqueued it
	ctx, span := telemetry.Tracer.Start(telemetry.WithTraceParent(ctx, job.TraceParent), "job",
		trace.WithAttributes(attribute.String("job.id", job.ID), attribute.String("flow", job.Flow)))
	defer span.End()
	// Results must be stored even when shutdown cancels ctx mid-job
	storeCtx := context.WithoutCancel(ctx)
	fail := func(err error) error {
		telemetry.Fail(span, err)
		return w.queue.MarkFailed(storeCtx, job, 1, err.Error())
	}

	log.Info().Ctx(ctx).
		Str("job_id", job.ID).
		Str("flow", job.Flow).
		Msg("Processing job")

	// Deferred after the job is marked, so it can be canceled until then
	jobCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer w.queue.TrackRunning(job.ID, cancel)()

	data, err := w.registry.Get(storeCtx, job.Flow)
	if err != nil {
		log.Error().Ctx(ctx).Err(err).Str("job_id", job.ID).Msg("Failed to read flow")
		return true, fail(err)
	}

	flow, err := w.engine.LoadBytes(data)
	if err != nil {
		log.Error().Ctx(ctx).Err(err).Str("job_id", job.ID).Msg("Failed to load flow")
		return true, fail(err)
	}

	if flow.StateDir != "" {
		mu, _ := w.stateDirs.LoadOrStore(filepath.Clean(flow.StateDir), &sync.Mutex{})
		mu.(*sync.Mutex).Lock()
		defer mu.(*sync.Mutex).Unlock()
	}

	logFile, err := w.queue.CreateLog(storeCtx, job.ID)
	if err != nil {
		log.Error().Ctx(ctx).Err(err).Str("job_id", job.ID).Msg("Failed to create log file")
		return true, fail(fmt.Errorf("creating log file: %w", err))
	}
	defer logFile.Close() //nolint:errcheck

	opts := []engine.RunOption{engine.WithLogWriter(logFile), engine.WithInputs(job.Inputs)}
	if w.config.Secrets != nil {
		stored, err := w.config.Secrets(storeCtx, job.Flow)
		if err != nil {
			log.Error().Ctx(ctx).Err(err).Str("job_id", job.ID).Msg("Failed to read stored secrets")
			return true, fail(fmt.Errorf("reading stored secrets: %w", err))
		}
		opts = append(opts, engine.WithStoredSecrets(stored))
	}

	if err := w.engine.Run(jobCtx, flow, opts...); err != nil {
		if errors.Is(context.Cause(jobCtx), ErrJobCanceled) {
			log.Info().Ctx(ctx).Str("job_id", job.ID).Msg("Job canceled")
			return true, fail(errors.New(msgCanceled))
		}
		log.Error().Ctx(ctx).Err(err).Str("job_id", job.ID).Msg("Flow execution failed")
		return true, fail(err)
	}

	log.Info().Ctx(ctx).Str("job_id", job.ID).Msg("Job completed successfully")
	return true, w.queue.MarkDone(storeCtx, job, 0)
}
