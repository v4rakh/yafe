package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/atomicfile"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/attribute"
)

// invalidSuffix marks pending job files which can't be read, so Claim skips them.
const invalidSuffix = ".invalid"

// JobStore persists jobs and their logs.
type JobStore interface {
	// Create stores a new pending job.
	Create(ctx context.Context, job *Job) error
	// Claim moves the oldest pending job to running and sets its StartedAt.
	// It returns nil if no job is pending. Concurrent callers never claim the same job.
	Claim(ctx context.Context) (*Job, error)
	// Move stores job under status to, removing it from status from.
	Move(ctx context.Context, job *Job, from, to JobStatus) error
	List(ctx context.Context, status JobStatus) ([]*Job, error)
	Get(ctx context.Context, jobID string) (*Job, JobStatus, error)
	// Delete removes job, stored under status, and its log.
	Delete(ctx context.Context, job *Job, status JobStatus) error
	CreateLog(ctx context.Context, jobID string) (io.WriteCloser, error)
	ReadLog(ctx context.Context, jobID string) ([]byte, error)
}

// FileStore is a file-based implementation of JobStore.
// A job's status is the directory its file is in.
type FileStore struct {
	baseDir string
	// mu serializes Move and Delete, which both look up a file and then act on it
	mu sync.Mutex
}

const logsDirName = "logs"

// NewFileStore creates a new file-based job store.
func NewFileStore(baseDir string) (*FileStore, error) {
	// Create queue subdirectories
	for _, status := range JobStatusValues() {
		dir := filepath.Join(baseDir, status.String())
		if err := os.MkdirAll(dir, 0750); err != nil {
			return nil, fmt.Errorf("creating queue directory %s: %w", dir, err)
		}
	}

	// Create logs directory
	logsDir := filepath.Join(baseDir, logsDirName)
	if err := os.MkdirAll(logsDir, 0750); err != nil {
		return nil, fmt.Errorf("creating logs directory %s: %w", logsDir, err)
	}

	return &FileStore{baseDir: baseDir}, nil
}

func (s *FileStore) Create(ctx context.Context, job *Job) (err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.Create", attribute.String("job.id", job.ID),
		attribute.String("flow", job.Flow))
	defer telemetry.EndOperation(span, &err)
	return s.writeJob(JobStatusPending, job)
}

func (s *FileStore) Claim(ctx context.Context) (_ *Job, err error) {
	ctx, span := telemetry.StartOperation(ctx, "jobs.Claim")
	defer telemetry.EndOperation(span, &err)
	pendingDir := filepath.Join(s.baseDir, JobStatusPending.String())
	entries, err := os.ReadDir(pendingDir)
	if err != nil {
		return nil, fmt.Errorf("reading pending directory: %w", err)
	}

	if len(entries) == 0 {
		return nil, nil //nolint:nilnil
	}

	// Sort by filename (timestamp prefix ensures FIFO)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		filename := entry.Name()
		if !strings.HasSuffix(filename, ".json") {
			continue
		}

		job, claimed, err := s.tryClaimJob(ctx, filename)
		if err != nil {
			return nil, err
		}
		if claimed {
			return job, nil
		}
		// Job was claimed by another worker, try next
	}

	return nil, nil //nolint:nilnil
}

// tryClaimJob moves the pending job filename to running. It sets aside a file it can't read, which would otherwise
// block every job after it. Workers race for the job in Move, which only one of them wins.
func (s *FileStore) tryClaimJob(ctx context.Context, filename string) (*Job, bool, error) {
	pendingPath := filepath.Join(s.baseDir, JobStatusPending.String(), filename)

	job, err := s.readJob(JobStatusPending, filename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		log.Error().Err(err).Str("file", pendingPath).Msg("Setting aside unreadable job file")
		if err := os.Rename(pendingPath, pendingPath+invalidSuffix); err != nil {
			return nil, false, fmt.Errorf("setting aside job file: %w", err)
		}
		return nil, false, nil
	}

	// Move to running
	now := time.Now().UTC()
	job.StartedAt = &now
	if err := s.Move(ctx, job, JobStatusPending, JobStatusRunning); err != nil {
		// Canceled or deleted since it was read
		if errors.Is(err, ErrJobNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}

	return job, true, nil
}

func (s *FileStore) List(ctx context.Context, status JobStatus) (_ []*Job, err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.List", attribute.String("job.status", status.String()))
	defer telemetry.EndOperation(span, &err)
	dir := filepath.Join(s.baseDir, status.String())
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s directory: %w", status, err)
	}

	var jobs []*Job
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		job, err := s.readJob(status, entry.Name())
		if err != nil {
			continue // Skip malformed jobs
		}
		jobs = append(jobs, job)
	}

	// Sort by created_at ascending
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].CreatedAt.Before(jobs[j].CreatedAt)
	})

	return jobs, nil
}

