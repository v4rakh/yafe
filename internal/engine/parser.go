package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// rawFlow is the intermediate YAML parsing struct.
type rawFlow struct {
	StateDir string              `yaml:"state-dir"`
	Tools    []rawTool           `yaml:"tools"`
	Secrets  []SecretDeclaration `yaml:"secrets"`
	RunsOn   string              `yaml:"runs-on"`
	Steps    []rawStep           `yaml:"steps"`
}

// rawTool is the intermediate struct for tool parsing.
// Uses pointer for Retries to distinguish between "not specified" and "explicitly 0".
type rawTool struct {
	Name    string `yaml:"name"`
	URL     string `yaml:"url"`
	Path    string `yaml:"path"`
	SHA256  string `yaml:"sha256"`
	Retries *int   `yaml:"retries"`
}

// rawStep is the intermediate struct for step parsing.
// It contains all fields from all step types.
type rawStep struct {
	Kind    string              `yaml:"kind"`
	Name    string              `yaml:"name"`
	Cmd     string              `yaml:"cmd"`
	Shell   string              `yaml:"shell"`
	Env     []string            `yaml:"env"`
	Outputs []StepOutput        `yaml:"outputs"`
	Secrets []SecretDeclaration `yaml:"secrets"`
	Timeout time.Duration       `yaml:"timeout"`
}

// ParseFlow parses YAML data into a Flow struct. It rejects unknown fields, mostly typos, which would silently skip
// what they configure, such as a checksum.
func ParseFlow(data []byte) (*Flow, error) {
	var raw rawFlow
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid yaml contents: %w", err)
	}

	flow, err := convertRawFlow(&raw)
	if err != nil {
		return nil, err
	}

	if err := ValidateFlow(flow); err != nil {
		return nil, err
	}

	return flow, nil
}

// convertRawFlow converts the intermediate rawFlow to a Flow.
func convertRawFlow(raw *rawFlow) (*Flow, error) {
	flow := &Flow{
		StateDir: raw.StateDir,
		Secrets:  raw.Secrets,
	}

	// Convert tools with default retries
	for _, rawTool := range raw.Tools {
		tool := ToolDeclaration{
			Name:   rawTool.Name,
			URL:    rawTool.URL,
			Path:   rawTool.Path,
			SHA256: rawTool.SHA256,
		}
		if rawTool.Retries != nil {
			tool.Retries = *rawTool.Retries
		} else {
			tool.Retries = defaultRetries
		}
		flow.Tools = append(flow.Tools, tool)
	}

	// Parse runs-on
	if raw.RunsOn == "" {
		return nil, errors.New("runs-on: must be provided")
	}
	switch raw.RunsOn {
	case RunsOnKindHost.String():
		flow.RunsOn = &RunsOnHost{kind: RunsOnKindHost}
	default:
		return nil, fmt.Errorf("runs-on: unknown %s, must be one of %+v", raw.RunsOn, RunsOnKindNames())
	}

	// Parse steps
	if len(raw.Steps) == 0 {
		return nil, errors.New("steps: must be provided")
	}

	flow.Steps = make([]Step, len(raw.Steps))
	for i, rawStep := range raw.Steps {
		step, err := convertRawStep(i, &rawStep)
		if err != nil {
			return nil, err
		}
		flow.Steps[i] = step
	}

	return flow, nil
}

// convertRawStep converts a rawStep to a Step interface.
func convertRawStep(index int, raw *rawStep) (Step, error) {
	if raw.Kind == "" {
		return nil, fmt.Errorf("step %d: missing kind field", index)
	}

	if raw.Timeout < 0 {
		return nil, fmt.Errorf("step %d: timeout must not be negative", index)
	}

	switch StepKind(raw.Kind) {
	case StepKindShell:
		if strings.TrimSpace(raw.Cmd) == "" {
			return nil, fmt.Errorf("step %d: missing cmd field", index)
		}
		step := &ShellStep{
			Name:    raw.Name,
			Cmd:     raw.Cmd,
			Shell:   raw.Shell,
			Env:     raw.Env,
			Outputs: raw.Outputs,
			Secrets: raw.Secrets,
			Timeout: raw.Timeout,
		}
		step.EnsureDefaults()
		return step, nil
	default:
		return nil, fmt.Errorf("step %d: unknown kind %s, must be one of %+v", index, raw.Kind, StepKindNames())
	}
}

