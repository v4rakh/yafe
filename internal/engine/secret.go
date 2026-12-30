package engine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
)

// SecretSource defines where to read a secret from.
type SecretSource struct {
	Env   string `yaml:"env"`   // environment variable name
	File  string `yaml:"file"`  // file path
	Store string `yaml:"store"` // name in yafe's secret store, only for jobs of flows granted the secret
}

// SecretDeclaration defines a secret requirement.
type SecretDeclaration struct {
	Name     string       `yaml:"name"`     // secret identifier
	From     SecretSource `yaml:"from"`     // source configuration
	Optional bool         `yaml:"optional"` // a missing secret is empty instead of failing the flow
}

// SecretManager handles secret resolution and masking.
type SecretManager struct {
	secrets map[string]string
	stored  map[string]string // values of the store granted to the flow, nil = no store
	sandbox *Sandbox          // yafe reads sources outside of it, so limits them to what steps can see, nil = no limit
	env     []string          // environment of sandboxed steps, NAME=value
}

// NewSecretManager creates a new secret manager.
func NewSecretManager() *SecretManager {
	return &SecretManager{
		secrets: make(map[string]string),
	}
}

// Load resolves and loads secrets from their declared sources.
func (m *SecretManager) Load(declarations []SecretDeclaration) error {
	for _, decl := range declarations {
		value, err := m.resolveSecret(decl)
		if err != nil && (!decl.Optional || !secretMissing(err)) {
			return fmt.Errorf("secret %q: %w", decl.Name, err)
		}
		m.secrets[decl.Name] = value
	}
	return nil
}

// secretMissing reports whether a secret doesn't exist, as opposed to one which can't be read, e.g. because the sandbox
// denies its file. Only the former is empty when optional, so a misconfiguration still fails the flow.
func secretMissing(err error) bool {
	return errors.Is(err, ErrSecretNotGranted) || errors.Is(err, ErrSecretStoreUnavailable) ||
		errors.Is(err, ErrSecretEnvNotSet) || errors.Is(err, fs.ErrNotExist)
}

// resolveSecret reads the secret value from its source.
func (m *SecretManager) resolveSecret(decl SecretDeclaration) (string, error) {
	if decl.From.Store != "" {
		if m.stored == nil {
			return "", fmt.Errorf("%w: %s", ErrSecretStoreUnavailable, decl.From.Store)
		}
		value, ok := m.stored[decl.From.Store]
		if !ok {
			return "", fmt.Errorf("%w: %s", ErrSecretNotGranted, decl.From.Store)
		}
		return value, nil
	}

	// Try environment variable first
	if decl.From.Env != "" {
		value, ok := m.lookupEnv(decl.From.Env)
		if ok {
			return value, nil
		}
		// If file is also specified, try that as fallback
		if decl.From.File == "" {
			return "", fmt.Errorf("%w: %s", ErrSecretEnvNotSet, decl.From.Env)
		}
	}

	// Try file
	if decl.From.File != "" {
		data, err := m.readFile(decl.From.File)
		if err != nil {
			return "", fmt.Errorf("%w: %s: %w", ErrSecretFileRead, decl.From.File, err)
		}
		return strings.TrimSpace(string(data)), nil
	}

	return "", ErrSecretSourceEmpty
}

// lookupEnv reads a variable of yafe's environment, or only of the steps' one with a sandbox.
func (m *SecretManager) lookupEnv(name string) (string, bool) {
	if m.sandbox == nil {
		return os.LookupEnv(name)
	}
	for _, env := range m.env {
		if value, ok := strings.CutPrefix(env, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// readFile reads a file, with a sandbox only one the steps could read themselves.
func (m *SecretManager) readFile(path string) ([]byte, error) {
	//gosec:disable G304 -- Flows may read any file without a sandbox, checked below with one
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	if m.sandbox != nil {
		if err := m.sandbox.checkReadable(f); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(f)
}

// Get retrieves a secret value by name.
func (m *SecretManager) Get(name string) (string, bool) {
	value, ok := m.secrets[name]
	return value, ok
}

// Mask replaces all secret values in the input string with the mask. It replaces the longest first, so a secret
// containing another one is masked as a whole.
func (m *SecretManager) Mask(input string) string {
	values := slices.SortedFunc(maps.Values(m.secrets), func(a, b string) int { return len(b) - len(a) })
	for _, value := range values {
		if value != "" {
			input = strings.ReplaceAll(input, value, secretMask)
		}
	}
	return input
}

// Clone creates a copy of the secret manager.
func (m *SecretManager) Clone() *SecretManager {
	clone := NewSecretManager()
	clone.stored = m.stored
	clone.sandbox = m.sandbox
	clone.env = m.env
	for name, value := range m.secrets {
		clone.secrets[name] = value
	}
	return clone
}

// Clear zeros out all secret values.
func (m *SecretManager) Clear() {
	for name := range m.secrets {
		m.secrets[name] = ""
	}
	m.secrets = nil
	m.stored = nil
}

// Set sets a secret value directly. Primarily used for testing.
func (m *SecretManager) Set(name, value string) {
	m.secrets[name] = value
}
