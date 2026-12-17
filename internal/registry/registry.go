package registry

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"git.myservermanager.com/varakh/yafe/internal/atomicfile"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

const flowFileExtension = ".yaml"

var (
	ErrFlowNotFound    = errors.New("flow not found")
	ErrInvalidFlowName = errors.New("invalid flow name")
	ErrFlowExists      = errors.New("flow already exists")

	flowNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

// FlowRegistry manages flow definitions.
type FlowRegistry interface {
	List(ctx context.Context) ([]string, error)
	Get(ctx context.Context, name string) ([]byte, error)
	Add(ctx context.Context, name string, content []byte) error
	Delete(ctx context.Context, name string) error
	Rename(ctx context.Context, oldName, newName string) error
	Exists(ctx context.Context, name string) bool
}

// FileFlowRegistry is a file-based implementation of FlowRegistry.
type FileFlowRegistry struct {
	dir string
}

// NewFileFlowRegistry creates a new file-based flow registry.
func NewFileFlowRegistry(dir string) (*FileFlowRegistry, error) {
	if err := os.MkdirAll(dir, 0750); err != nil {
		return nil, fmt.Errorf("creating flows directory: %w", err)
	}
	return &FileFlowRegistry{dir: dir}, nil
}

// Dir returns the flows directory path.
func (r *FileFlowRegistry) Dir() string {
	return r.dir
}

// Path returns the full path to a flow file.
func (r *FileFlowRegistry) Path(name string) string {
	return filepath.Join(r.dir, name+flowFileExtension)
}

// Exists checks if a flow exists.
func (r *FileFlowRegistry) Exists(ctx context.Context, name string) bool {
	_, span := telemetry.StartOperation(ctx, "registry.Exists", attribute.String("flow", name))
	defer span.End()
	// Other names could point outside the flows directory
	if ValidateFlowName(name) != nil {
		return false
	}
	_, err := os.Stat(r.Path(name))
	return err == nil
}

// List returns the names of all flows which Get can load.
func (r *FileFlowRegistry) List(ctx context.Context) (_ []string, err error) {
	_, span := telemetry.StartOperation(ctx, "registry.List")
	defer telemetry.EndOperation(span, &err)
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("reading flows directory: %w", err)
	}

	var flows []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name, ok := strings.CutSuffix(entry.Name(), flowFileExtension)
		if ok && ValidateFlowName(name) == nil {
			flows = append(flows, name)
		}
	}

	sort.Strings(flows)
	return flows, nil
}

// Get returns the content of a flow file.
func (r *FileFlowRegistry) Get(ctx context.Context, name string) (_ []byte, err error) {
	_, span := telemetry.StartOperation(ctx, "registry.Get", attribute.String("flow", name))
	defer telemetry.EndOperation(span, &err)
	if err := ValidateFlowName(name); err != nil {
		return nil, err
	}

	flowPath := r.Path(name)
	//gosec:disable G304 -- Explicitly allowed to use base location
	data, err := os.ReadFile(flowPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrFlowNotFound, name)
		}
		return nil, fmt.Errorf("reading flow file: %w", err)
	}

	return data, nil
}

// Delete removes a flow file.
func (r *FileFlowRegistry) Delete(ctx context.Context, name string) (err error) {
	_, span := telemetry.StartOperation(ctx, "registry.Delete", attribute.String("flow", name))
	defer telemetry.EndOperation(span, &err)
	if err := ValidateFlowName(name); err != nil {
		return err
	}

	flowPath := r.Path(name)
	if _, err := os.Stat(flowPath); os.IsNotExist(err) {
		return fmt.Errorf("%w: %s", ErrFlowNotFound, name)
	}

	if err := os.Remove(flowPath); err != nil {
		return fmt.Errorf("deleting flow file: %w", err)
	}

	return nil
}

// Add creates or replaces a flow file.
func (r *FileFlowRegistry) Add(ctx context.Context, name string, content []byte) (err error) {
	_, span := telemetry.StartOperation(ctx, "registry.Add", attribute.String("flow", name))
	defer telemetry.EndOperation(span, &err)
	if err := ValidateFlowName(name); err != nil {
		return err
	}

	flowPath := r.Path(name)
	if err := atomicfile.Write(flowPath, content); err != nil {
		return fmt.Errorf("writing flow file: %w", err)
	}

	return nil
}

// Rename renames a flow from oldName to newName. It links the file to the new name first, which unlike a rename fails
// if that exists, also when it was added meanwhile.
func (r *FileFlowRegistry) Rename(ctx context.Context, oldName, newName string) (err error) {
	_, span := telemetry.StartOperation(ctx, "registry.Rename", attribute.String("flow", oldName),
		attribute.String("new_flow", newName))
	defer telemetry.EndOperation(span, &err)
	// Validate both names
	if err := ValidateFlowName(oldName); err != nil {
		return err
	}
	if err := ValidateFlowName(newName); err != nil {
		return err
	}

	oldPath := r.Path(oldName)
	newPath := r.Path(newName)
	if err := os.Link(oldPath, newPath); err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("%w: %s", ErrFlowNotFound, oldName)
		case errors.Is(err, fs.ErrExist):
			return fmt.Errorf("%w: %s", ErrFlowExists, newName)
		}
		return fmt.Errorf("renaming flow file: %w", err)
	}
	if err := os.Remove(oldPath); err != nil {
		return fmt.Errorf("removing old flow file: %w", err)
	}
	return nil
}

// ValidateFlowName checks if a flow name is valid.
func ValidateFlowName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: empty flow name", ErrInvalidFlowName)
	}
	if !flowNamePattern.MatchString(name) {
		return fmt.Errorf("%w: must contain only alphanumeric characters, underscores, and hyphens", ErrInvalidFlowName)
	}
	return nil
}
