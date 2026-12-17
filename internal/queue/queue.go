package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/rs/zerolog/log"
)

var (
	ErrJobNotFound  = errors.New("job not found")
	ErrInvalidInput = errors.New("invalid input")
	ErrJobRunning   = errors.New("job is running")
	ErrJobFinished  = errors.New("job already finished")
	// ErrJobCanceled is the cause of a running job's context when it is canceled.
	ErrJobCanceled = errors.New("job canceled")
)

// inputKeyPattern matches keys which can be part of an environment variable name.
var inputKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateInputs checks that every input key becomes a YAFE_INPUT_* variable of its own.
func ValidateInputs(inputs map[string]string) error {
	seen := make(map[string]string, len(inputs))
	for key := range inputs {
		if !inputKeyPattern.MatchString(key) {
			return fmt.Errorf("%w: key %q must contain only letters, digits and underscores", ErrInvalidInput, key)
		}
		upper := strings.ToUpper(key)
		if other, ok := seen[upper]; ok {
			return fmt.Errorf("%w: keys %q and %q are the same variable", ErrInvalidInput, other, key)
		}
		seen[upper] = key
	}
	return nil
}

// msgCanceled is stored on canceled jobs.
const msgCanceled = "canceled"

type Job struct {
	ID        string            `json:"id"`
	Flow      string            `json:"flow"`
	Inputs    map[string]string `json:"inputs,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	StartedAt *time.Time        `json:"started_at,omitempty"`
	EndedAt   *time.Time        `json:"ended_at,omitempty"`
	Error     string            `json:"error,omitempty"`
	ExitCode  *int              `json:"exit_code,omitempty"`
	// TraceParent is the W3C traceparent of the request or schedule which enqueued the job, the parent of its run
	TraceParent string `json:"traceparent,omitempty"`
}

type CleanupConfig struct {
	DoneRetention   time.Duration
	FailedRetention time.Duration
}

// Queue defines the interface for job queue implementations.
type Queue interface {
	Enqueue(ctx context.Context, flowName string, inputs map[string]string) (*Job, error)
	Dequeue(ctx context.Context) (*Job, error)
	MarkDone(ctx context.Context, job *Job, exitCode int) error
	MarkFailed(ctx context.Context, job *Job, exitCode int, errMsg string) error
	ListJobs(ctx context.Context, status JobStatus) ([]*Job, error)
	GetJob(ctx context.Context, jobID string) (*Job, JobStatus, error)
	// DeleteJob removes a job which isn't running, and its log.
	DeleteJob(ctx context.Context, jobID string) error
	// CancelJob fails a pending job, or cancels a running one, which the worker then marks as failed.
	CancelJob(ctx context.Context, jobID string) error
	// TrackRunning lets CancelJob cancel a running job until the returned function is called.
	TrackRunning(jobID string, cancel context.CancelCauseFunc) (untrack func())
	RunCleanup(ctx context.Context) (int, error)
	// FailInterrupted marks all running jobs as failed. Call it only before any worker claims jobs.
	FailInterrupted(ctx context.Context) (int, error)
	CleanupEnabled() bool
	CreateLog(ctx context.Context, jobID string) (io.WriteCloser, error)
	GetJobLogs(ctx context.Context, jobID string) ([]byte, error)
}

// JobQueue implements Queue on top of a JobStore.
type JobQueue struct {
	store    JobStore
	registry registry.FlowRegistry
	cleanup  CleanupConfig

	mu      sync.Mutex
	running map[string]context.CancelCauseFunc
	// canceled holds running jobs canceled before the worker tracked them
	canceled map[string]bool
}

// New creates a queue that keeps its jobs in store.
func New(store JobStore, reg registry.FlowRegistry, cleanup CleanupConfig) *JobQueue {
	return &JobQueue{
		store:    store,
		registry: reg,
		cleanup:  cleanup,
		running:  make(map[string]context.CancelCauseFunc),
		canceled: make(map[string]bool),
	}
}

func (q *JobQueue) Enqueue(ctx context.Context, flowName string, inputs map[string]string) (*Job, error) {
	if err := registry.ValidateFlowName(flowName); err != nil {
		return nil, err
	}
	if err := ValidateInputs(inputs); err != nil {
		return nil, err
	}

	// Verify flow exists
	if !q.registry.Exists(ctx, flowName) {
		return nil, fmt.Errorf("%w: %s", registry.ErrFlowNotFound, flowName)
	}

	job := &Job{
		ID:          generateJobID(),
		Flow:        flowName,
		Inputs:      inputs,
		CreatedAt:   time.Now().UTC(),
		TraceParent: telemetry.TraceParent(ctx),
	}

	if err := q.store.Create(ctx, job); err != nil {
		return nil, err
	}

	return job, nil
}

func (q *JobQueue) Dequeue(ctx context.Context) (*Job, error) {
	return q.store.Claim(ctx)
}

func (q *JobQueue) MarkDone(ctx context.Context, job *Job, exitCode int) error {
	now := time.Now().UTC()
	job.EndedAt = &now
	job.ExitCode = &exitCode

	return q.store.Move(ctx, job, JobStatusRunning, JobStatusDone)
}

func (q *JobQueue) MarkFailed(ctx context.Context, job *Job, exitCode int, errMsg string) error {
	now := time.Now().UTC()
	job.EndedAt = &now
	job.ExitCode = &exitCode
	job.Error = errMsg

	return q.store.Move(ctx, job, JobStatusRunning, JobStatusFailed)
}

func (q *JobQueue) ListJobs(ctx context.Context, status JobStatus) ([]*Job, error) {
	return q.store.List(ctx, status)
}

func (q *JobQueue) GetJob(ctx context.Context, jobID string) (*Job, JobStatus, error) {
	return q.store.Get(ctx, jobID)
}

// DeleteJob deletes a job which isn't running. A pending job claimed or canceled meanwhile is looked up again, it
// never returns to pending.
func (q *JobQueue) DeleteJob(ctx context.Context, jobID string) error {
	job, status, err := q.store.Get(ctx, jobID)
	if err != nil {
		return err
	}
	// Deleting it wouldn't stop it
	if status == JobStatusRunning {
		return ErrJobRunning
	}
	err = q.store.Delete(ctx, job, status)
	if errors.Is(err, ErrJobNotFound) && status == JobStatusPending {
		return q.DeleteJob(ctx, jobID)
	}
	return err
}

// CancelJob cancels a pending or running job. A running job which no worker tracks is either canceled once one does,
// or finished, as workers store the result before they stop tracking a job.
func (q *JobQueue) CancelJob(ctx context.Context, jobID string) error {
	job, status, err := q.store.Get(ctx, jobID)
	if err != nil {
		return err
	}

	switch status {
	case JobStatusPending:
		now := time.Now().UTC()
		job.EndedAt = &now
		job.Error = msgCanceled
		err := q.store.Move(ctx, job, JobStatusPending, JobStatusFailed)
		if errors.Is(err, ErrJobNotFound) {
			// Claimed or deleted meanwhile, a job never returns to pending
			return q.CancelJob(ctx, jobID)
		}
		return err
	case JobStatusRunning:
		q.mu.Lock()
		defer q.mu.Unlock()
		if cancel, ok := q.running[jobID]; ok {
			cancel(ErrJobCanceled)
			return nil
		}
		if _, status, err := q.store.Get(ctx, jobID); err != nil {
			return err
		} else if status != JobStatusRunning {
			return ErrJobFinished
		}
		q.canceled[jobID] = true
		return nil
	case JobStatusDone, JobStatusFailed:
		return ErrJobFinished
	default:
		return fmt.Errorf("unknown job status %q", status)
	}
}

func (q *JobQueue) TrackRunning(jobID string, cancel context.CancelCauseFunc) func() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.canceled[jobID] {
		delete(q.canceled, jobID)
		cancel(ErrJobCanceled)
	}
	q.running[jobID] = cancel
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		delete(q.running, jobID)
	}
}

// generateJobID creates a random job identifier.
// Panics if crypto/rand fails, as this indicates a system-level issue.
func generateJobID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// RunCleanup removes jobs older than the configured retention periods.
// Returns the number of jobs cleaned up.
func (q *JobQueue) RunCleanup(ctx context.Context) (int, error) {
	var cleaned int

	if q.cleanup.DoneRetention > 0 {
		n, err := q.cleanupStatus(ctx, JobStatusDone, q.cleanup.DoneRetention)
		if err != nil {
			return cleaned, fmt.Errorf("cleaning done jobs: %w", err)
		}
		cleaned += n
	}

	if q.cleanup.FailedRetention > 0 {
		n, err := q.cleanupStatus(ctx, JobStatusFailed, q.cleanup.FailedRetention)
		if err != nil {
			return cleaned, fmt.Errorf("cleaning failed jobs: %w", err)
		}
		cleaned += n
	}

	return cleaned, nil
}

func (q *JobQueue) cleanupStatus(ctx context.Context, status JobStatus, retention time.Duration) (int, error) {
	jobs, err := q.store.List(ctx, status)
	if err != nil {
		return 0, err
	}

	cutoff := time.Now().Add(-retention)
	var cleaned int

	for _, job := range jobs {
		// Use EndedAt for cleanup decision
		if job.EndedAt == nil || !job.EndedAt.Before(cutoff) {
			continue
		}
		if err := q.store.Delete(ctx, job, status); err != nil {
			log.Warn().Err(err).Str("job_id", job.ID).Msg("Failed to remove old job during cleanup")
			continue
		}
		cleaned++
	}

	return cleaned, nil
}

// msgInterrupted is stored on jobs that were running when yafe stopped without finishing them.
const msgInterrupted = "interrupted: yafe stopped while the job was running"

func (q *JobQueue) FailInterrupted(ctx context.Context) (int, error) {
	jobs, err := q.store.List(ctx, JobStatusRunning)
	if err != nil {
		return 0, err
	}
	for _, job := range jobs {
		if err := q.MarkFailed(ctx, job, 1, msgInterrupted); err != nil {
			return 0, fmt.Errorf("failing interrupted job %s: %w", job.ID, err)
		}
	}
	return len(jobs), nil
}

// CleanupEnabled returns true if cleanup is configured.
func (q *JobQueue) CleanupEnabled() bool {
	return q.cleanup.DoneRetention > 0 || q.cleanup.FailedRetention > 0
}

// CreateLog creates or truncates a job's log.
func (q *JobQueue) CreateLog(ctx context.Context, jobID string) (io.WriteCloser, error) {
	return q.store.CreateLog(ctx, jobID)
}

// GetJobLogs returns the contents of a job's log.
func (q *JobQueue) GetJobLogs(ctx context.Context, jobID string) ([]byte, error) {
	return q.store.ReadLog(ctx, jobID)
}
