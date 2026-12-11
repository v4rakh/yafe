package queue

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/registry"
	"github.com/rs/zerolog/log"
)

var (
	ErrJobNotFound = errors.New("job not found")
)

type Job struct {
	ID        string            `json:"id"`
	Flow      string            `json:"flow"`
	Inputs    map[string]string `json:"inputs,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	StartedAt *time.Time        `json:"started_at,omitempty"`
	EndedAt   *time.Time        `json:"ended_at,omitempty"`
	Error     string            `json:"error,omitempty"`
	ExitCode  *int              `json:"exit_code,omitempty"`
}

type CleanupConfig struct {
	DoneRetention   time.Duration
	FailedRetention time.Duration
}

// Queue defines the interface for job queue implementations.
type Queue interface {
	Enqueue(flowName string, inputs map[string]string) (*Job, error)
	Dequeue() (*Job, error)
	MarkDone(job *Job, exitCode int) error
	MarkFailed(job *Job, exitCode int, errMsg string) error
	ListJobs(status JobStatus) ([]*Job, error)
	GetJob(jobID string) (*Job, JobStatus, error)
	DeleteJob(jobID string) error
	RunCleanup() (int, error)
	CleanupEnabled() bool
	CreateLog(jobID string) (io.WriteCloser, error)
	GetJobLogs(jobID string) ([]byte, error)
}

// JobQueue implements Queue on top of a JobStore.
type JobQueue struct {
	store    JobStore
	registry registry.FlowRegistry
	cleanup  CleanupConfig
}

// New creates a queue that keeps its jobs in store.
func New(store JobStore, reg registry.FlowRegistry, cleanup CleanupConfig) *JobQueue {
	return &JobQueue{
		store:    store,
		registry: reg,
		cleanup:  cleanup,
	}
}

func (q *JobQueue) Enqueue(flowName string, inputs map[string]string) (*Job, error) {
	flowName = strings.TrimSpace(flowName)
	if err := registry.ValidateFlowName(flowName); err != nil {
		return nil, err
	}

	// Verify flow exists
	if !q.registry.Exists(flowName) {
		return nil, fmt.Errorf("%w: %s", registry.ErrFlowNotFound, flowName)
	}

	job := &Job{
		ID:        generateJobID(),
		Flow:      flowName,
		Inputs:    inputs,
		CreatedAt: time.Now().UTC(),
	}

	if err := q.store.Create(job); err != nil {
		return nil, err
	}

	return job, nil
}

func (q *JobQueue) Dequeue() (*Job, error) {
	return q.store.Claim()
}

func (q *JobQueue) MarkDone(job *Job, exitCode int) error {
	now := time.Now().UTC()
	job.EndedAt = &now
	job.ExitCode = &exitCode

	return q.store.Move(job, JobStatusRunning, JobStatusDone)
}

func (q *JobQueue) MarkFailed(job *Job, exitCode int, errMsg string) error {
	now := time.Now().UTC()
	job.EndedAt = &now
	job.ExitCode = &exitCode
	job.Error = errMsg

	return q.store.Move(job, JobStatusRunning, JobStatusFailed)
}

func (q *JobQueue) ListJobs(status JobStatus) ([]*Job, error) {
	return q.store.List(status)
}

func (q *JobQueue) GetJob(jobID string) (*Job, JobStatus, error) {
	return q.store.Get(jobID)
}

func (q *JobQueue) DeleteJob(jobID string) error {
	job, status, err := q.store.Get(jobID)
	if err != nil {
		return err
	}
	return q.store.Delete(job, status)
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
func (q *JobQueue) RunCleanup() (int, error) {
	var cleaned int

	if q.cleanup.DoneRetention > 0 {
		n, err := q.cleanupStatus(JobStatusDone, q.cleanup.DoneRetention)
		if err != nil {
			return cleaned, fmt.Errorf("cleaning done jobs: %w", err)
		}
		cleaned += n
	}

	if q.cleanup.FailedRetention > 0 {
		n, err := q.cleanupStatus(JobStatusFailed, q.cleanup.FailedRetention)
		if err != nil {
			return cleaned, fmt.Errorf("cleaning failed jobs: %w", err)
		}
		cleaned += n
	}

	return cleaned, nil
}

func (q *JobQueue) cleanupStatus(status JobStatus, retention time.Duration) (int, error) {
	jobs, err := q.store.List(status)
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
		if err := q.store.Delete(job, status); err != nil {
			log.Warn().Err(err).Str("job_id", job.ID).Msg("Failed to remove old job during cleanup")
			continue
		}
		cleaned++
	}

	return cleaned, nil
}

// CleanupEnabled returns true if cleanup is configured.
func (q *JobQueue) CleanupEnabled() bool {
	return q.cleanup.DoneRetention > 0 || q.cleanup.FailedRetention > 0
}

// CreateLog creates or truncates a job's log.
func (q *JobQueue) CreateLog(jobID string) (io.WriteCloser, error) {
	return q.store.CreateLog(jobID)
}

// GetJobLogs returns the contents of a job's log.
func (q *JobQueue) GetJobLogs(jobID string) ([]byte, error) {
	return q.store.ReadLog(jobID)
}
