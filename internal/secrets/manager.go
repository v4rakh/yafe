// Package secrets encrypts secrets, stores them in a Store and hands them only to the flows they are granted to.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// KeySize is the size of the encryption key in bytes, AES-256.
const KeySize = 32

var (
	ErrSecretNotFound = errors.New("secret not found")
	ErrSecretExists   = errors.New("secret already exists")
	ErrInvalidSecret  = errors.New("invalid secret")
	ErrInvalidKey     = errors.New("invalid secrets key")

	errValueRequired = fmt.Errorf("%w: value is required", ErrInvalidSecret)

	// Same rule as for flow names, which are also stored in the grants
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
)

// Secret is a stored secret, without its value.
type Secret struct {
	Name      string    `json:"name"`
	Flows     []string  `json:"flows"` // flows which may use the secret
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Manager validates and encrypts secrets, and keeps track of the flows they are granted to.
type Manager struct {
	store Store
	aead  cipher.AEAD
	mu    sync.Mutex // serializes changes which read a secret before writing it
}

// ParseKey decodes a base64 encoded key of KeySize bytes.
func ParseKey(s string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(key) != KeySize {
		return nil, fmt.Errorf("%w: must be %d bytes, base64 encoded", ErrInvalidKey, KeySize)
	}
	return key, nil
}

// NewManager manages the secrets in store with key. Every stored value must decrypt with key, so a wrong key fails
// here and not when a job runs.
func NewManager(ctx context.Context, store Store, key []byte) (*Manager, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	m := &Manager{store: store, aead: aead}
	stored, err := store.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, secret := range stored {
		if _, err := m.decrypt(secret); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// List returns all secrets, sorted by name.
func (m *Manager) List(ctx context.Context) ([]Secret, error) {
	stored, err := m.store.List(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]Secret, 0, len(stored))
	for _, secret := range stored {
		list = append(list, secret.Secret)
	}
	slices.SortFunc(list, func(a, b Secret) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// Get returns the secret with name.
func (m *Manager) Get(ctx context.Context, name string) (Secret, error) {
	secret, err := m.store.Get(ctx, name)
	return secret.Secret, err
}

// Create adds a secret.
func (m *Manager) Create(ctx context.Context, name, value string, flows []string, createdBy string) (Secret, error) {
	if !namePattern.MatchString(name) {
		return Secret{}, fmt.Errorf("%w: name must have 1 to 100 letters, digits, - or _", ErrInvalidSecret)
	}
	if value == "" {
		return Secret{}, errValueRequired
	}
	flows, err := validateFlows(flows)
	if err != nil {
		return Secret{}, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	secret := StoredSecret{
		Secret: Secret{Name: name, Flows: flows, CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now},
		Value:  m.encrypt(name, value),
	}
	if err := m.store.Create(ctx, secret); err != nil {
		return Secret{}, err
	}
	return secret.Secret, nil
}

// Update changes the flows of the secret with name, and its value unless value is nil.
func (m *Manager) Update(ctx context.Context, name string, value *string, flows []string) (Secret, error) {
	if value != nil && *value == "" {
		return Secret{}, errValueRequired
	}
	flows, err := validateFlows(flows)
	if err != nil {
		return Secret{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	secret, err := m.store.Get(ctx, name)
	if err != nil {
		return Secret{}, err
	}
	secret.Flows = flows
	secret.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	if value != nil {
		secret.Value = m.encrypt(name, *value)
	}
	if err := m.store.Update(ctx, secret); err != nil {
		return Secret{}, err
	}
	return secret.Secret, nil
}

// Delete removes the secret with name.
func (m *Manager) Delete(ctx context.Context, name string) error {
	return m.store.Delete(ctx, name)
}

// Granted reports whether any secret is granted to one of the flows.
func (m *Manager) Granted(ctx context.Context, flows ...string) (bool, error) {
	stored, err := m.store.List(ctx)
	if err != nil {
		return false, err
	}
	for _, secret := range stored {
		for _, flow := range flows {
			if slices.Contains(secret.Flows, flow) {
				return true, nil
			}
		}
	}
	return false, nil
}

// ForFlow returns the values of the secrets granted to flow, by secret name.
func (m *Manager) ForFlow(ctx context.Context, flow string) (map[string]string, error) {
	stored, err := m.store.List(ctx)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string)
	for _, secret := range stored {
		if !slices.Contains(secret.Flows, flow) {
			continue
		}
		value, err := m.decrypt(secret)
		if err != nil {
			return nil, err
		}
		values[secret.Name] = value
	}
	return values, nil
}

// RenameFlow moves the grants of flow from to flow to.
func (m *Manager) RenameFlow(ctx context.Context, from, to string) error {
	return m.replaceFlow(ctx, from, to)
}

// RemoveFlow removes the grants of flow, so a new flow with its name doesn't get them.
func (m *Manager) RemoveFlow(ctx context.Context, flow string) error {
	return m.replaceFlow(ctx, flow, "")
}

// replaceFlow updates the secrets one by one. If one fails, the others keep their change, which never grants a secret
// to a flow it wasn't granted to before. A secret deleted meanwhile is skipped, it has nothing left to grant.
func (m *Manager) replaceFlow(ctx context.Context, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored, err := m.store.List(ctx)
	if err != nil {
		return err
	}
	for _, secret := range stored {
		if !slices.Contains(secret.Flows, from) {
			continue
		}
		secret.Flows = slices.DeleteFunc(slices.Clone(secret.Flows), func(f string) bool { return f == from || f == to })
		if to != "" {
			secret.Flows = append(secret.Flows, to)
			slices.Sort(secret.Flows)
		}
		if err := m.store.Update(ctx, secret); err != nil && !errors.Is(err, ErrSecretNotFound) {
			return err
		}
	}
	return nil
}

func (m *Manager) encrypt(name, value string) string {
	nonce := make([]byte, m.aead.NonceSize())
	_, _ = rand.Read(nonce) // never returns an error
	return base64.StdEncoding.EncodeToString(m.aead.Seal(nonce, nonce, []byte(value), []byte(name)))
}

func (m *Manager) decrypt(secret StoredSecret) (string, error) {
	data, err := base64.StdEncoding.DecodeString(secret.Value)
	if err != nil || len(data) < m.aead.NonceSize() {
		return "", fmt.Errorf("decrypting secret %q: malformed value", secret.Name)
	}
	nonce, ciphertext := data[:m.aead.NonceSize()], data[m.aead.NonceSize():]
	value, err := m.aead.Open(nil, nonce, ciphertext, []byte(secret.Name))
	if err != nil {
		return "", fmt.Errorf("decrypting secret %q, is the key right?: %w", secret.Name, err)
	}
	return string(value), nil
}

// validateFlows returns flows sorted, without duplicates and as a list even when empty.
func validateFlows(flows []string) ([]string, error) {
	for _, flow := range flows {
		if !namePattern.MatchString(flow) {
			return nil, fmt.Errorf("%w: invalid flow name %q", ErrInvalidSecret, flow)
		}
	}
	flows = slices.Compact(slices.Sorted(slices.Values(flows)))
	if flows == nil {
		flows = []string{}
	}
	return flows, nil
}
