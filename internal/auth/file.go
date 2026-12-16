package auth

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

// authFileCheckInterval is how long a change to the auth file takes to apply.
const authFileCheckInterval = 5 * time.Second

// FileAuthenticator loads users from a file, and reloads them when the file changes (see Watch).
type FileAuthenticator struct {
	path       string
	content    []byte // last content read, only used by Watch
	mu         sync.RWMutex
	users      []*User
	generation atomic.Uint64 // counts reloads, so caches of users know when to forget them
}

// NewFileAuthenticator creates an authenticator from a file.
// File format: user:$bcrypt_hash:role1,role2
// Lines starting with # are comments, empty lines are ignored.
func NewFileAuthenticator(path string) (*FileAuthenticator, error) {
	//gosec:disable G304 -- Explicitly allowed to use any location
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("opening auth file: %w", err)
	}

	users, err := parseUsers(content)
	if err != nil {
		return nil, err
	}

	return &FileAuthenticator{path: path, content: content, users: users}, nil
}

// Watch reloads the users when the file changes, until ctx is done.
// A file which can't be read or parsed keeps the previous users.
func (a *FileAuthenticator) Watch(ctx context.Context) {
	ticker := time.NewTicker(authFileCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.reload()
		}
	}
}

func (a *FileAuthenticator) reload() {
	content, err := os.ReadFile(a.path)
	if err != nil {
		log.Error().Err(err).Msg("Failed to reload auth file, keeping previous users")
		return
	}
	if bytes.Equal(content, a.content) {
		return
	}
	a.content = content // also when invalid, so each change is reported once

	users, err := parseUsers(content)
	if err != nil {
		log.Error().Err(err).Msg("Invalid auth file, keeping previous users")
		return
	}

	a.mu.Lock()
	a.users = users
	a.mu.Unlock()
	a.generation.Add(1)
	log.Info().Int("users", len(users)).Msg("Reloaded auth file")
}

// Generation changes whenever the users are reloaded.
func (a *FileAuthenticator) Generation() uint64 {
	return a.generation.Load()
}

func parseUsers(content []byte) ([]*User, error) {
	var users []*User
	scanner := bufio.NewScanner(bytes.NewReader(content))
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())

		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		user, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}

		// Check for duplicate usernames
		for _, existing := range users {
			if existing.Name == user.Name {
				return nil, fmt.Errorf("line %d: duplicate user: %s", lineNum, user.Name)
			}
		}

		users = append(users, user)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading auth file: %w", err)
	}

	return users, nil
}

func parseLine(line string) (*User, error) {
	// Format: user:$bcrypt_hash:role1,role2
	parts := strings.SplitN(line, ":", 3)
	if len(parts) < 2 {
		return nil, errors.New("invalid format, expected user:hash[:roles]")
	}

	name := strings.TrimSpace(parts[0])
	if name == "" {
		return nil, errors.New("empty username")
	}

	hash := strings.TrimSpace(parts[1])
	if hash == "" {
		return nil, errors.New("empty hash")
	}

	// Validate it looks like a bcrypt hash
	if !strings.HasPrefix(hash, "$2") {
		return nil, errors.New("invalid hash format, must be bcrypt (starts with $2)")
	}

	var roles []Role
	if len(parts) == 3 && parts[2] != "" {
		var err error
		roles, err = ParseRoles(parts[2])
		if err != nil {
			return nil, err
		}
	}

	return &User{
		Name:  name,
		Hash:  []byte(hash),
		Roles: roles,
	}, nil
}

// Authenticate finds a user by API key.
func (a *FileAuthenticator) Authenticate(_ context.Context, key string) *User {
	a.mu.RLock()
	users := a.users // reload replaces the slice, so no lock is needed during the slow key checks
	a.mu.RUnlock()

	for _, user := range users {
		if user.ValidateKey(key) {
			return user
		}
	}
	return nil
}

// InlineAuthenticator authenticates a single user configured via flags.
type InlineAuthenticator struct {
	user *User
}

// NewInlineAuthenticator creates an authenticator for a single user.
func NewInlineAuthenticator(name, hash, roles string) (*InlineAuthenticator, error) {
	if name == "" {
		return nil, errors.New("username required")
	}
	if hash == "" {
		return nil, errors.New("hash required")
	}
	if !strings.HasPrefix(hash, "$2") {
		return nil, errors.New("invalid hash format, must be bcrypt (starts with $2)")
	}

	parsedRoles, err := ParseRoles(roles)
	if err != nil {
		return nil, err
	}

	return &InlineAuthenticator{
		user: &User{
			Name:  name,
			Hash:  []byte(hash),
			Roles: parsedRoles,
		},
	}, nil
}

// Authenticate validates the API key.
func (a *InlineAuthenticator) Authenticate(_ context.Context, key string) *User {
	if a.user.ValidateKey(key) {
		return a.user
	}
	return nil
}

// MultiAuthenticator combines multiple authenticators.
type MultiAuthenticator struct {
	authenticators []Authenticator
}

// NewMultiAuthenticator creates an authenticator that tries multiple sources.
func NewMultiAuthenticator(auths ...Authenticator) *MultiAuthenticator {
	return &MultiAuthenticator{authenticators: auths}
}

// Generation changes whenever one of the authenticators reloads its users.
func (a *MultiAuthenticator) Generation() uint64 {
	var sum uint64
	for _, auth := range a.authenticators {
		if reloadable, ok := auth.(interface{ Generation() uint64 }); ok {
			sum += reloadable.Generation()
		}
	}
	return sum
}

// Authenticate tries each authenticator in order.
func (a *MultiAuthenticator) Authenticate(ctx context.Context, key string) *User {
	for _, auth := range a.authenticators {
		if user := auth.Authenticate(ctx, key); user != nil {
			return user
		}
	}
	return nil
}
