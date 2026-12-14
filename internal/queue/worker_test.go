package queue

import (
	"context"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// blockingExecutor reports each started run and blocks it until release is closed.
type blockingExecutor struct {
	stateDir string
	started  chan struct{}
	release  chan struct{}
}

func (e *blockingExecutor) LoadBytes([]byte) (*engine.Flow, error) {
	return &engine.Flow{StateDir: e.stateDir}, nil
}

func (e *blockingExecutor) Run(ctx context.Context, _ *engine.Flow, _ ...engine.RunOption) error {
	e.started <- struct{}{}
	select {
	case <-e.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestWorker_RunsJobsConcurrently(t *testing.T) {
	q, reg := setupTestQueue(t)
	addTestFlow(t, reg, "myflow")
	for range 2 {
		_, err := q.Enqueue(t.Context(), "myflow", nil)
		require.NoError(t, err)
	}

	e := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	w := NewWorker(q, reg, e, WorkerConfig{PollInterval: 10 * time.Millisecond, CleanupInterval: time.Hour, Workers: 2})
	ctx, cancel := context.WithCancel(t.Context())
	go w.Run(ctx)

	// Both jobs must be running at once, otherwise the second never starts
	for range 2 {
		select {
		case <-e.started:
		case <-time.After(5 * time.Second):
			t.Fatal("jobs did not run concurrently")
		}
	}
	close(e.release)
	cancel()
	<-w.Done()

	done, err := q.ListJobs(t.Context(), JobStatusDone)
	require.NoError(t, err)
	assert.Len(t, done, 2)
}

func TestWorker_SerializesJobsSharingStateDir(t *testing.T) {
	q, reg := setupTestQueue(t)
	addTestFlow(t, reg, "myflow")
	for range 2 {
		_, err := q.Enqueue(t.Context(), "myflow", nil)
		require.NoError(t, err)
	}

	e := &blockingExecutor{stateDir: "/tmp/shared", started: make(chan struct{}), release: make(chan struct{})}
	w := NewWorker(q, reg, e, WorkerConfig{PollInterval: 10 * time.Millisecond, CleanupInterval: time.Hour, Workers: 2})
	ctx, cancel := context.WithCancel(t.Context())
	go w.Run(ctx)

	<-e.started
	select {
	case <-e.started:
		t.Fatal("second job started while the first used the same state-dir")
	case <-time.After(200 * time.Millisecond):
	}
	close(e.release)
	<-e.started // second job runs once the first is done
	cancel()
	<-w.Done()
}

func TestWorker_CancelsRunningJob(t *testing.T) {
	q, reg := setupTestQueue(t)
	addTestFlow(t, reg, "myflow")
	job, err := q.Enqueue(t.Context(), "myflow", nil)
	require.NoError(t, err)

	e := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	w := NewWorker(q, reg, e, WorkerConfig{PollInterval: 10 * time.Millisecond, CleanupInterval: time.Hour, Workers: 1})
	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); <-w.Done() }()
	go w.Run(ctx)

	<-e.started
	require.NoError(t, q.CancelJob(t.Context(), job.ID))

	require.Eventually(t, func() bool {
		_, status, err := q.GetJob(t.Context(), job.ID)
		return err == nil && status == JobStatusFailed
	}, 5*time.Second, 10*time.Millisecond)
	got, _, err := q.GetJob(t.Context(), job.ID)
	require.NoError(t, err)
	assert.Equal(t, msgCanceled, got.Error)
}
