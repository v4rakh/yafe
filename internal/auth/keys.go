package auth

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	keyPrefix        = "yafe_"
	keyIDBytes       = 8
	keySecretBytes   = 32 // base64 keeps the secret within the 72 bytes bcrypt reads
	keyNameMaxLength = 100
	keyUserPrefix    = "key:"
)

var (
	ErrKeyNotFound = errors.New("API key not found")
	ErrInvalidKey  = errors.New("invalid API key")
)

// APIKey is an API key managed at runtime, without its secret.
type APIKey struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Roles     []Role     `json:"roles"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type storedKey struct {
	APIKey
	Hash string `json:"hash"` // bcrypt hash of the secret
}

// KeyStore manages API keys at runtime and stores them in a JSON file.
// Keys look like yafe_<id>_<secret>, so only the key with that id is checked.
type KeyStore struct {
	path       string
	mu         sync.RWMutex
	keys       map[string]*storedKey // replaced on every change, never modified
	generation atomic.Uint64         // counts changes, so caches of users know when to forget them
}

// NewKeyStore loads the keys from path, which doesn't have to exist yet.
func NewKeyStore(path string) (*KeyStore, error) {
	s := &KeyStore{path: path, keys: make(map[string]*storedKey)}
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

	var keys []*storedKey
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("parsing API keys: %w", err)
	}
	for _, key := range keys {
		s.keys[key.ID] = key
	}
	return s, nil
}

// Generation changes whenever a key is created, changed or deleted.
func (s *KeyStore) Generation() uint64 {
	return s.generation.Load()
}

// List returns all keys, oldest first.
func (s *KeyStore) List() []APIKey {
	s.mu.RLock()
	defer s.mu.RUnlock()

	keys := make([]APIKey, 0, len(s.keys))
	for _, key := range s.keys {
		keys = append(keys, key.APIKey)
	}
	slices.SortFunc(keys, func(a, b APIKey) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return keys
}

// Get returns the key with id.
func (s *KeyStore) Get(id string) (APIKey, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	key, found := s.keys[id]
	if !found {
		return APIKey{}, ErrKeyNotFound
	}
	return key.APIKey, nil
}

// Create adds a key and returns it together with the secret key, which is not stored.
func (s *KeyStore) Create(name string, roles []Role, expiresAt *time.Time, createdBy string) (APIKey, string, error) {
	name, roles, err := validateKey(name, roles, expiresAt)
	if err != nil {
		return APIKey{}, "", err
	}

	idBytes := make([]byte, keyIDBytes)
	secretBytes := make([]byte, keySecretBytes)
	_, _ = rand.Read(idBytes) // never returns an error
	_, _ = rand.Read(secretBytes)
	id := hex.EncodeToString(idBytes)
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)

	hash, err := HashKey(secret)
	if err != nil {
		return APIKey{}, "", err
	}

	key := &storedKey{
		APIKey: APIKey{
			ID:        id,
			Name:      name,
			Roles:     roles,
			CreatedBy: createdBy,
			CreatedAt: time.Now().UTC().Truncate(time.Second),
			ExpiresAt: expiresAt,
		},
		Hash: string(hash),
	}

	err = s.change(func(keys map[string]*storedKey) error {
		keys[id] = key
		return nil
	})
	if err != nil {
		return APIKey{}, "", err
	}
	return key.APIKey, keyPrefix + id + "_" + secret, nil
}

// Update changes name, roles and expiry of the key with id.
func (s *KeyStore) Update(id, name string, roles []Role, expiresAt *time.Time) (APIKey, error) {
	name, roles, err := validateKey(name, roles, expiresAt)
	if err != nil {
		return APIKey{}, err
	}

	var updated storedKey
	err = s.change(func(keys map[string]*storedKey) error {
		key, found := keys[id]
		if !found {
			return ErrKeyNotFound
		}
		updated = *key
		updated.Name = name
		updated.Roles = roles
		updated.ExpiresAt = expiresAt
		keys[id] = &updated
		return nil
	})
	return updated.APIKey, err
}

// Delete revokes the key with id.
func (s *KeyStore) Delete(id string) error {
	return s.change(func(keys map[string]*storedKey) error {
		if _, found := keys[id]; !found {
			return ErrKeyNotFound
		}
		delete(keys, id)
		return nil
	})
}

// change applies fn to a copy of the keys, which replaces them once it is written.
func (s *KeyStore) change(fn func(map[string]*storedKey) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	keys := maps.Clone(s.keys)
	if err := fn(keys); err != nil {
		return err
	}
	if err := s.write(keys); err != nil {
		return err
	}

	s.keys = keys
	s.generation.Add(1)
	return nil
}

func (s *KeyStore) write(keys map[string]*storedKey) error {
	list := slices.SortedFunc(maps.Values(keys), func(a, b *storedKey) int { return strings.Compare(a.ID, b.ID) })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling API keys: %w", err)
	}

	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return fmt.Errorf("writing API keys: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("renaming API keys: %w", err)
	}
	return nil
}

// Authenticate returns the user of a valid, unexpired key.
func (s *KeyStore) Authenticate(key string) *User {
	rest, ok := strings.CutPrefix(key, keyPrefix)
	if !ok {
		return nil
	}
	id, secret, ok := strings.Cut(rest, "_") // the id is hex, so the first _ ends it
	if !ok {
		return nil
	}

	s.mu.RLock()
	stored := s.keys[id]
	s.mu.RUnlock()
	if stored == nil {
		return nil
	}

	user := &User{Name: keyUserPrefix + stored.Name, Hash: []byte(stored.Hash), Roles: stored.Roles}
	if stored.ExpiresAt != nil {
		user.ExpiresAt = *stored.ExpiresAt
	}
	if user.Expired(time.Now()) || !user.ValidateKey(secret) {
		return nil
	}
	return user
}

// validateKey returns the trimmed name, and roles which encode as a list.
func validateKey(name string, roles []Role, expiresAt *time.Time) (string, []Role, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > keyNameMaxLength {
		return "", nil, fmt.Errorf("%w: name must have 1 to %d characters", ErrInvalidKey, keyNameMaxLength)
	}
	for _, role := range roles {
		if !role.IsValid() {
			return "", nil, fmt.Errorf("%w: %s is not a valid role", ErrInvalidKey, role)
		}
	}
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return "", nil, fmt.Errorf("%w: expiry must be in the future", ErrInvalidKey)
	}
	if roles == nil {
		roles = []Role{}
	}
	return name, roles, nil
}
