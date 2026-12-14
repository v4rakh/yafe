package queue

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestQueue(t *testing.T) (*JobQueue, *registry.FileFlowRegistry) {
	t.Helper()
	tmpDir := t.TempDir()

	flowsDir := filepath.Join(tmpDir, "flows")
	queueDir := filepath.Join(tmpDir, "queue")

	reg, err := registry.NewFileFlowRegistry(flowsDir)
	require.NoError(t, err)

	store, err := NewFileStore(queueDir)
	require.NoError(t, err)
	q := New(store, reg, CleanupConfig{})

	return q, reg
}

func setupTestQueueWithCleanup(t *testing.T, cleanup CleanupConfig) (*JobQueue, *registry.FileFlowRegistry) {
	t.Helper()
	tmpDir := t.TempDir()

	flowsDir := filepath.Join(tmpDir, "flows")
	queueDir := filepath.Join(tmpDir, "queue")

	reg, err := registry.NewFileFlowRegistry(flowsDir)
	require.NoError(t, err)

	store, err := NewFileStore(queueDir)
	require.NoError(t, err)
	q := New(store, reg, cleanup)

	return q, reg
}

func addTestFlow(t *testing.T, reg *registry.FileFlowRegistry, name string) {
	t.Helper()
	content := []byte("runs-on: host\nsteps:\n  - cmd: echo test\n    kind: shell")
	require.NoError(t, reg.Add(t.Context(), name, content))
}

func TestNewFileStore(t *testing.T) {
	t.Run("creates queue directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		queueDir := filepath.Join(tmpDir, "queue")
		store, err := NewFileStore(queueDir)

		require.NoError(t, err)
		assert.NotNil(t, store)

		// Verify status directories exist
		for _, status := range JobStatusValues() {
			assert.DirExists(t, filepath.Join(queueDir, status.String()))
		}
	})
}

func TestFileQueue_Enqueue(t *testing.T) {
	t.Run("creates job in pending directory", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, err := q.Enqueue(t.Context(), "myflow", nil)

		require.NoError(t, err)
		require.NotNil(t, job)
		assert.NotEmpty(t, job.ID)
		assert.Equal(t, "myflow", job.Flow)
		assert.NotZero(t, job.CreatedAt)
		assert.Nil(t, job.StartedAt)
		assert.Nil(t, job.EndedAt)
	})

	t.Run("stores inputs", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")
		inputs := map[string]string{"key1": "value1", "key2": "value2"}

		job, err := q.Enqueue(t.Context(), "myflow", inputs)

		require.NoError(t, err)
		assert.Equal(t, inputs, job.Inputs)
	})

	t.Run("returns error for nonexistent flow", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		job, err := q.Enqueue(t.Context(), "nonexistent", nil)

		require.Error(t, err)
		assert.ErrorIs(t, err, registry.ErrFlowNotFound)
		assert.Nil(t, job)
	})

	t.Run("returns error for invalid flow name", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		job, err := q.Enqueue(t.Context(), "invalid/name", nil)

		require.Error(t, err)
		assert.ErrorIs(t, err, registry.ErrInvalidFlowName)
		assert.Nil(t, job)
	})

	t.Run("rejects whitespace around flow name", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		_, err := q.Enqueue(t.Context(), "  myflow  ", nil)

		assert.ErrorIs(t, err, registry.ErrInvalidFlowName)
	})
}

func TestValidateInputs(t *testing.T) {
	assert.NoError(t, ValidateInputs(map[string]string{"version": "1", "_x2": "y"}))
	for _, inputs := range []map[string]string{
		{"a=b": "c"},
		{"1st": "x"},
		{"my-key": "x"},
		{"env": "a", "ENV": "b"},
	} {
		assert.ErrorIs(t, ValidateInputs(inputs), ErrInvalidInput, inputs)
	}
}

