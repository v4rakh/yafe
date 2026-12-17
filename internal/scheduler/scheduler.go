package scheduler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// cronParser takes standard cron expressions with 5 fields, and 6 with seconds first.
var cronParser = cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Service defines the interface for schedule management.
type Service interface {
	Create(ctx context.Context, schedule *Schedule) error
	Update(ctx context.Context, schedule *Schedule) error
	Delete(ctx context.Context, name string) error
	Enable(ctx context.Context, name string) error
	Disable(ctx context.Context, name string) error
	List(ctx context.Context) ([]*ScheduleWithNextRun, error)
	Get(ctx context.Context, name string) (*ScheduleWithNextRun, error)
	UpdateFlowReferences(ctx context.Context, oldName, newName string) error
}

// Scheduler manages scheduled job triggers.
type Scheduler struct {
	store    Store
	queue    queue.Queue
	registry registry.FlowRegistry
	cron     *cron.Cron
	// writes serializes changes to schedules, also by firing ones, which would otherwise overwrite each other
	writes  sync.Mutex
	mu      sync.RWMutex
	entries map[string]cron.EntryID // schedule name -> cron entry
}

// New creates a new scheduler.
func New(store Store, q queue.Queue, reg registry.FlowRegistry) *Scheduler {
	return &Scheduler{
		store:    store,
		queue:    q,
		registry: reg,
		cron:     cron.New(cron.WithParser(cronParser)),
		entries:  make(map[string]cron.EntryID),
	}
}

// Start loads all schedules and starts enabled ones.
func (s *Scheduler) Start(ctx context.Context) error {
	schedules, err := s.store.List(ctx)
	if err != nil {
		return fmt.Errorf("loading schedules: %w", err)
	}

	for _, schedule := range schedules {
		if schedule.Enabled {
			if err := s.addEntry(schedule); err != nil {
				log.Warn().
					Err(err).
					Str("schedule", schedule.Name).
					Msg("Failed to start schedule")
			}
		}
	}

	s.cron.Start()
	log.Info().Int("count", len(schedules)).Msg("Scheduler started")

	return nil
}

// Stop gracefully shuts down the scheduler.
func (s *Scheduler) Stop() {
	ctx := s.cron.Stop()
	<-ctx.Done()
	log.Info().Msg("Scheduler stopped")
}

// Create adds a new schedule.
func (s *Scheduler) Create(ctx context.Context, schedule *Schedule) error {
	s.writes.Lock()
	defer s.writes.Unlock()

	if err := ValidateScheduleName(schedule.Name); err != nil {
		return err
	}
	if err := ValidateScheduleType(schedule.Type); err != nil {
		return err
	}
	if err := s.validateExpression(schedule); err != nil {
		return err
	}
	if err := queue.ValidateInputs(schedule.Inputs); err != nil {
		return err
	}
	if !s.registry.Exists(ctx, schedule.Flow) {
		return fmt.Errorf("%w: %s", ErrFlowNotFound, schedule.Flow)
	}

	if s.store.Exists(ctx, schedule.Name) {
		return fmt.Errorf("%w: %s", ErrScheduleExists, schedule.Name)
	}

	schedule.CreatedAt = time.Now().UTC()

	if err := s.store.Save(ctx, schedule); err != nil {
		return err
	}

	if schedule.Enabled {
		if err := s.addEntry(schedule); err != nil {
			return err
		}
	}

	log.Info().
		Str("schedule", schedule.Name).
		Str("flow", schedule.Flow).
		Str("type", string(schedule.Type)).
		Bool("enabled", schedule.Enabled).
		Msg("Schedule created")

	return nil
}

