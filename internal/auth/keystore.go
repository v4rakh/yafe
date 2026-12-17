package auth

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

// KeyStore persists API keys. Secrets are hashed before they reach it, so a store never sees them.
type KeyStore interface {
	List(ctx context.Context) ([]StoredKey, error)
	// Get returns ErrKeyNotFound if there is no key with id.
	Get(ctx context.Context, id string) (StoredKey, error)
	// Create returns ErrKeyExists if there is a key with the same id.
	Create(ctx context.Context, key StoredKey) error
	// Update replaces the key with the same id, or returns ErrKeyNotFound.
	Update(ctx context.Context, key StoredKey) error
	// Delete returns ErrKeyNotFound if there is no key with id.
	Delete(ctx context.Context, id string) error
}

// StoredKey is an API key as it is stored.
type StoredKey struct {
	APIKey
	Hash string `json:"hash"` // bcrypt hash of the secret
}

// FileKeyStore stores API keys in a JSON file.
type FileKeyStore struct {
	path string
	mu   sync.RWMutex
	keys map[string]StoredKey // replaced on every change, never modified
}

// NewFileKeyStore loads the keys from path, which doesn't have to exist yet.
func NewFileKeyStore(path string) (*FileKeyStore, error) {
	s := &FileKeyStore{path: path, keys: make(map[string]StoredKey)}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("creating API keys directory: %w", err)
	}

	//gosec:disable G304 -- Explicitly allowed to use any location
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading API keys: %w", err)
	}

	var keys []StoredKey
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("parsing API keys: %w", err)
	}
	for _, key := range keys {
		s.keys[key.ID] = key
	}
	return s, nil
}

// List returns all keys, sorted by id.
func (s *FileKeyStore) List(ctx context.Context) (_ []StoredKey, err error) {
	_, span := telemetry.StartOperation(ctx, "keys.List")
	defer telemetry.EndOperation(span, &err)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedKeys(s.keys), nil
}

func (s *FileKeyStore) Get(ctx context.Context, id string) (_ StoredKey, err error) {
	_, span := telemetry.StartOperation(ctx, "keys.Get", attribute.String("key.id", id))
	defer telemetry.EndOperation(span, &err)
	s.mu.RLock()
	defer s.mu.RUnlock()

	key, found := s.keys[id]
	if !found {
		return StoredKey{}, ErrKeyNotFound
	}
	return key, nil
}

func (s *FileKeyStore) Create(ctx context.Context, key StoredKey) (err error) {
	_, span := telemetry.StartOperation(ctx, "keys.Create", attribute.String("key.id", key.ID))
	defer telemetry.EndOperation(span, &err)
	return s.change(func(keys map[string]StoredKey) error {
		if _, found := keys[key.ID]; found {
			return ErrKeyExists
		}
		keys[key.ID] = key
		return nil
	})
}

func (s *FileKeyStore) Update(ctx context.Context, key StoredKey) (err error) {
	_, span := telemetry.StartOperation(ctx, "keys.Update", attribute.String("key.id", key.ID))
	defer telemetry.EndOperation(span, &err)
	return s.change(func(keys map[string]StoredKey) error {
		if _, found := keys[key.ID]; !found {
			return ErrKeyNotFound
		}
		keys[key.ID] = key
		return nil
	})
}

func (s *FileKeyStore) Delete(ctx context.Context, id string) (err error) {
	_, span := telemetry.StartOperation(ctx, "keys.Delete", attribute.String("key.id", id))
	defer telemetry.EndOperation(span, &err)
	return s.change(func(keys map[string]StoredKey) error {
		if _, found := keys[id]; !found {
			return ErrKeyNotFound
		}
		delete(keys, id)
		return nil
	})
}

// change applies fn to a copy of the keys, which replaces them once it is written.
func (s *FileKeyStore) change(fn func(map[string]StoredKey) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	keys := maps.Clone(s.keys)
	if err := fn(keys); err != nil {
		return err
	}
	data, err := json.MarshalIndent(sortedKeys(keys), "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling API keys: %w", err)
	}

	if err := atomicfile.Write(s.path, data); err != nil {
		return fmt.Errorf("writing API keys: %w", err)
	}
	s.keys = keys
	return nil
}

func sortedKeys(keys map[string]StoredKey) []StoredKey {
	return slices.SortedFunc(maps.Values(keys), func(a, b StoredKey) int { return strings.Compare(a.ID, b.ID) })
}
