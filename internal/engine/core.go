package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// RunOption configures flow execution.
type RunOption func(*runOptions)

type runOptions struct {
	logWriter io.Writer
	inputs    map[string]string
	stored    map[string]string
}

// WithLogWriter sets the writer for step stdout/stderr output, which is os.Stdout by default.
func WithLogWriter(w io.Writer) RunOption {
	return func(o *runOptions) {
		o.logWriter = w
	}
}

// WithInputs sets input variables available as YAFE_INPUT_* environment variables.
func WithInputs(inputs map[string]string) RunOption {
	return func(o *runOptions) {
		o.inputs = inputs
	}
}

// WithStoredSecrets sets the values of yafe's secret store which the flow is granted, by name. Secrets declared with
// `from: store` are looked up here.
func WithStoredSecrets(values map[string]string) RunOption {
	return func(o *runOptions) {
		o.stored = values
	}
}

// Step represents runtime stages.
type Step interface {
	Kind() StepKind
	Execute(ctx context.Context, runID string, state *StateManager) error
	EnsureDefaults()
	GetName() string
	GetOutputs() []StepOutput
	GetSecrets() []SecretDeclaration
	GetTimeout() time.Duration
	// ResolveTemplates returns a copy of the step with templates resolved.
	ResolveTemplates(state *StateManager, secrets *SecretManager) (Step, error)
}

// generateRunID creates a random run identifier.
// Panics if crypto/rand fails, as this indicates a system-level issue.
func generateRunID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// RunsOn represents the environment steps are executed on
type RunsOn interface {
	Kind() RunsOnKind
	Bootstrap(ctx context.Context) error
	Teardown(ctx context.Context) error
	Supports(step Step) bool
}

// Flow runtime structure.
type Flow struct {
	StateDir string              `yaml:"state-dir"` // optional, defaults to /tmp/yafe-<runID>
	Tools    []ToolDeclaration   `yaml:"tools"`     // tool dependencies
	Secrets  []SecretDeclaration `yaml:"secrets"`   // flow-level secrets
	RunsOn   RunsOn              `yaml:"runs-on"`
	Steps    []Step              `yaml:"steps"`
}

// Executor defines the interface for flow execution.
type Executor interface {
	LoadBytes(data []byte) (*Flow, error)
	Run(ctx context.Context, flow *Flow, opts ...RunOption) error
}

// DefaultStepEnv lists the variables steps get from yafe's environment by default.
var DefaultStepEnv = []string{"PATH", "HOME", "USER", "LANG", "LC_ALL", "TZ", "TMPDIR", "SSL_CERT_FILE"}

// Engine can load and run a Flow with LoadFromFile or LoadBytes.
type Engine struct {
	// StepEnv lists the variables steps get from yafe's environment. Others, such as yafe's own configuration,
	// are left out, so flows cannot read them by accident.
	StepEnv []string
	// Sandbox restricts the steps of jobs (runs with WithLogWriter), nil = no sandbox.
	Sandbox *Sandbox
	// StepTimeout limits every step, also those with a longer timeout of their own, 0 = no limit.
	StepTimeout time.Duration
	// ToolCacheDir keeps tool downloads with a checksum for later runs, "" = every run downloads its tools.
	ToolCacheDir string
	// ToolTimeout limits every attempt to download a tool, 0 = no limit.
	ToolTimeout time.Duration

	// toolCache is held for reading while jobs take tools from the cache, and for writing while it is pruned
	toolCache sync.RWMutex
}

// NewEngine creates a new engine which passes DefaultStepEnv to steps.
func NewEngine() *Engine {
	return &Engine{StepEnv: DefaultStepEnv}
}

// LoadFromFile loads a Flow from file
func (e *Engine) LoadFromFile(filename string) (*Flow, error) {
	//gosec:disable G304 -- Explicitly allowed to use any location
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrLoadRead, filename, err)
	}

	return e.LoadBytes(data)
}

// LoadBytes loads a Flow from plain bytes
func (e *Engine) LoadBytes(data []byte) (*Flow, error) {
	flow, err := ParseFlow(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLoadParsing, err)
	}
	return flow, nil
}