func TestFileQueue_Dequeue(t *testing.T) {
	t.Run("returns nil when queue is empty", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		job, err := q.Dequeue(t.Context())

		require.NoError(t, err)
		assert.Nil(t, job)
	})

	t.Run("returns oldest pending job first", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "flow1")
		addTestFlow(t, reg, "flow2")

		job1, err := q.Enqueue(t.Context(), "flow1", nil)
		require.NoError(t, err)
		time.Sleep(10 * time.Millisecond) // Ensure different timestamps
		_, err = q.Enqueue(t.Context(), "flow2", nil)
		require.NoError(t, err)

		dequeued, err := q.Dequeue(t.Context())

		require.NoError(t, err)
		require.NotNil(t, dequeued)
		assert.Equal(t, job1.ID, dequeued.ID)
	})

	t.Run("sets aside unreadable job files", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")
		job, err := q.Enqueue(t.Context(), "myflow", nil)
		require.NoError(t, err)
		broken := filepath.Join(q.store.(*FileStore).baseDir, JobStatusPending.String(), "0-deadbeef.json")
		require.NoError(t, os.WriteFile(broken, nil, 0600))

		dequeued, err := q.Dequeue(t.Context())

		require.NoError(t, err)
		require.NotNil(t, dequeued)
		assert.Equal(t, job.ID, dequeued.ID)
		assert.FileExists(t, broken+invalidSuffix)
	})

	t.Run("moves job to running status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, err := q.Enqueue(t.Context(), "myflow", nil)
		require.NoError(t, err)

		dequeued, err := q.Dequeue(t.Context())
		require.NoError(t, err)

		// Verify job is now in running
		foundJob, status, err := q.GetJob(t.Context(), job.ID)
		require.NoError(t, err)
		assert.Equal(t, JobStatusRunning, status)
		assert.NotNil(t, foundJob.StartedAt)
		assert.Equal(t, dequeued.ID, foundJob.ID)
	})

	t.Run("subsequent dequeue returns next job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "flow1")
		addTestFlow(t, reg, "flow2")

		_, err := q.Enqueue(t.Context(), "flow1", nil)
		require.NoError(t, err)
		time.Sleep(10 * time.Millisecond)
		job2, err := q.Enqueue(t.Context(), "flow2", nil)
		require.NoError(t, err)

		// Dequeue first job
		_, err = q.Dequeue(t.Context())
		require.NoError(t, err)

		// Dequeue second job
		dequeued, err := q.Dequeue(t.Context())
		require.NoError(t, err)
		assert.Equal(t, job2.ID, dequeued.ID)
	})
}

func TestFileQueue_MarkDone(t *testing.T) {
	t.Run("moves job to done status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, err := q.Enqueue(t.Context(), "myflow", nil)
		require.NoError(t, err)

		job, err = q.Dequeue(t.Context())
		require.NoError(t, err)

		err = q.MarkDone(t.Context(), job, 0)
		require.NoError(t, err)

		// Verify job is now done
		foundJob, status, err := q.GetJob(t.Context(), job.ID)
		require.NoError(t, err)
		assert.Equal(t, JobStatusDone, status)
		assert.NotNil(t, foundJob.EndedAt)
		assert.NotNil(t, foundJob.ExitCode)
		assert.Equal(t, 0, *foundJob.ExitCode)
	})

	t.Run("stores non-zero exit code", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())

		err := q.MarkDone(t.Context(), job, 42)
		require.NoError(t, err)

		foundJob, _, _ := q.GetJob(t.Context(), job.ID)
		assert.Equal(t, 42, *foundJob.ExitCode)
	})
}

func TestFileQueue_MarkFailed(t *testing.T) {
	t.Run("moves job to failed status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())

		err := q.MarkFailed(t.Context(), job, 1, "something went wrong")
		require.NoError(t, err)

		foundJob, status, err := q.GetJob(t.Context(), job.ID)
		require.NoError(t, err)
		assert.Equal(t, JobStatusFailed, status)
		assert.NotNil(t, foundJob.EndedAt)
		assert.Equal(t, 1, *foundJob.ExitCode)
		assert.Equal(t, "something went wrong", foundJob.Error)
	})
}

