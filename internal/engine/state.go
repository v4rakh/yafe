package engine

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog/log"
)

// StateManager manages state directory and output collection for workflow steps.
type StateManager struct {
	baseDir     string
	runID       string
	outputs     map[string]map[string]string // step -> output -> value/path
	inputs      map[string]string            // job inputs as YAFE_INPUT_* env vars
	env         []string                     // variables steps get from yafe's environment
	logWriter   io.Writer
	toolManager *ToolManager
	created     []string // paths to remove with all content on cleanup
	stepDirs    []string // created step directories, removed on cleanup if empty
	processes   processGroups
	sandbox     *sandboxRun // nil = steps are not sandboxed
	root        *os.Root    // state directory, through which steps can't redirect yafe's files with symlinks
	opened      []*os.File  // directories of openDir, closed on cleanup
}

// NewStateManager creates a new state manager.
// If baseDir is empty, it defaults to the system temp directory with a yafe-<runID> prefix.
// A relative baseDir is made absolute, as steps run in it and would resolve it elsewhere.
func NewStateManager(baseDir string, runID string) *StateManager {
	if baseDir == "" {
		baseDir = filepath.Join(os.TempDir(), stateDirPrefix+runID)
	}
	if abs, err := filepath.Abs(baseDir); err == nil {
		baseDir = abs
	}
	return &StateManager{
		baseDir: baseDir,
		runID:   runID,
		outputs: make(map[string]map[string]string),
	}
}

// BaseDir returns the absolute path to the state directory.
func (s *StateManager) BaseDir() string {
	return s.baseDir
}

// RunID returns the run identifier.
func (s *StateManager) RunID() string {
	return s.runID
}

// SetLogWriter sets the writer for step output logs.
func (s *StateManager) SetLogWriter(w io.Writer) {
	s.logWriter = w
}

// LogWriter returns the log writer.
func (s *StateManager) LogWriter() io.Writer {
	return s.logWriter
}

// SetToolManager sets the tool manager for this state.
func (s *StateManager) SetToolManager(tm *ToolManager) {
	s.toolManager = tm
}

// ToolManager returns the tool manager.
func (s *StateManager) ToolManager() *ToolManager {
	return s.toolManager
}

// SetInputs sets the job inputs to be exposed as YAFE_INPUT_* environment variables.
func (s *StateManager) SetInputs(inputs map[string]string) {
	s.inputs = inputs
}

// Inputs returns the job inputs.
func (s *StateManager) Inputs() map[string]string {
	return s.inputs
}

// Initialize creates the state directory structure.
func (s *StateManager) Initialize() error {
	// A directory which already exists can contain anything, so only remove what is added to it
	candidates := []string{s.baseDir}
	if !isMissing(s.baseDir) {
		candidates = []string{filepath.Join(s.baseDir, outputsDirName), filepath.Join(s.baseDir, toolsDirName)}
	}
	for _, path := range candidates {
		if isMissing(path) {
			s.created = append(s.created, path)
		}
	}

	if err := os.MkdirAll(s.baseDir, dirMode); err != nil {
		return fmt.Errorf("creating state directory %s: %w", s.baseDir, err)
	}
	root, err := os.OpenRoot(s.baseDir)
	if err != nil {
		return fmt.Errorf("opening state directory %s: %w", s.baseDir, err)
	}
	s.root = root

	if err := root.MkdirAll(outputsDirName, dirMode); err != nil {
		_ = root.Close()
		s.root = nil
		return fmt.Errorf("creating outputs directory in %s: %w", s.baseDir, err)
	}

	log.Debug().Msgf("Initialized state directory at %s", s.baseDir)
	return nil
}

// openDir creates the directory name in the state directory and opens it. Paths below
// /proc/self/fd/<fd> of the result stay in it, even if a step replaces it with a symlink.
func (s *StateManager) openDir(name string) (*os.File, error) {
	if path := filepath.Join(s.baseDir, name); isMissing(path) {
		s.created = append(s.created, path)
	}
	if err := s.root.MkdirAll(name, dirMode); err != nil {
		return nil, fmt.Errorf("creating %s in %s: %w", name, s.baseDir, err)
	}
	dir, err := s.root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("opening %s in %s: %w", name, s.baseDir, err)
	}
	s.opened = append(s.opened, dir)
	return dir, nil
}

// StepDir returns the path to a step's directory within the state directory.
func (s *StateManager) StepDir(stepName string) string {
	return filepath.Join(s.baseDir, stepName)
}

// OutputFile returns the path to a step's output file (for key=value pairs).
func (s *StateManager) OutputFile(stepName string) string {
	return filepath.Join(s.baseDir, outputsDirName, stepName)
}