func (s *FileStore) Get(ctx context.Context, jobID string) (_ *Job, _ JobStatus, err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.Get", attribute.String("job.id", jobID))
	defer telemetry.EndOperation(span, &err)
	for _, status := range JobStatusValues() {
		name, err := s.findJobFile(status, jobID)
		if err != nil {
			continue
		}
		job, err := s.readJob(status, name)
		if err != nil {
			// File may have been moved to another status directory
			// between ReadDir and readJob - continue searching
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, "", err
		}
		return job, status, nil
	}
	return nil, "", ErrJobNotFound
}

// findJobFile returns the name of jobID's file under status.
func (s *FileStore) findJobFile(status JobStatus, jobID string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(s.baseDir, status.String()))
	if err != nil {
		return "", fmt.Errorf("reading %s directory: %w", status, err)
	}
	for _, entry := range entries {
		// Extract job ID from filename format: <timestamp>-<jobID>.json
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		// Find the ID portion after the timestamp prefix
		dashIdx := strings.Index(name, "-")
		if dashIdx == -1 {
			continue
		}
		if strings.TrimSuffix(name[dashIdx+1:], ".json") == jobID {
			return name, nil
		}
	}
	return "", ErrJobNotFound
}

func (s *FileStore) Delete(ctx context.Context, job *Job, status JobStatus) (err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.Delete", attribute.String("job.id", job.ID),
		attribute.String("job.status", status.String()))
	defer telemetry.EndOperation(span, &err)
	s.mu.Lock()
	defer s.mu.Unlock()

	// Use the name on disk: it need not match the job's CreatedAt
	name, err := s.findJobFile(status, job.ID)
	if err != nil {
		return err
	}
	path := filepath.Join(s.baseDir, status.String(), name)
	if err := os.Remove(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// Moved to another status since findJobFile
			return ErrJobNotFound
		}
		return fmt.Errorf("deleting job file: %w", err)
	}
	// Also remove log file
	if err := os.Remove(s.LogFile(job.ID)); err != nil && !os.IsNotExist(err) {
		log.Warn().Err(err).Str("job_id", job.ID).Msg("Failed to remove job log file")
	}
	return nil
}

func (s *FileStore) jobFilename(job *Job) string {
	return fmt.Sprintf("%d-%s.json", job.CreatedAt.UnixNano(), job.ID)
}

func (s *FileStore) writeJob(status JobStatus, job *Job) error {
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling job: %w", err)
	}

	filename := s.jobFilename(job)
	targetPath := filepath.Join(s.baseDir, status.String(), filename)

	if err := atomicfile.Write(targetPath, data); err != nil {
		return fmt.Errorf("writing job file: %w", err)
	}
	return nil
}

func (s *FileStore) readJob(status JobStatus, filename string) (*Job, error) {
	path := filepath.Join(s.baseDir, status.String(), filename)
	//gosec:disable G304 -- Explicitly allowed to use base location
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading job file: %w", err)
	}

	var job Job
	if err := json.Unmarshal(data, &job); err != nil {
		return nil, fmt.Errorf("unmarshaling job: %w", err)
	}

	return &job, nil
}

// Move updates the job file before renaming it to the new status. Readers so see the new status only with the new
// fields, and a crash leaves the job in one place, at worst with the new fields under the old status.
func (s *FileStore) Move(ctx context.Context, job *Job, from, to JobStatus) (err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.Move", attribute.String("job.id", job.ID),
		attribute.String("job.status", to.String()), attribute.String("job.previous_status", from.String()))
	defer telemetry.EndOperation(span, &err)
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling job: %w", err)
	}

	// Without a source the job was deleted, so it must not reappear under to
	filename, err := s.findJobFile(from, job.ID)
	if err != nil {
		return err
	}
	fromPath := filepath.Join(s.baseDir, from.String(), filename)
	toPath := filepath.Join(s.baseDir, to.String(), filename)

	if err := atomicfile.Write(fromPath, data); err != nil {
		return fmt.Errorf("updating job in %s: %w", from, err)
	}
	if err := os.Rename(fromPath, toPath); err != nil {
		return fmt.Errorf("moving job to %s: %w", to, err)
	}

	return nil
}

// LogFile returns the path to a job's log file.
func (s *FileStore) LogFile(jobID string) string {
	return filepath.Join(s.baseDir, logsDirName, jobID+".log")
}

// CreateLog creates or truncates a job's log file.
func (s *FileStore) CreateLog(ctx context.Context, jobID string) (_ io.WriteCloser, err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.CreateLog", attribute.String("job.id", jobID))
	defer telemetry.EndOperation(span, &err)
	//gosec:disable G304 -- Path is constructed from trusted base directory
	return os.Create(s.LogFile(jobID))
}

// ReadLog returns the contents of a job's log file.
func (s *FileStore) ReadLog(ctx context.Context, jobID string) (_ []byte, err error) {
	_, span := telemetry.StartOperation(ctx, "jobs.ReadLog", attribute.String("job.id", jobID))
	defer telemetry.EndOperation(span, &err)
	logPath := s.LogFile(jobID)
	//gosec:disable G304 -- Path is constructed from trusted base directory
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("reading log file: %w", err)
	}
	return data, nil
}
