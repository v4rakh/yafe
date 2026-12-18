package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/scheduler"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog/log"
)

const (
	mcpInstructions = "yafe runs flows, workflows defined in YAML, as jobs. Inputs of run_flow become " +
		"YAFE_INPUT_<KEY> environment variables of the flow's steps; read the flow with get_flow to find which it " +
		"uses. A job's logs are only available once it finished."

	mcpDefaultJobLimit  = 20
	mcpMaxJobLimit      = 100
	mcpDefaultLogLines  = 200
	mcpMaxWaitSeconds   = 300
	mcpWaitPollInterval = 500 * time.Millisecond
)

// errorsForClients are passed on to MCP clients, other errors are logged and replaced by a generic message, since they
// may contain paths.
var errorsForClients = []error{
	errFlowGuarded, errLogsNotReady, errInvalidFlow, context.Canceled,
	registry.ErrFlowNotFound, registry.ErrFlowExists, registry.ErrInvalidFlowName,
	queue.ErrJobNotFound, queue.ErrJobRunning, queue.ErrJobFinished, queue.ErrInvalidInput, queue.ErrInvalidJobStatus,
	scheduler.ErrScheduleNotFound, scheduler.ErrScheduleExists, scheduler.ErrInvalidScheduleName,
	scheduler.ErrInvalidScheduleType, scheduler.ErrInvalidExpression, scheduler.ErrFlowNotFound,
}

// mcpServer offers the tools the user's roles allow. Each request gets its own server, which keeps no state.
func (s *Server) mcpServer(r *http.Request) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "yafe", Version: s.config.Version},
		&mcp.ServerOptions{Instructions: mcpInstructions, SchemaCache: s.mcpSchemas})
	user := auth.GetUserFromContext(r.Context())
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}

	addTool(srv, user, auth.RoleFlowsread, &mcp.Tool{Name: "list_flows", Description: "List the names of all flows.",
		Annotations: readOnly}, s.mcpListFlows)
	addTool(srv, user, auth.RoleFlowsread, &mcp.Tool{Name: "get_flow", Description: "Get a flow's YAML.",
		Annotations: readOnly}, s.mcpGetFlow)
	addTool(srv, user, auth.RoleFlowswrite, &mcp.Tool{Name: "put_flow",
		Description: "Add a flow, or overwrite the flow with that name."}, s.mcpPutFlow)
	addTool(srv, user, auth.RoleFlowswrite, &mcp.Tool{Name: "delete_flow", Description: "Delete a flow."},
		s.mcpDeleteFlow)
	addTool(srv, user, auth.RoleFlowswrite, &mcp.Tool{Name: "rename_flow",
		Description: "Rename a flow. Schedules running it are changed along."}, s.mcpRenameFlow)

	addTool(srv, user, auth.RoleJobswrite, &mcp.Tool{Name: "run_flow",
		Description: "Enqueue a job running a flow. With wait_seconds, wait up to that long for the job to finish."},
		s.mcpRunFlow)
	addTool(srv, user, auth.RoleJobsread, &mcp.Tool{Name: "list_jobs", Description: "List jobs, newest first.",
		Annotations: readOnly}, s.mcpListJobs)
	addTool(srv, user, auth.RoleJobsread, &mcp.Tool{Name: "get_job", Description: "Get a job.",
		Annotations: readOnly}, s.mcpGetJob)
	addTool(srv, user, auth.RoleJobsread, &mcp.Tool{Name: "get_job_logs",
		Description: "Get the last lines of a finished job's logs.", Annotations: readOnly}, s.mcpGetJobLogs)
	addTool(srv, user, auth.RoleJobswrite, &mcp.Tool{Name: "cancel_job", Description: "Cancel a pending or running job."},
		s.mcpCancelJob)
	addTool(srv, user, auth.RoleJobswrite, &mcp.Tool{Name: "delete_job",
		Description: "Delete a job which isn't running, together with its logs."}, s.mcpDeleteJob)

	if s.scheduler != nil {
		addTool(srv, user, auth.RoleSchedulesread, &mcp.Tool{Name: "list_schedules", Description: "List schedules.",
			Annotations: readOnly}, s.mcpListSchedules)
		addTool(srv, user, auth.RoleScheduleswrite, &mcp.Tool{Name: "create_schedule",
			Description: "Create a schedule which runs a flow."}, s.mcpCreateSchedule)
		addTool(srv, user, auth.RoleScheduleswrite, &mcp.Tool{Name: "update_schedule",
			Description: "Replace the settings of a schedule."}, s.mcpUpdateSchedule)
		addTool(srv, user, auth.RoleScheduleswrite, &mcp.Tool{Name: "delete_schedule", Description: "Delete a schedule."},
			s.mcpDeleteSchedule)
		addTool(srv, user, auth.RoleScheduleswrite, &mcp.Tool{Name: "set_schedule_enabled",
			Description: "Enable or disable a schedule."}, s.mcpSetScheduleEnabled)
	}

	return srv
}

