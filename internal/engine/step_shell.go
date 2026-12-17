package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// StepOutput represents a declared output from a step.
type StepOutput struct {
	Name string     `yaml:"name"` // required, output identifier
	Type OutputType `yaml:"type"` // variable or file
	Path string     `yaml:"path"` // required if type=file, relative to state-dir
}

// ShellStep steps for shell execution.
type ShellStep struct {
	Name    string              `yaml:"name"`              // required for state sharing, unique identifier
	Cmd     string              `yaml:"cmd"`               // command to execute
	Shell   string              `yaml:"shell,omitempty"`   // shell to use (default: bash)
	Env     []string            `yaml:"env,omitempty"`     // environment variables
	Outputs []StepOutput        `yaml:"outputs,omitempty"` // declared outputs
	Secrets []SecretDeclaration `yaml:"secrets,omitempty"` // step-level secrets
	Timeout time.Duration       `yaml:"timeout,omitempty"` // 0 = no limit, besides Engine.StepTimeout
}

// Kind returns the kind
func (s *ShellStep) Kind() StepKind {
	return StepKindShell
}

// GetName returns the step name
func (s *ShellStep) GetName() string {
	return s.Name
}

// GetOutputs returns the step outputs.
func (s *ShellStep) GetOutputs() []StepOutput {
	return s.Outputs
}

// GetSecrets returns the step secrets.
func (s *ShellStep) GetSecrets() []SecretDeclaration {
	return s.Secrets
}

// GetTimeout returns how long the step may run, 0 = no limit.
func (s *ShellStep) GetTimeout() time.Duration {
	return s.Timeout
}

// EnsureDefaults injects proper defaults into ShellStep struct.
func (s *ShellStep) EnsureDefaults() {
	if s.Shell == "" {
		s.Shell = defaultShell
	}
}

// ResolveTemplates returns a copy of the step with templates resolved.
func (s *ShellStep) ResolveTemplates(state *StateManager, secrets *SecretManager) (Step, error) {
	resolvedCmd, outputEnv, err := ResolveTemplates(s.Cmd, state, secrets)
	if err != nil {
		return nil, err
	}

	resolved := *s
	resolved.Cmd = resolvedCmd
	resolved.Env = slices.Concat(s.Env, outputEnv)
	return &resolved, nil
}

// Execute runs a step.
func (s *ShellStep) Execute(ctx context.Context, runID string, state *StateManager) error {
	// Sandboxed steps can only read their own state directory
	var sandbox *sandboxRun
	scriptDir := ""
	if state.sandbox != nil {
		sandbox = state.sandbox
		scriptDir = sandbox.tmp
	}

	prefix := fmt.Sprintf(scriptPrefix, os.Getpid(), runID)
	scriptFile, err := os.CreateTemp(scriptDir, prefix+scriptSuffix)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrShellStepTempScriptCreation, err)
	}
	scriptPath := scriptFile.Name()
	runPath := scriptPath
	if sandbox != nil {
		runPath = filepath.Join(sandbox.tmpDir, filepath.Base(scriptPath))
	}

	defer func() {
		if errRemove := os.Remove(scriptPath); errRemove != nil {
			log.Warn().Ctx(ctx).Err(errRemove).Msgf("Cleanup for temporary shell step script '%s' failed", scriptPath)
		} else {
			log.Debug().Ctx(ctx).Msgf("Cleaned up temporary shell step script '%s'", scriptPath)
		}
	}()

	defer func(f *os.File) {
		if errClose := f.Close(); errClose != nil {
			log.Error().Ctx(ctx).Err(errClose).Msg("Close temporary shell step script")
		}
	}(scriptFile)

	scriptContent := fmt.Sprintf("#!%s %s\nset -euo pipefail\n%s\n", shellShebang, s.Shell, strings.TrimSpace(s.Cmd))

	if err = scriptFile.Chmod(scriptFileMode); err != nil {
		return fmt.Errorf("%w for '%s': %w", ErrShellStepTempScriptExecutable, scriptPath, err)
	}
	if _, err = scriptFile.WriteString(scriptContent); err != nil {
		return fmt.Errorf("%w for '%s': %w", ErrShellStepTempScriptIO, scriptPath, err)
	}
	if err = scriptFile.Sync(); err != nil {
		return fmt.Errorf("%w for '%s': %w", ErrShellStepTempScriptIO, scriptPath, err)
	}

	log.Debug().Ctx(ctx).Msgf("Created temporary shell step script '%s'", scriptPath)

	args := []string{shellShebang, s.Shell, runPath}
	if sandbox != nil {
		args = slices.Concat(sandbox.args, args)
	}
	//gosec:disable G204 G702 -- False positive - shellShebang/shell/scriptPath are trusted variables or explicitly given by user for a step
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	if sandbox != nil {
		cmd.ExtraFiles = []*os.File{sandbox.dir} // sandboxDirFD
	}
	cmd.Dir = state.BaseDir()
	cmd.Stdout = state.LogWriter()
	cmd.Stderr = state.LogWriter()
	// A new session is also a new process group, which everything started by the step joins
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	defer func() {
		if cmd.Process != nil {
			state.processes.Add(cmd.Process.Pid)
		}
	}()
	if sandbox != nil {
		cmd.Env = slices.Concat(state.env, []string{"TMPDIR=" + sandbox.tmpDir}, s.Env)
	} else {
		cmd.Env = slices.Concat(state.env, s.Env)
	}

	if state.ToolManager() != nil {
		cmd.Env = prependPath(cmd.Env, state.ToolManager().ToolsDir())
	}

	// Add job inputs as YAFE_INPUT_* environment variables
	for key, value := range state.Inputs() {
		cmd.Env = append(cmd.Env, fmt.Sprintf("YAFE_INPUT_%s=%s", strings.ToUpper(key), value))
	}

	if s.Name != "" {
		cmd.Env = append(cmd.Env,
			fmt.Sprintf("%s=%s", EnvYafeState, state.BaseDir()),
			fmt.Sprintf("%s=%s", EnvYafeOutput, state.OutputFile(s.Name)),
		)
	}

	log.Debug().Ctx(ctx).Msgf("Executing temporary shell step '%s' using '%s'", scriptPath, s.Shell)

	if err = cmd.Run(); err != nil {
		return fmt.Errorf("%w for '%s': %w", ErrShellStepExecution, scriptPath, err)
	}

	return nil
}

// prependPath puts dir in front of the PATH in env. The last PATH wins, such as a step's own. Without any, programs
// search the default PATH, which this keeps.
func prependPath(env []string, dir string) []string {
	i := -1
	for j, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			i = j
		}
	}
	if i < 0 {
		return append(env, "PATH="+dir+string(os.PathListSeparator)+defaultPath)
	}
	env[i] = "PATH=" + dir + string(os.PathListSeparator) + env[i][len("PATH="):]
	return env
}