// ValidateFlow validates the flow configuration.
func ValidateFlow(flow *Flow) error {
	// Validate tools
	if err := validateTools(flow.Tools); err != nil {
		return err
	}

	// Validate flow-level secrets
	if err := validateSecrets("flow", flow.Secrets); err != nil {
		return err
	}

	stepNames := make(map[string]int)
	hasTemplates := false

	for i, step := range flow.Steps {
		name := step.GetName()
		outputs := step.GetOutputs()
		secrets := step.GetSecrets()

		if name != "" {
			if !isFileName(name) {
				return fmt.Errorf("%w: step %d: invalid name %q", ErrPathTraversal, i+1, name)
			}
			if prevIdx, exists := stepNames[name]; exists {
				return fmt.Errorf("%w: %q used in step %d and step %d", ErrDuplicateStepName, name, prevIdx+1, i+1)
			}
			stepNames[name] = i
		}

		for j, output := range outputs {
			if output.Name == "" {
				return fmt.Errorf("step %d output %d: name is required", i+1, j+1)
			}

			if !output.Type.IsValid() {
				return fmt.Errorf("step %d output %d: %w", i+1, j+1, ErrInvalidOutputType)
			}

			if output.Type == OutputTypeFile && output.Path == "" {
				return fmt.Errorf("%w: step %d output %d", ErrMissingOutputPath, i+1, j+1)
			}
		}

		if len(outputs) > 0 && name == "" {
			return fmt.Errorf("step %d: steps with outputs must have a name", i+1)
		}

		// Validate step-level secrets
		if err := validateSecrets(fmt.Sprintf("step %d", i+1), secrets); err != nil {
			return err
		}

		if shellStep, ok := step.(*ShellStep); ok {
			refs := ParseTemplates(shellStep.Cmd)
			if len(refs) > 0 {
				hasTemplates = true
			}
		}
	}

	if hasTemplates {
		if err := ValidateTemplateReferences(flow); err != nil {
			return err
		}
	}

	// Validate secret references
	if err := ValidateSecretReferences(flow); err != nil {
		return err
	}

	return nil
}

// isFileName reports whether name stays in its directory when used as a file name.
func isFileName(name string) bool {
	return name != "." && name != ".." && filepath.Base(name) == name
}

// validateSecrets validates a list of secret declarations.
func validateSecrets(scope string, secrets []SecretDeclaration) error {
	seen := make(map[string]bool)
	for i, secret := range secrets {
		if secret.Name == "" {
			return fmt.Errorf("%s secret %d: name is required", scope, i+1)
		}

		if seen[secret.Name] {
			return fmt.Errorf("%w: %q in %s", ErrDuplicateSecret, secret.Name, scope)
		}
		seen[secret.Name] = true

		from := secret.From
		if from.Env == "" && from.File == "" && from.Store == "" {
			return fmt.Errorf("%w: %s secret %q", ErrSecretSourceEmpty, scope, secret.Name)
		}
		if from.Store != "" && (from.Env != "" || from.File != "") {
			return fmt.Errorf("%w: %s secret %q", ErrSecretSourceConflict, scope, secret.Name)
		}
	}
	return nil
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// validateTools validates the tools declarations.
func validateTools(tools []ToolDeclaration) error {
	seen := make(map[string]bool)

	for i, tool := range tools {
		if tool.Name == "" {
			return fmt.Errorf("tool %d: %w", i+1, ErrToolNameRequired)
		}

		// Without URL, the tool is only looked up, which also works with a path
		if tool.URL != "" && !isFileName(tool.Name) {
			return fmt.Errorf("%w: tool %d: invalid name %q", ErrPathTraversal, i+1, tool.Name)
		}

		if seen[tool.Name] {
			return fmt.Errorf("%w: %q", ErrDuplicateTool, tool.Name)
		}
		seen[tool.Name] = true

		if tool.Retries < 1 {
			return fmt.Errorf("tool %q: %w", tool.Name, ErrToolInvalidRetries)
		}

		// The checksum names the download in the tool cache
		if tool.SHA256 != "" && !sha256Pattern.MatchString(tool.SHA256) {
			return fmt.Errorf("tool %q: %w", tool.Name, ErrToolInvalidSHA256)
		}

		// Archive URLs require path
		if tool.URL != "" && isArchiveURL(tool.URL) && tool.Path == "" {
			return fmt.Errorf("tool %q: %w", tool.Name, ErrToolPathRequired)
		}

		// Non-archive URLs forbid path
		if tool.URL != "" && !isArchiveURL(tool.URL) && tool.Path != "" {
			return fmt.Errorf("tool %q: %w", tool.Name, ErrToolPathForbidden)
		}
	}

	return nil
}