// Run executes provided Flow through this Engine.
// Steps run without a terminal, and processes they leave running are stopped when the flow ends.
func (e *Engine) Run(ctx context.Context, flow *Flow, opts ...RunOption) error {
	if flow == nil || flow.RunsOn == nil {
		return ErrValidationNotNil
	}

	// Apply options
	options := runOptions{logWriter: os.Stdout}
	for _, opt := range opts {
		opt(&options)
	}

	runID := generateRunID()
	log.Debug().Ctx(ctx).Msgf("Executing flow with run ID '%s'", runID)

	// Initialize state manager
	state := NewStateManager(flow.StateDir, runID)
	state.env = allowedEnv(e.StepEnv)
	if options.inputs != nil {
		state.SetInputs(options.inputs)
	}
	if err := state.Initialize(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrStateInitialize, err)
	}
	defer func() {
		if err := state.Cleanup(ctx); err != nil {
			log.Error().Ctx(ctx).Err(err).Msg("State cleanup failed")
		}
	}()

	// Before tools are downloaded into a state directory the sandbox doesn't allow
	if e.Sandbox != nil {
		sandbox, err := e.Sandbox.prepare(state)
		if err != nil {
			return err
		}
		defer sandbox.dir.Close() //nolint:errcheck
		state.sandbox = sandbox
	}

	// Resolve tools before any step execution
	if len(flow.Tools) > 0 {
		toolManager := NewToolManager(filepath.Join(state.BaseDir(), toolsDirName))
		toolManager.cacheDir = e.ToolCacheDir
		toolManager.timeout = e.ToolTimeout
		if state.sandbox != nil {
			dir, err := state.openDir(toolsDirName)
			if err != nil {
				return fmt.Errorf("initializing tools: %w", err)
			}
			toolManager.toolsDir = fdPath(dir)
		}
		if err := toolManager.Initialize(ctx); err != nil {
			return fmt.Errorf("initializing tools: %w", err)
		}
		toolCtx, span := telemetry.Tracer.Start(ctx, "tools")
		e.toolCache.RLock()
		err := toolManager.Resolve(toolCtx, flow.Tools)
		e.toolCache.RUnlock()
		telemetry.End(span, err)
		if err != nil {
			return fmt.Errorf("resolving tools: %w", err)
		}
		state.SetToolManager(toolManager)
	}

	// Load flow-level secrets
	flowSecrets := NewSecretManager()
	flowSecrets.stored = options.stored
	if e.Sandbox != nil {
		flowSecrets.sandbox = e.Sandbox
		flowSecrets.env = state.env
	}
	if err := flowSecrets.Load(flow.Secrets); err != nil {
		return fmt.Errorf("loading flow secrets: %w", err)
	}
	defer flowSecrets.Clear()

	if err := flow.RunsOn.Bootstrap(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrRunsOnBootstrap, err)
	}
	defer func(RunsOn RunsOn) {
		err := RunsOn.Teardown(ctx)
		if err != nil {
			log.Error().Ctx(ctx).Err(fmt.Errorf("%w: %w", ErrRunsOnTeardown, err)).Msg("RunsOn teardown failed")
		}
	}(flow.RunsOn)

	output, err := newJobLog(ctx, options.logWriter)
	if err != nil {
		return err
	}
	defer output.Close()
	state.SetLogWriter(output.writer)
	defer state.processes.Stop(ctx)

	for i, step := range flow.Steps {
		// Check for cancellation before each step
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: at step %d: %w", ErrStepExecution, i+1, err)
		}

		if !flow.RunsOn.Supports(step) {
			return fmt.Errorf("%w: step %d", ErrStepIncompatible, i+1)
		}

		// Build step secrets: flow-level + step-level (step overrides flow)
		stepSecrets := flowSecrets.Clone()
		if err := stepSecrets.Load(step.GetSecrets()); err != nil {
			return fmt.Errorf("%w: at step %d: loading secrets: %w", ErrStepExecution, i+1, err)
		}

		output.AddSecrets(stepSecrets)

		// Resolve templates in step before execution
		resolvedStep, err := step.ResolveTemplates(state, stepSecrets)
		if err != nil {
			return fmt.Errorf("%w: at step %d: %w", ErrStepExecution, i+1, err)
		}

		// Prepare state directory for this step
		stepName := step.GetName()
		if stepName != "" {
			if err = state.PrepareStep(stepName); err != nil {
				return fmt.Errorf("%w: at step %d: %w", ErrStepExecution, i+1, err)
			}
		}

		log.Debug().Ctx(ctx).Msgf("Executing step %d/%d", i+1, len(flow.Steps))
		timeout, limited := stepTimeout(step.GetTimeout(), e.StepTimeout)
		stepCtx, span := telemetry.Tracer.Start(ctx, "step",
			trace.WithAttributes(attribute.Int("step.index", i+1), attribute.String("step.name", stepName)))
		err = executeStep(stepCtx, resolvedStep, timeout, runID, state)
		if err != nil {
			err = stepError(err, i+1, timeout, limited, stepSecrets)
		}
		telemetry.End(span, err)
		if err != nil {
			return err
		}

		// Collect outputs after successful execution
		if err = state.CollectOutputs(ctx, step); err != nil {
			return fmt.Errorf("%w: at step %d: %w", ErrOutputNotProduced, i+1, err)
		}
	}

	log.Debug().Ctx(ctx).Msg("Flow execution completed")
	return nil
}

var errStepTimeout = errors.New("step timed out")

// stepError describes the failure err of step number n, without the secrets of the step.
func stepError(err error, n int, timeout time.Duration, limited bool, secrets *SecretManager) error {
	switch {
	case errors.Is(err, errStepTimeout) && limited:
		return fmt.Errorf("%w: at step %d: timed out after %s, yafe's limit for steps", ErrStepExecution, n, timeout)
	case errors.Is(err, errStepTimeout):
		return fmt.Errorf("%w: at step %d: timed out after %s", ErrStepExecution, n, timeout)
	default:
		return fmt.Errorf("%w: at step %d: %s", ErrStepExecution, n, secrets.Mask(err.Error()))
	}
}

// stepTimeout returns the shorter of the step's own timeout and yafe's limit, ignoring 0, and whether the limit won.
func stepTimeout(own, limit time.Duration) (time.Duration, bool) {
	if limit > 0 && (own == 0 || own > limit) {
		return limit, true
	}
	return own, false
}

// executeStep runs step, stopping it after timeout unless it is 0.
func executeStep(ctx context.Context, step Step, timeout time.Duration, runID string, state *StateManager) error {
	if timeout <= 0 {
		return step.Execute(ctx, runID, state)
	}
	stepCtx, cancel := context.WithTimeoutCause(ctx, timeout, errStepTimeout)
	defer cancel()
	err := step.Execute(stepCtx, runID, state)
	if err != nil && errors.Is(context.Cause(stepCtx), errStepTimeout) {
		return errStepTimeout
	}
	return err
}

// allowedEnv returns the variables of yafe's environment which are named in names.
func allowedEnv(names []string) []string {
	var env []string
	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}