// addTool adds a tool if the user has role, or auth isn't required for the transport.
func addTool[In, Out any](srv *mcp.Server, user *auth.User, role auth.Role, tool *mcp.Tool,
	handler func(context.Context, In) (Out, error),
) {
	if user != nil && !user.HasRole(role) {
		return
	}
	mcp.AddTool(srv, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := handler(ctx, in)
		if err != nil && !slices.ContainsFunc(errorsForClients, func(target error) bool { return errors.Is(err, target) }) {
			log.Error().Ctx(ctx).Err(err).Str("tool", tool.Name).Msg("MCP tool failed")
			err = errors.New(tool.Name + " failed")
		}
		return nil, out, err
	})
}

type mcpName struct {
	Name string `json:"name" jsonschema:"name of the flow"`
}

type mcpFlows struct {
	Flows []string `json:"flows"`
}

func (s *Server) mcpListFlows(ctx context.Context, _ struct{}) (mcpFlows, error) {
	flows, err := s.registry.List(ctx)
	if flows == nil {
		flows = []string{}
	}
	return mcpFlows{Flows: flows}, err
}

func (s *Server) mcpGetFlow(ctx context.Context, in mcpName) (FlowResponse, error) {
	content, err := s.registry.Get(ctx, in.Name)
	return FlowResponse{Name: in.Name, Content: string(content)}, err
}

type mcpPutFlowInput struct {
	Name    string `json:"name"    jsonschema:"name of the flow"`
	Content string `json:"content" jsonschema:"the flow's YAML"`
}

func (s *Server) mcpPutFlow(ctx context.Context, in mcpPutFlowInput) (mcpName, error) {
	return mcpName{Name: in.Name}, s.putFlow(ctx, in.Name, []byte(in.Content))
}

func (s *Server) mcpDeleteFlow(ctx context.Context, in mcpName) (mcpName, error) {
	return in, s.deleteFlow(ctx, in.Name)
}

type mcpRenameFlowInput struct {
	Name    string `json:"name"     jsonschema:"current name of the flow"`
	NewName string `json:"new_name" jsonschema:"new name of the flow"`
}

func (s *Server) mcpRenameFlow(ctx context.Context, in mcpRenameFlowInput) (mcpName, error) {
	return mcpName{Name: in.NewName}, s.renameFlow(ctx, in.Name, in.NewName)
}