// Update modifies an existing schedule.
func (s *Scheduler) Update(ctx context.Context, schedule *Schedule) error {
	s.writes.Lock()
	defer s.writes.Unlock()

	if err := ValidateScheduleName(schedule.Name); err != nil {
		return err
	}
	if err := ValidateScheduleType(schedule.Type); err != nil {
		return err
	}
	if err := s.validateExpression(schedule); err != nil {
		return err
	}
	if err := queue.ValidateInputs(schedule.Inputs); err != nil {
		return err
	}
	if !s.registry.Exists(ctx, schedule.Flow) {
		return fmt.Errorf("%w: %s", ErrFlowNotFound, schedule.Flow)
	}

	existing, err := s.store.Get(ctx, schedule.Name)
	if err != nil {
		return err
	}

	// Preserve creation time and last run
	schedule.CreatedAt = existing.CreatedAt
	schedule.LastRunAt = existing.LastRunAt

	if err := s.store.Save(ctx, schedule); err != nil {
		return err
	}

	s.removeEntry(schedule.Name)
	if schedule.Enabled {
		if err := s.addEntry(schedule); err != nil {
			return err
		}
	}

	log.Info().
		Str("schedule", schedule.Name).
		Msg("Schedule updated")

	return nil
}

// Delete removes a schedule.
func (s *Scheduler) Delete(ctx context.Context, name string) error {
	s.writes.Lock()
	defer s.writes.Unlock()

	if err := ValidateScheduleName(name); err != nil {
		return err
	}

	if err := s.store.Delete(ctx, name); err != nil {
		return err
	}
	s.removeEntry(name)

	log.Info().Str("schedule", name).Msg("Schedule deleted")
	return nil
}

// Enable starts a disabled schedule.
func (s *Scheduler) Enable(ctx context.Context, name string) error {
	s.writes.Lock()
	defer s.writes.Unlock()

	schedule, err := s.store.Get(ctx, name)
	if err != nil {
		return err
	}

	if schedule.Enabled {
		return nil // Already enabled
	}

	schedule.Enabled = true
	if err := s.store.Save(ctx, schedule); err != nil {
		return err
	}

	if err := s.addEntry(schedule); err != nil {
		return err
	}

	log.Info().Str("schedule", name).Msg("Schedule enabled")
	return nil
}

// Disable stops an enabled schedule.
func (s *Scheduler) Disable(ctx context.Context, name string) error {
	s.writes.Lock()
	defer s.writes.Unlock()

	schedule, err := s.store.Get(ctx, name)
	if err != nil {
		return err
	}

	if !schedule.Enabled {
		return nil // Already disabled
	}

	schedule.Enabled = false
	if err := s.store.Save(ctx, schedule); err != nil {
		return err
	}
	s.removeEntry(name)

	log.Info().Str("schedule", name).Msg("Schedule disabled")
	return nil
}

// List returns all schedules with computed next run times.
func (s *Scheduler) List(ctx context.Context) ([]*ScheduleWithNextRun, error) {
	schedules, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]*ScheduleWithNextRun, 0, len(schedules))
	for _, schedule := range schedules {
		result = append(result, s.withNextRun(schedule))
	}

	return result, nil
}

// Get retrieves a schedule with computed next run time.
func (s *Scheduler) Get(ctx context.Context, name string) (*ScheduleWithNextRun, error) {
	schedule, err := s.store.Get(ctx, name)
	if err != nil {
		return nil, err
	}

	return s.withNextRun(schedule), nil
}

// withNextRun computes the next run time for a schedule.
func (s *Scheduler) withNextRun(schedule *Schedule) *ScheduleWithNextRun {
	result := &ScheduleWithNextRun{Schedule: schedule}

	s.mu.RLock()
	entryID, ok := s.entries[schedule.Name]
	if ok {
		entry := s.cron.Entry(entryID)
		if !entry.Next.IsZero() {
			next := entry.Next
			result.NextRunAt = &next
		}
	}
	s.mu.RUnlock()

	return result
}

// addEntry adds a cron entry for a schedule.
func (s *Scheduler) addEntry(schedule *Schedule) error {
	parsed, err := parseSchedule(schedule)
	if err != nil {
		return err
	}
	entryID := s.cron.Schedule(parsed, cron.FuncJob(func() {
		s.scheduleJob(schedule)
	}))

	s.mu.Lock()
	if old, ok := s.entries[schedule.Name]; ok {
		s.cron.Remove(old)
	}
	s.entries[schedule.Name] = entryID
	s.mu.Unlock()

	return nil
}

// removeEntry removes a cron entry for a schedule.
func (s *Scheduler) removeEntry(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if entryID, ok := s.entries[name]; ok {
		s.cron.Remove(entryID)
		delete(s.entries, name)
	}
}

