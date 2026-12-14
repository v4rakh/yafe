package engine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/landlock-lsm/go-landlock/landlock"
	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
)

// SandboxCommand is the hidden yafe command which restricts itself and then runs a step, see RunSandbox.
const SandboxCommand = "__sandbox"

// DefaultSandboxPaths lists the directories sandboxed steps can read and execute by default.
var DefaultSandboxPaths = []string{
	"/bin", "/sbin", "/usr", "/lib", "/lib32", "/lib64", "/etc", "/opt", "/nix/store", "/run/systemd/resolve",
	"/dev", "/proc", "/sys",
}

// sandboxDirFD is the file descriptor under which the helper gets the state directory, the first of ExtraFiles.
const sandboxDirFD = 3

var ErrSandbox = errors.New("step sandbox")

// Sandbox restricts the steps of jobs with Landlock. A step can read and execute Paths, write RWPaths and its own
// state directory, and nothing else. Restricting yafe itself would lock it out of its data, so steps run through
// yafe's SandboxCommand, which restricts itself before it executes the step.
type Sandbox struct {
	Executable string   // yafe binary
	Paths      []string // directories steps can read and execute
	RWPaths    []string // directories steps can also write
	Forbidden  []string // yafe's own data, which no allowed path and no state directory may overlap
}

// Check returns an error if the kernel doesn't support Landlock or a path overlaps yafe's data.
func (s *Sandbox) Check() error {
	if version, err := llsys.LandlockGetABIVersion(); err != nil || version < 1 {
		return fmt.Errorf("%w: Landlock is not supported by the kernel or not enabled: %v", ErrSandbox, err)
	}
	for _, path := range slices.Concat(s.Paths, s.RWPaths) {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("%w: path %q must be absolute", ErrSandbox, path)
		}
		if err := s.checkOverlap(path); err != nil {
			return err
		}
	}
	return nil
}

func (s *Sandbox) checkOverlap(path string) error {
	path = resolvePath(path)
	for _, forbidden := range s.Forbidden {
		forbidden = resolvePath(forbidden)
		if isWithin(path, forbidden) || isWithin(forbidden, path) {
			return fmt.Errorf("%w: %s overlaps yafe's data in %s", ErrSandbox, path, forbidden)
		}
	}
	return nil
}

// checkReadable returns an error unless sandboxed steps could read the opened file f themselves. It checks the opened
// file and not its path, as a symlink in the path may point elsewhere or change after the check.
func (s *Sandbox) checkReadable(f *os.File) error {
	path, err := filepath.EvalSymlinks(fdPath(f))
	if err != nil {
		return fmt.Errorf("%w: resolving %s: %w", ErrSandbox, f.Name(), err)
	}
	if err := s.checkOverlap(path); err != nil {
		return err
	}
	for _, allowed := range slices.Concat(s.Paths, s.RWPaths) {
		if isWithin(path, resolvePath(allowed)) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is outside the paths steps can read", ErrSandbox, path)
}

// sandboxRun is the sandbox of one run.
type sandboxRun struct {
	dir    *os.File // state directory, opened once checked so a changed path can't swap it
	tmpDir string   // TMPDIR of the steps, as they can't write to /tmp
	tmp    string   // tmpDir as yafe writes it, valid only in yafe's process, see StateManager.openDir
	args   []string // helper command, followed by the step command
}

// prepare checks the run's state directory and creates its temporary directory.
func (s *Sandbox) prepare(state *StateManager) (*sandboxRun, error) {
	baseDir, err := filepath.Abs(state.BaseDir())
	if err != nil {
		return nil, err
	}
	//gosec:disable G304 -- The state directory is explicitly allowed to be anywhere, checked below
	dir, err := os.Open(baseDir)
	if err != nil {
		return nil, fmt.Errorf("%w: opening state directory: %w", ErrSandbox, err)
	}
	// Check what was opened, a symlink in the path may point elsewhere or change after the check
	if opened, err := filepath.EvalSymlinks(fdPath(dir)); err != nil {
		_ = dir.Close()
		return nil, fmt.Errorf("%w: resolving state directory: %w", ErrSandbox, err)
	} else if err := s.checkOverlap(opened); err != nil {
		_ = dir.Close()
		return nil, err
	}

	tmp, err := state.openDir(tmpDirName)
	if err != nil {
		_ = dir.Close()
		return nil, err
	}

	args := []string{s.Executable, SandboxCommand}
	for _, path := range s.Paths {
		args = append(args, "--ro", path)
	}
	for _, path := range s.RWPaths {
		args = append(args, "--rw", path)
	}
	return &sandboxRun{dir: dir, tmpDir: filepath.Join(baseDir, tmpDirName), tmp: fdPath(tmp), args: append(args, "--")}, nil
}

// RunSandbox restricts the current process to the paths in args and executes the command after "--" in its place.
// args are as built by prepare, without the command name; the state directory is open as file descriptor 3.
// It only returns on errors.
func RunSandbox(args []string) error {
	var ro, rw []string
	for len(args) > 0 && args[0] != "--" {
		if len(args) < 2 || (args[0] != "--ro" && args[0] != "--rw") {
			return fmt.Errorf("%w: invalid arguments %q", ErrSandbox, args)
		}
		if args[0] == "--ro" {
			ro = append(ro, args[1])
		} else {
			rw = append(rw, args[1])
		}
		args = args[2:]
	}
	if len(args) < 2 {
		return fmt.Errorf("%w: no command after --", ErrSandbox)
	}
	command := args[1:]

	// BestEffort silently does nothing without Landlock
	if version, err := llsys.LandlockGetABIVersion(); err != nil || version < 1 {
		return fmt.Errorf("%w: Landlock is not available: %v", ErrSandbox, err)
	}
	stateDir := fmt.Sprintf("/proc/self/fd/%d", sandboxDirFD)
	err := landlock.V11.BestEffort().RestrictPaths(
		landlock.RODirs(ro...).IgnoreIfMissing(),
		landlock.RWDirs(stateDir),
		// Includes connecting to Unix sockets, such as Docker's
		landlock.RWDirs(rw...).WithResolveUnix(),
		landlock.RWFiles("/dev/null", "/dev/zero", "/dev/full").IgnoreIfMissing(),
	)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSandbox, err)
	}
	// Signals and abstract Unix sockets only reach processes in the same sandbox
	if err := landlock.V11.BestEffort().RestrictScoped(); err != nil {
		return fmt.Errorf("%w: %w", ErrSandbox, err)
	}
	syscall.CloseOnExec(sandboxDirFD)

	path, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	//gosec:disable G204 G702 -- The command is the step's, built by yafe
	return syscall.Exec(path, command, os.Environ())
}

// resolvePath returns path with symlinks resolved, or cleaned if it doesn't exist.
func resolvePath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// isWithin reports whether path is base or below it.
func isWithin(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// fdPath returns the path of the opened file f.
func fdPath(f *os.File) string {
	return fmt.Sprintf("/proc/self/fd/%d", f.Fd())
}