// PrepareStep creates the step's output directory and output file.
func (s *StateManager) PrepareStep(stepName string) error {
	stepDir := s.StepDir(stepName)
	if isMissing(stepDir) {
		s.stepDirs = append(s.stepDirs, stepDir)
	}
	if err := s.root.MkdirAll(stepName, dirMode); err != nil {
		return fmt.Errorf("creating step directory %s: %w", stepDir, err)
	}

	outputFile := s.OutputFile(stepName)
	f, err := s.root.Create(filepath.Join(outputsDirName, stepName))
	if err != nil {
		return fmt.Errorf("creating output file %s: %w", outputFile, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("closing output file %s: %w", outputFile, err)
	}

	return nil
}

// CollectOutputs parses the output file and verifies declared outputs exist. It doesn't log values, which can contain
// secrets.
func (s *StateManager) CollectOutputs(step Step) error {
	stepName := step.GetName()
	outputs := step.GetOutputs()

	if len(outputs) == 0 {
		return nil
	}

	if s.outputs[stepName] == nil {
		s.outputs[stepName] = make(map[string]string)
	}

	variables, err := s.parseOutputFile(stepName)
	if err != nil {
		return err
	}

	for _, output := range outputs {
		switch output.Type {
		case OutputTypeVariable:
			value, found := variables[output.Name]
			if !found {
				return fmt.Errorf("step %q did not produce variable output %q", stepName, output.Name)
			}
			s.outputs[stepName][output.Name] = value
			log.Debug().Msgf("Collected variable output %s.%s", stepName, output.Name)

		case OutputTypeFile:
			fullPath := filepath.Join(s.baseDir, output.Path)
			cleanBase := filepath.Clean(s.baseDir) + string(filepath.Separator)
			cleanFull := filepath.Clean(fullPath)
			if !strings.HasPrefix(cleanFull, cleanBase) && cleanFull != filepath.Clean(s.baseDir) {
				return fmt.Errorf("%w: %s escapes state directory", ErrPathTraversal, output.Path)
			}
			if _, err := os.Stat(fullPath); err != nil {
				if os.IsNotExist(err) {
					return fmt.Errorf("step %q did not produce file %q at %s", stepName, output.Name, fullPath)
				}
				return fmt.Errorf("checking file output %q: %w", output.Name, err)
			}
			s.outputs[stepName][output.Name] = fullPath
			log.Debug().Msgf("Collected file output %s.%s = %s", stepName, output.Name, fullPath)

		default:
			return fmt.Errorf("%s is %w", output.Type, ErrInvalidOutputType)
		}
	}

	return nil
}

// parseOutputFile reads key=value pairs from a step's output file.
func (s *StateManager) parseOutputFile(stepName string) (map[string]string, error) {
	result := make(map[string]string)
	outputFile := s.OutputFile(stepName)

	file, err := s.root.Open(filepath.Join(outputsDirName, stepName))
	if err != nil {
		if os.IsNotExist(err) {
			return result, nil
		}
		return nil, fmt.Errorf("opening output file %s: %w", outputFile, err)
	}
	defer file.Close() //nolint:errcheck

	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, maxOutputLine)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			key := strings.TrimSpace(parts[0])
			value := strings.TrimSpace(parts[1])
			result[key] = value
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading output file %s: %w", outputFile, err)
	}

	return result, nil
}

// GetOutput retrieves an output value from a step.
func (s *StateManager) GetOutput(stepName, outputName string) (string, bool) {
	stepOutputs, ok := s.outputs[stepName]
	if !ok {
		return "", false
	}
	value, ok := stepOutputs[outputName]
	return value, ok
}

// SetOutput sets an output value for a step. Primarily used for testing.
func (s *StateManager) SetOutput(stepName, outputName, value string) {
	if s.outputs[stepName] == nil {
		s.outputs[stepName] = make(map[string]string)
	}
	s.outputs[stepName][outputName] = value
}

// Cleanup removes everything yafe created. A state directory which existed before the run is kept.
func (s *StateManager) Cleanup() error {
	log.Debug().Msgf("Cleaning up state directory at %s", s.baseDir)
	for _, dir := range s.opened {
		_ = dir.Close()
	}
	if s.root != nil {
		_ = s.root.Close()
	}
	for _, path := range s.created {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("removing %s: %w", path, err)
		}
	}
	for _, dir := range s.stepDirs {
		_ = os.Remove(dir) // fails if the step stored files in it, which are kept
	}
	return nil
}

func isMissing(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}