// mcpJob is a job as MCP clients get it.
type mcpJob struct {
	ID        string            `json:"id"`
	Flow      string            `json:"flow"`
	Status    string            `json:"status"               jsonschema:"pending, running, done or failed"`
	Inputs    map[string]string `json:"inputs,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	StartedAt *time.Time        `json:"started_at,omitempty"`
	EndedAt   *time.Time        `json:"ended_at,omitempty"`
	ExitCode  *int              `json:"exit_code,omitempty"`
	Error     string            `json:"error,omitempty"`
}

func toMCPJob(job *queue.Job, status queue.JobStatus) mcpJob {
	return mcpJob{
		ID: job.ID, Flow: job.Flow, Status: string(status), Inputs: job.Inputs, CreatedAt: job.CreatedAt,
		StartedAt: job.StartedAt, EndedAt: job.EndedAt, ExitCode: job.ExitCode, Error: job.Error,
	}
}

type mcpRunFlowInput struct {
	Flow        string            `json:"flow"                   jsonschema:"name of the flow"`
	Inputs      map[string]string `json:"inputs,omitempty"       jsonschema:"inputs of the job, keys of letters, digits and underscores"`
	WaitSeconds int               `json:"wait_seconds,omitempty" jsonschema:"seconds to wait for the job to finish, at most 300"`
}

func (s *Server) mcpRunFlow(ctx context.Context, in mcpRunFlowInput) (mcpJob, error) {
	job, err := s.queue.Enqueue(ctx, in.Flow, in.Inputs)
	if err != nil {
		return mcpJob{}, err
	}
	log.Info().Ctx(ctx).Str("job_id", job.ID).Str("flow", job.Flow).Msg("Job enqueued")

	wait := time.NewTimer(time.Duration(min(max(in.WaitSeconds, 0), mcpMaxWaitSeconds)) * time.Second)
	defer wait.Stop()
	poll := time.NewTicker(mcpWaitPollInterval)
	defer poll.Stop()
	for {
		job, status, err := s.queue.GetJob(ctx, job.ID)
		if err != nil {
			return mcpJob{}, err
		}
		if status == queue.JobStatusDone || status == queue.JobStatusFailed {
			return toMCPJob(job, status), nil
		}
		select {
		case <-poll.C:
		case <-wait.C:
			return toMCPJob(job, status), nil
		case <-ctx.Done():
			return toMCPJob(job, status), ctx.Err()
		}
	}
}

type mcpListJobsInput struct {
	Status []string `json:"status,omitempty" jsonschema:"only jobs with one of these statuses: pending, running, done, failed"`
	Flow   string   `json:"flow,omitempty"   jsonschema:"only jobs of this flow"`
	Limit  int      `json:"limit,omitempty"  jsonschema:"most jobs to return, 20 by default, at most 100"`
}

type mcpJobs struct {
	Jobs []mcpJob `json:"jobs"`
}

func (s *Server) mcpListJobs(ctx context.Context, in mcpListJobsInput) (mcpJobs, error) {
	statuses := make([]queue.JobStatus, 0, len(in.Status))
	for _, name := range in.Status {
		status, err := queue.ParseJobStatus(name)
		if err != nil {
			return mcpJobs{}, err
		}
		statuses = append(statuses, status)
	}

	jobs, err := s.listJobs(ctx, statuses)
	if err != nil {
		return mcpJobs{}, err
	}

	limit := min(max(cmp.Or(in.Limit, mcpDefaultJobLimit), 1), mcpMaxJobLimit)
	result := mcpJobs{Jobs: []mcpJob{}}
	for _, job := range jobs {
		if len(result.Jobs) == limit {
			break
		}
		if in.Flow == "" || job.Flow == in.Flow {
			result.Jobs = append(result.Jobs, toMCPJob(job.Job, job.Status))
		}
	}
	return result, nil
}

type mcpJobID struct {
	ID string `json:"id" jsonschema:"ID of the job"`
}

func (s *Server) mcpGetJob(ctx context.Context, in mcpJobID) (mcpJob, error) {
	job, status, err := s.queue.GetJob(ctx, in.ID)
	if err != nil {
		return mcpJob{}, err
	}
	return toMCPJob(job, status), nil
}

type mcpGetJobLogsInput struct {
	ID    string `json:"id"              jsonschema:"ID of the job"`
	Lines int    `json:"lines,omitempty" jsonschema:"number of last lines to return, 200 by default"`
}

type mcpJobLogs struct {
	Logs      string `json:"logs"`
	Truncated bool   `json:"truncated" jsonschema:"whether earlier lines were left out"`
}

func (s *Server) mcpGetJobLogs(ctx context.Context, in mcpGetJobLogsInput) (mcpJobLogs, error) {
	logs, err := s.jobLogs(ctx, in.ID)
	if err != nil {
		return mcpJobLogs{}, err
	}

	lines := strings.SplitAfter(string(logs), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	keep := max(cmp.Or(in.Lines, mcpDefaultLogLines), 1)
	if len(lines) <= keep {
		return mcpJobLogs{Logs: string(logs)}, nil
	}
	return mcpJobLogs{Logs: strings.Join(lines[len(lines)-keep:], ""), Truncated: true}, nil
}

func (s *Server) mcpCancelJob(ctx context.Context, in mcpJobID) (mcpJobID, error) {
	return in, s.queue.CancelJob(ctx, in.ID)
}

func (s *Server) mcpDeleteJob(ctx context.Context, in mcpJobID) (mcpJobID, error) {
	return in, s.queue.DeleteJob(ctx, in.ID)
}

type mcpSchedules struct {
	Schedules []ScheduleResponse `json:"schedules"`
}

func (s *Server) mcpListSchedules(ctx context.Context, _ struct{}) (mcpSchedules, error) {
	schedules, err := s.scheduler.List(ctx)
	if err != nil {
		return mcpSchedules{}, err
	}
	result := mcpSchedules{Schedules: make([]ScheduleResponse, 0, len(schedules))}
	for _, sched := range schedules {
		result.Schedules = append(result.Schedules, scheduleToResponse(sched))
	}
	return result, nil
}

type mcpScheduleInput struct {
	Name       string            `json:"name"             jsonschema:"name of the schedule"`
	Flow       string            `json:"flow"             jsonschema:"name of the flow to run"`
	Type       string            `json:"type"             jsonschema:"cron or interval"`
	Expression string            `json:"expression"       jsonschema:"cron expression such as '0 3 * * *', or Go duration such as '15m' for interval"`
	Inputs     map[string]string `json:"inputs,omitempty" jsonschema:"inputs of the jobs"`
	Enabled    bool              `json:"enabled"          jsonschema:"whether the schedule runs the flow"`
}

func (in mcpScheduleInput) schedule() *scheduler.Schedule {
	return &scheduler.Schedule{
		Name: in.Name, Flow: in.Flow, Type: scheduler.ScheduleType(in.Type), Expression: in.Expression,
		Inputs: in.Inputs, Enabled: in.Enabled,
	}
}

func (s *Server) mcpCreateSchedule(ctx context.Context, in mcpScheduleInput) (ScheduleResponse, error) {
	if err := s.scheduler.Create(ctx, in.schedule()); err != nil {
		return ScheduleResponse{}, err
	}
	return s.mcpGetSchedule(ctx, in.Name)
}

func (s *Server) mcpUpdateSchedule(ctx context.Context, in mcpScheduleInput) (ScheduleResponse, error) {
	if err := s.scheduler.Update(ctx, in.schedule()); err != nil {
		return ScheduleResponse{}, err
	}
	return s.mcpGetSchedule(ctx, in.Name)
}

func (s *Server) mcpGetSchedule(ctx context.Context, name string) (ScheduleResponse, error) {
	sched, err := s.scheduler.Get(ctx, name)
	if err != nil {
		return ScheduleResponse{}, err
	}
	return scheduleToResponse(sched), nil
}

type mcpScheduleName struct {
	Name string `json:"name" jsonschema:"name of the schedule"`
}

func (s *Server) mcpDeleteSchedule(ctx context.Context, in mcpScheduleName) (mcpScheduleName, error) {
	return in, s.scheduler.Delete(ctx, in.Name)
}

type mcpSetScheduleEnabledInput struct {
	Name    string `json:"name"    jsonschema:"name of the schedule"`
	Enabled bool   `json:"enabled" jsonschema:"whether the schedule runs the flow"`
}

func (s *Server) mcpSetScheduleEnabled(ctx context.Context, in mcpSetScheduleEnabledInput) (ScheduleResponse, error) {
	change := s.scheduler.Disable
	if in.Enabled {
		change = s.scheduler.Enable
	}
	if err := change(ctx, in.Name); err != nil {
		return ScheduleResponse{}, err
	}
	return s.mcpGetSchedule(ctx, in.Name)
}