// scheduleJob is called by cron to enqueue a job. It skips schedules disabled while it waited for the lock.
func (s *Scheduler) scheduleJob(schedule *Schedule) {
	// cron runs this outside any request, so the job's trace starts here
	ctx, span := telemetry.Tracer.Start(context.Background(), "schedule",
		trace.WithAttributes(attribute.String("schedule", schedule.Name)))
	defer span.End()
	s.writes.Lock()
	defer s.writes.Unlock()

	// Reload schedule to get latest inputs
	current, err := s.store.Get(ctx, schedule.Name)
	if err != nil {
		log.Error().
			Err(err).
			Str("schedule", schedule.Name).
			Msg("Failed to load schedule for job")
		return
	}
	if !current.Enabled {
		return
	}

	job, err := s.queue.Enqueue(ctx, current.Flow, current.Inputs)
	if err != nil {
		telemetry.Fail(span, err)
		log.Error().Ctx(ctx).
			Err(err).
			Str("schedule", schedule.Name).
			Str("flow", current.Flow).
			Msg("Failed to enqueue scheduled job")
		return
	}

	// Update last run time
	now := time.Now().UTC()
	current.LastRunAt = &now
	if err := s.store.Save(ctx, current); err != nil {
		log.Warn().
			Err(err).
			Str("schedule", schedule.Name).
			Msg("Failed to update last run time")
	}

	log.Info().
		Str("schedule", schedule.Name).
		Str("job_id", job.ID).
		Str("flow", current.Flow).
		Msg("Scheduled job enqueued")
}

// parseSchedule returns when the schedule runs. It rejects intervals under 1s, which cron would run every second.
func parseSchedule(schedule *Schedule) (cron.Schedule, error) {
	if schedule.Type == ScheduleTypeInterval {
		interval, err := time.ParseDuration(schedule.Expression)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid interval %q: %v", ErrInvalidExpression, schedule.Expression, err)
		}
		if interval < time.Second {
			return nil, fmt.Errorf("%w: interval %q is shorter than 1s", ErrInvalidExpression, schedule.Expression)
		}
		every := cron.Every(interval)
		if schedule.LastRunAt != nil {
			return &resumedSchedule{Schedule: every, first: schedule.LastRunAt.Add(interval)}, nil
		}
		return every, nil
	}
	parsed, err := cronParser.Parse(schedule.Expression)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cron expression %q: %v", ErrInvalidExpression, schedule.Expression, err)
	}
	return parsed, nil
}

// validateExpression validates the schedule expression.
func (s *Scheduler) validateExpression(schedule *Schedule) error {
	_, err := parseSchedule(schedule)
	return err
}

// UpdateFlowReferences updates all schedules that reference oldName to use newName.
// Uses best-effort approach: logs errors but continues processing.
func (s *Scheduler) UpdateFlowReferences(ctx context.Context, oldName, newName string) error {
	s.writes.Lock()
	defer s.writes.Unlock()

	schedules, err := s.store.List(ctx)
	if err != nil {
		return fmt.Errorf("listing schedules: %w", err)
	}

	for _, schedule := range schedules {
		if schedule.Flow == oldName {
			schedule.Flow = newName
			if err := s.store.Save(ctx, schedule); err != nil {
				log.Warn().
					Err(err).
					Str("schedule", schedule.Name).
					Str("old_flow", oldName).
					Str("new_flow", newName).
					Msg("Failed to update schedule flow reference")
				continue
			}
			log.Info().
				Str("schedule", schedule.Name).
				Str("old_flow", oldName).
				Str("new_flow", newName).
				Msg("Updated schedule flow reference")
		}
	}

	return nil
}

// resumedSchedule continues an interval from its last run, so restarts don't delay it again by a whole interval.
type resumedSchedule struct {
	cron.Schedule
	first time.Time // first run after the last one, zero once used
}

// Next returns the first run, or now if it is overdue, and then follows the interval.
func (r *resumedSchedule) Next(t time.Time) time.Time {
	first := r.first
	if first.IsZero() {
		return r.Schedule.Next(t)
	}
	r.first = time.Time{}
	if first.After(t) {
		return first
	}
	return t
}