func TestFileQueue_ListJobs(t *testing.T) {
	t.Run("returns empty list when no jobs", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		jobs, err := q.ListJobs(t.Context(), JobStatusPending)

		require.NoError(t, err)
		assert.Empty(t, jobs)
	})

	t.Run("returns jobs sorted by created_at ascending", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job1, _ := q.Enqueue(t.Context(), "myflow", nil)
		time.Sleep(10 * time.Millisecond)
		job2, _ := q.Enqueue(t.Context(), "myflow", nil)
		time.Sleep(10 * time.Millisecond)
		job3, _ := q.Enqueue(t.Context(), "myflow", nil)

		jobs, err := q.ListJobs(t.Context(), JobStatusPending)

		require.NoError(t, err)
		require.Len(t, jobs, 3)
		assert.Equal(t, job1.ID, jobs[0].ID)
		assert.Equal(t, job2.ID, jobs[1].ID)
		assert.Equal(t, job3.ID, jobs[2].ID)
	})

	t.Run("filters by status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		// Create jobs in different statuses
		_, _ = q.Enqueue(t.Context(), "myflow", nil)
		job2, _ := q.Enqueue(t.Context(), "myflow", nil)
		job2, _ = q.Dequeue(t.Context())     // Move to running
		_ = q.MarkDone(t.Context(), job2, 0) // Move to done

		pendingJobs, err := q.ListJobs(t.Context(), JobStatusPending)
		require.NoError(t, err)
		// One was dequeued, so one remains
		assert.Len(t, pendingJobs, 1)

		doneJobs, err := q.ListJobs(t.Context(), JobStatusDone)
		require.NoError(t, err)
		assert.Len(t, doneJobs, 1)
		assert.Equal(t, job2.ID, doneJobs[0].ID)
	})
}

func TestFileQueue_GetJob(t *testing.T) {
	t.Run("finds job in pending status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)

		found, status, err := q.GetJob(t.Context(), job.ID)

		require.NoError(t, err)
		assert.Equal(t, JobStatusPending, status)
		assert.Equal(t, job.ID, found.ID)
	})

	t.Run("finds job in running status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())

		found, status, err := q.GetJob(t.Context(), job.ID)

		require.NoError(t, err)
		assert.Equal(t, JobStatusRunning, status)
		assert.Equal(t, job.ID, found.ID)
	})

	t.Run("finds job in done status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkDone(t.Context(), job, 0)

		found, status, err := q.GetJob(t.Context(), job.ID)

		require.NoError(t, err)
		assert.Equal(t, JobStatusDone, status)
		assert.Equal(t, job.ID, found.ID)
	})

	t.Run("finds job in failed status", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkFailed(t.Context(), job, 1, "error")

		found, status, err := q.GetJob(t.Context(), job.ID)

		require.NoError(t, err)
		assert.Equal(t, JobStatusFailed, status)
		assert.Equal(t, job.ID, found.ID)
	})

	t.Run("returns error for nonexistent job", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		_, _, err := q.GetJob(t.Context(), "nonexistent")

		require.Error(t, err)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})
}

func TestFileQueue_DeleteJob(t *testing.T) {
	t.Run("deletes pending job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)

		err := q.DeleteJob(t.Context(), job.ID)

		require.NoError(t, err)

		_, _, err = q.GetJob(t.Context(), job.ID)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})

	t.Run("refuses running job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())

		err := q.DeleteJob(t.Context(), job.ID)

		require.ErrorIs(t, err, ErrJobRunning)
		_, status, err := q.GetJob(t.Context(), job.ID)
		require.NoError(t, err)
		assert.Equal(t, JobStatusRunning, status)
	})

	t.Run("deleted running job does not reappear when finished", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		_, _ = q.Enqueue(t.Context(), "myflow", nil)
		job, _ := q.Dequeue(t.Context())
		require.NoError(t, q.store.Delete(t.Context(), job, JobStatusRunning))

		err := q.MarkDone(t.Context(), job, 0)

		require.ErrorIs(t, err, ErrJobNotFound)
		_, _, err = q.GetJob(t.Context(), job.ID)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})

	t.Run("deletes done job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkDone(t.Context(), job, 0)

		err := q.DeleteJob(t.Context(), job.ID)

		require.NoError(t, err)
		_, _, err = q.GetJob(t.Context(), job.ID)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})

	t.Run("deletes job whose file name does not match created_at", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		pendingDir := filepath.Join(q.store.(*FileStore).baseDir, JobStatusPending.String())
		entries, err := os.ReadDir(pendingDir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.NoError(t, os.Rename(
			filepath.Join(pendingDir, entries[0].Name()),
			filepath.Join(pendingDir, "1-"+job.ID+".json"),
		))

		require.NoError(t, q.DeleteJob(t.Context(), job.ID))
		_, _, err = q.GetJob(t.Context(), job.ID)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})

	t.Run("returns error for nonexistent job", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		err := q.DeleteJob(t.Context(), "nonexistent")

		require.Error(t, err)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})
}

