package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"git.myservermanager.com/varakh/yafe/internal/atomicfile"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

// Store persists secrets. Values are encrypted before they reach it, so a store never sees them in plain text.
type Store interface {
	List(ctx context.Context) ([]StoredSecret, error)
	// Get returns ErrSecretNotFound if there is no secret with name.
	Get(ctx context.Context, name string) (StoredSecret, error)
	// Create returns ErrSecretExists if there is a secret with the same name.
	Create(ctx context.Context, secret StoredSecret) error
	// Update replaces the secret with the same name, or returns ErrSecretNotFound.
	Update(ctx context.Context, secret StoredSecret) error
	// Delete returns ErrSecretNotFound if there is no secret with name.
	Delete(ctx context.Context, name string) error
}

// StoredSecret is a secret as it is stored.
type StoredSecret struct {
	Secret
	Value string `json:"value"` // base64 of nonce and AES-GCM ciphertext, with the name as additional data
}

// FileStore stores secrets in a JSON file.
type FileStore struct {
	path    string
	mu      sync.RWMutex
	secrets map[string]StoredSecret // replaced on every change, never modified
}

// NewFileStore loads the secrets from path, which doesn't have to exist yet.
func NewFileStore(path string) (*FileStore, error) {
	s := &FileStore{path: path, secrets: make(map[string]StoredSecret)}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("creating secrets directory: %w", err)
	}

	//gosec:disable G304 -- Explicitly allowed to use any location
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading secrets: %w", err)
	}

	var list []StoredSecret
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parsing secrets: %w", err)
	}
	for _, secret := range list {
		s.secrets[secret.Name] = secret
	}
	return s, nil
}

// List returns all secrets, sorted by name.
func (s *FileStore) List(ctx context.Context) (_ []StoredSecret, err error) {
	_, span := telemetry.StartOperation(ctx, "secrets.List")
	defer telemetry.EndOperation(span, &err)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedSecrets(s.secrets), nil
}

func (s *FileStore) Get(ctx context.Context, name string) (_ StoredSecret, err error) {
	_, span := telemetry.StartOperation(ctx, "secrets.Get", attribute.String("secret.name", name))
	defer telemetry.EndOperation(span, &err)
	s.mu.RLock()
	defer s.mu.RUnlock()

	secret, found := s.secrets[name]
	if !found {
		return StoredSecret{}, ErrSecretNotFound
	}
	return secret, nil
}

func (s *FileStore) Create(ctx context.Context, secret StoredSecret) (err error) {
	_, span := telemetry.StartOperation(ctx, "secrets.Create", attribute.String("secret.name", secret.Name))
	defer telemetry.EndOperation(span, &err)
	return s.change(func(secrets map[string]StoredSecret) error {
		if _, found := secrets[secret.Name]; found {
			return ErrSecretExists
		}
		secrets[secret.Name] = secret
		return nil
	})
}

func (s *FileStore) Update(ctx context.Context, secret StoredSecret) (err error) {
	_, span := telemetry.StartOperation(ctx, "secrets.Update", attribute.String("secret.name", secret.Name))
	defer telemetry.EndOperation(span, &err)
	return s.change(func(secrets map[string]StoredSecret) error {
		if _, found := secrets[secret.Name]; !found {
			return ErrSecretNotFound
		}
		secrets[secret.Name] = secret
		return nil
	})
}

func (s *FileStore) Delete(ctx context.Context, name string) (err error) {
	_, span := telemetry.StartOperation(ctx, "secrets.Delete", attribute.String("secret.name", name))
	defer telemetry.EndOperation(span, &err)
	return s.change(func(secrets map[string]StoredSecret) error {
		if _, found := secrets[name]; !found {
			return ErrSecretNotFound
		}
		delete(secrets, name)
		return nil
	})
}

// change applies fn to a copy of the secrets, which replaces them once it is written.
func (s *FileStore) change(fn func(map[string]StoredSecret) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	secrets := maps.Clone(s.secrets)
	if err := fn(secrets); err != nil {
		return err
	}
	data, err := json.MarshalIndent(sortedSecrets(secrets), "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling secrets: %w", err)
	}

	if err := atomicfile.Write(s.path, data); err != nil {
		return fmt.Errorf("writing secrets: %w", err)
	}
	s.secrets = secrets
	return nil
}

func sortedSecrets(secrets map[string]StoredSecret) []StoredSecret {
	return slices.SortedFunc(maps.Values(secrets), func(a, b StoredSecret) int { return strings.Compare(a.Name, b.Name) })
}
