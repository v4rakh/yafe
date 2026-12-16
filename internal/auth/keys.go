package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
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
	ErrKeyExists   = errors.New("API key already exists")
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

// KeyManager creates, changes and checks API keys, which it keeps in a KeyStore.
// Keys look like yafe_<id>_<secret>, so only the key with that id is checked.
type KeyManager struct {
	store      KeyStore
	mu         sync.Mutex    // serializes changes which read a key before writing it
	generation atomic.Uint64 // counts changes, so caches of users know when to forget them
}

// NewKeyManager manages the API keys in store.
func NewKeyManager(store KeyStore) *KeyManager {
	return &KeyManager{store: store}
}

// Generation changes whenever a key is created, changed or deleted.
func (m *KeyManager) Generation() uint64 {
	return m.generation.Load()
}

// List returns all keys, oldest first.
func (m *KeyManager) List(ctx context.Context) ([]APIKey, error) {
	stored, err := m.store.List(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]APIKey, 0, len(stored))
	for _, key := range stored {
		keys = append(keys, key.APIKey)
	}
	slices.SortFunc(keys, func(a, b APIKey) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return keys, nil
}

// Get returns the key with id.
func (m *KeyManager) Get(ctx context.Context, id string) (APIKey, error) {
	key, err := m.store.Get(ctx, id)
	return key.APIKey, err
}

// Create adds a key and returns it together with the secret key, which is not stored.
func (m *KeyManager) Create(ctx context.Context, name string, roles []Role, expiresAt *time.Time, createdBy string) (
	APIKey, string, error,
) {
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

	key := StoredKey{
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
	if err := m.store.Create(ctx, key); err != nil {
		return APIKey{}, "", err
	}
	m.generation.Add(1)
	return key.APIKey, keyPrefix + id + "_" + secret, nil
}

// Update changes name, roles and expiry of the key with id.
func (m *KeyManager) Update(ctx context.Context, id, name string, roles []Role, expiresAt *time.Time) (APIKey, error) {
	name, roles, err := validateKey(name, roles, expiresAt)
	if err != nil {
		return APIKey{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	key, err := m.store.Get(ctx, id)
	if err != nil {
		return APIKey{}, err
	}
	key.Name = name
	key.Roles = roles
	key.ExpiresAt = expiresAt
	if err := m.store.Update(ctx, key); err != nil {
		return APIKey{}, err
	}
	m.generation.Add(1)
	return key.APIKey, nil
}

// Delete revokes the key with id.
func (m *KeyManager) Delete(ctx context.Context, id string) error {
	if err := m.store.Delete(ctx, id); err != nil {
		return err
	}
	m.generation.Add(1)
	return nil
}

// Authenticate returns the user of a valid, unexpired key.
func (m *KeyManager) Authenticate(ctx context.Context, key string) *User {
	rest, ok := strings.CutPrefix(key, keyPrefix)
	if !ok {
		return nil
	}
	id, secret, ok := strings.Cut(rest, "_") // the id is hex, so the first _ ends it
	if !ok {
		return nil
	}

	stored, err := m.store.Get(ctx, id)
	if err != nil {
		if !errors.Is(err, ErrKeyNotFound) {
			log.Error().Err(err).Msg("Failed to read API key")
		}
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