func TestFileQueue_Cleanup(t *testing.T) {
	t.Run("removes old done jobs", func(t *testing.T) {
		q, reg := setupTestQueueWithCleanup(t, CleanupConfig{
			DoneRetention: 1 * time.Millisecond,
		})
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkDone(t.Context(), job, 0)

		// Wait for retention period
		time.Sleep(10 * time.Millisecond)

		cleaned, err := q.RunCleanup(t.Context())

		require.NoError(t, err)
		assert.Equal(t, 1, cleaned)

		// Verify job is gone
		_, _, err = q.GetJob(t.Context(), job.ID)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})

	t.Run("removes old failed jobs", func(t *testing.T) {
		q, reg := setupTestQueueWithCleanup(t, CleanupConfig{
			FailedRetention: 1 * time.Millisecond,
		})
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkFailed(t.Context(), job, 1, "error")

		// Wait for retention period
		time.Sleep(10 * time.Millisecond)

		cleaned, err := q.RunCleanup(t.Context())

		require.NoError(t, err)
		assert.Equal(t, 1, cleaned)

		_, _, err = q.GetJob(t.Context(), job.ID)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})

	t.Run("keeps recent jobs", func(t *testing.T) {
		q, reg := setupTestQueueWithCleanup(t, CleanupConfig{
			DoneRetention: 1 * time.Hour,
		})
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkDone(t.Context(), job, 0)

		cleaned, err := q.RunCleanup(t.Context())

		require.NoError(t, err)
		assert.Equal(t, 0, cleaned)

		// Job should still exist
		_, _, err = q.GetJob(t.Context(), job.ID)
		require.NoError(t, err)
	})

	t.Run("does nothing when cleanup not configured", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkDone(t.Context(), job, 0)

		cleaned, err := q.RunCleanup(t.Context())

		require.NoError(t, err)
		assert.Equal(t, 0, cleaned)
	})
}

func TestFileQueue_CleanupEnabled(t *testing.T) {
	t.Run("returns false when no retention configured", func(t *testing.T) {
		q, _ := setupTestQueue(t)
		assert.False(t, q.CleanupEnabled())
	})

	t.Run("returns true when done retention configured", func(t *testing.T) {
		q, _ := setupTestQueueWithCleanup(t, CleanupConfig{
			DoneRetention: 1 * time.Hour,
		})
		assert.True(t, q.CleanupEnabled())
	})

	t.Run("returns true when failed retention configured", func(t *testing.T) {
		q, _ := setupTestQueueWithCleanup(t, CleanupConfig{
			FailedRetention: 1 * time.Hour,
		})
		assert.True(t, q.CleanupEnabled())
	})
}

func TestFileQueue_LogFile(t *testing.T) {
	t.Run("returns correct log file path", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		logPath := logFile(q, "abc123")

		assert.Contains(t, logPath, "logs")
		assert.Contains(t, logPath, "abc123.log")
	})
}

func TestFileQueue_GetJobLogs(t *testing.T) {
	t.Run("returns log contents", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)

		// Write some log content
		logPath := logFile(q, job.ID)
		require.NoError(t, writeTestFile(logPath, "test log output\n"))

		logs, err := q.GetJobLogs(t.Context(), job.ID)

		require.NoError(t, err)
		assert.Equal(t, "test log output\n", string(logs))
	})

	t.Run("returns error for nonexistent log", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		_, err := q.GetJobLogs(t.Context(), "nonexistent")

		require.Error(t, err)
		assert.ErrorIs(t, err, ErrJobNotFound)
	})
}

func TestFileQueue_DeleteJob_RemovesLogs(t *testing.T) {
	t.Run("deletes log file when job is deleted", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)

		// Write a log file
		logPath := logFile(q, job.ID)
		require.NoError(t, writeTestFile(logPath, "test log"))
		assert.FileExists(t, logPath)

		err := q.DeleteJob(t.Context(), job.ID)
		require.NoError(t, err)

		// Log file should be deleted
		assert.NoFileExists(t, logPath)
	})
}

func TestFileQueue_Cleanup_RemovesLogs(t *testing.T) {
	t.Run("removes log files during cleanup", func(t *testing.T) {
		q, reg := setupTestQueueWithCleanup(t, CleanupConfig{
			DoneRetention: 1 * time.Millisecond,
		})
		addTestFlow(t, reg, "myflow")

		job, _ := q.Enqueue(t.Context(), "myflow", nil)
		job, _ = q.Dequeue(t.Context())
		_ = q.MarkDone(t.Context(), job, 0)

		// Write a log file
		logPath := logFile(q, job.ID)
		require.NoError(t, writeTestFile(logPath, "test log"))
		assert.FileExists(t, logPath)

		// Wait for retention period
		time.Sleep(10 * time.Millisecond)

		cleaned, err := q.RunCleanup(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 1, cleaned)

		// Log file should be deleted
		assert.NoFileExists(t, logPath)
	})
}

func writeTestFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0644)
}

func logFile(q *JobQueue, jobID string) string {
	return q.store.(*FileStore).LogFile(jobID)
}

func TestFileQueue_DeleteJob_ConcurrentMarkDone(t *testing.T) {
	q, reg := setupTestQueue(t)
	addTestFlow(t, reg, "myflow")

	for range 200 {
		_, err := q.Enqueue(t.Context(), "myflow", nil)
		require.NoError(t, err)
		job, err := q.Dequeue(t.Context())
		require.NoError(t, err)

		var wg sync.WaitGroup
		var deleteErr error
		wg.Go(func() { deleteErr = q.store.Delete(t.Context(), job, JobStatusRunning) })
		wg.Go(func() { _ = q.MarkDone(t.Context(), job, 0) })
		wg.Wait()

		// Either may win, but a successful delete must not be undone
		if deleteErr == nil {
			_, _, err := q.GetJob(t.Context(), job.ID)
			require.ErrorIs(t, err, ErrJobNotFound, "deleted job %s reappeared", job.ID)
		}
	}
}

func TestFileQueue_CancelJob(t *testing.T) {
	t.Run("fails pending job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")
		job, _ := q.Enqueue(t.Context(), "myflow", nil)

		require.NoError(t, q.CancelJob(t.Context(), job.ID))

		got, status, err := q.GetJob(t.Context(), job.ID)
		require.NoError(t, err)
		assert.Equal(t, JobStatusFailed, status)
		assert.Equal(t, msgCanceled, got.Error)
		assert.NotNil(t, got.EndedAt)
		next, err := q.Dequeue(t.Context())
		require.NoError(t, err)
		assert.Nil(t, next)
	})

	t.Run("cancels tracked running job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")
		_, _ = q.Enqueue(t.Context(), "myflow", nil)
		job, _ := q.Dequeue(t.Context())
		ctx, cancel := context.WithCancelCause(t.Context())
		defer q.TrackRunning(job.ID, cancel)()

		require.NoError(t, q.CancelJob(t.Context(), job.ID))

		assert.ErrorIs(t, context.Cause(ctx), ErrJobCanceled)
	})

	t.Run("cancels running job tracked afterwards", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")
		_, _ = q.Enqueue(t.Context(), "myflow", nil)
		job, _ := q.Dequeue(t.Context())

		require.NoError(t, q.CancelJob(t.Context(), job.ID))

		ctx, cancel := context.WithCancelCause(t.Context())
		defer q.TrackRunning(job.ID, cancel)()
		assert.ErrorIs(t, context.Cause(ctx), ErrJobCanceled)
	})

	t.Run("refuses finished job", func(t *testing.T) {
		q, reg := setupTestQueue(t)
		addTestFlow(t, reg, "myflow")
		_, _ = q.Enqueue(t.Context(), "myflow", nil)
		job, _ := q.Dequeue(t.Context())
		require.NoError(t, q.MarkDone(t.Context(), job, 0))

		assert.ErrorIs(t, q.CancelJob(t.Context(), job.ID), ErrJobFinished)
	})

	t.Run("returns error for nonexistent job", func(t *testing.T) {
		q, _ := setupTestQueue(t)

		assert.ErrorIs(t, q.CancelJob(t.Context(), "nonexistent"), ErrJobNotFound)
	})
}

func TestFileQueue_FailInterrupted(t *testing.T) {
	q, reg := setupTestQueue(t)
	addTestFlow(t, reg, "myflow")

	running, _ := q.Enqueue(t.Context(), "myflow", nil)
	_, _ = q.Dequeue(t.Context())
	pending, _ := q.Enqueue(t.Context(), "myflow", nil)

	n, err := q.FailInterrupted(t.Context())

	require.NoError(t, err)
	assert.Equal(t, 1, n)
	job, status, err := q.GetJob(t.Context(), running.ID)
	require.NoError(t, err)
	assert.Equal(t, JobStatusFailed, status)
	assert.Equal(t, msgInterrupted, job.Error)
	assert.NotNil(t, job.EndedAt)
	_, status, err = q.GetJob(t.Context(), pending.ID)
	require.NoError(t, err)
	assert.Equal(t, JobStatusPending, status)
}
