package auth

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestKeyStore(t *testing.T) *KeyStore {
	t.Helper()
	store, err := NewKeyStore(filepath.Join(t.TempDir(), "state", "keys.json"))
	require.NoError(t, err)
	return store
}

func TestKeyStore_CreateAndAuthenticate(t *testing.T) {
	store := newTestKeyStore(t)

	key, secret, err := store.Create(" deploy ", []Role{RoleJobswrite}, nil, "alice")
	require.NoError(t, err)
	assert.Equal(t, "deploy", key.Name)
	assert.Equal(t, "alice", key.CreatedBy)
	assert.True(t, strings.HasPrefix(secret, keyPrefix+key.ID+"_"))
	assert.LessOrEqual(t, len(secret)-len(keyPrefix+key.ID+"_"), 72, "bcrypt only reads 72 bytes")

	user := store.Authenticate(secret)
	require.NotNil(t, user)
	assert.Equal(t, "key:deploy", user.Name)
	assert.Equal(t, []Role{RoleJobswrite}, user.Roles)

	assert.Nil(t, store.Authenticate(secret+"x"))
	assert.Nil(t, store.Authenticate(keyPrefix+key.ID))
	assert.Nil(t, store.Authenticate(keyPrefix+"0000000000000000_"+strings.Split(secret, "_")[2]))
	assert.Nil(t, store.Authenticate("some-file-key"))
}

func TestKeyStore_Persists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	store, err := NewKeyStore(path)
	require.NoError(t, err)
	key, secret, err := store.Create("deploy", nil, nil, "")
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), strings.Split(secret, "_")[2], "the secret must not be stored")

	reloaded, err := NewKeyStore(path)
	require.NoError(t, err)
	assert.Equal(t, []APIKey{key}, reloaded.List())
	assert.NotNil(t, reloaded.Authenticate(secret))
}

func TestKeyStore_UpdateAndDelete(t *testing.T) {
	store := newTestKeyStore(t)
	key, secret, err := store.Create("deploy", []Role{RoleJobsread}, nil, "")
	require.NoError(t, err)

	updated, err := store.Update(key.ID, "renamed", []Role{RoleFlowsread}, nil)
	require.NoError(t, err)
	assert.Equal(t, "renamed", updated.Name)
	assert.Equal(t, key.CreatedAt, updated.CreatedAt)
	assert.Equal(t, []Role{RoleFlowsread}, store.Authenticate(secret).Roles)

	require.NoError(t, store.Delete(key.ID))
	assert.Nil(t, store.Authenticate(secret))
	assert.ErrorIs(t, store.Delete(key.ID), ErrKeyNotFound)
	_, err = store.Update(key.ID, "x", nil, nil)
	assert.ErrorIs(t, err, ErrKeyNotFound)
	_, err = store.Get(key.ID)
	assert.ErrorIs(t, err, ErrKeyNotFound)
}

func TestKeyStore_Validation(t *testing.T) {
	store := newTestKeyStore(t)
	past := time.Now().Add(-time.Minute)

	_, _, err := store.Create(" ", nil, nil, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, _, err = store.Create(strings.Repeat("x", keyNameMaxLength+1), nil, nil, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, _, err = store.Create("deploy", []Role{"jobs:admin"}, nil, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, _, err = store.Create("deploy", nil, &past, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	assert.Empty(t, store.List())
}

func TestKeyStore_Expired(t *testing.T) {
	store := newTestKeyStore(t)
	future := time.Now().Add(time.Hour)
	key, secret, err := store.Create("deploy", nil, &future, "")
	require.NoError(t, err)
	require.NotNil(t, store.Authenticate(secret))

	expire(store, key.ID)
	assert.Nil(t, store.Authenticate(secret))
}

// expire lets a key expire without counting as a change, as time passing does.
func expire(store *KeyStore, id string) {
	store.mu.Lock()
	defer store.mu.Unlock()
	expired := *store.keys[id]
	past := time.Now().Add(-time.Second)
	expired.ExpiresAt = &past
	store.keys[id] = &expired
}

// The limiter caches keys which passed, so it must notice changes and expiry.
func TestKeyStore_LimiterCache(t *testing.T) {
	fileAuth := newTestFileAuthenticator(t)
	serve := func(h http.Handler, key string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(HeaderAPIKey, key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	setup := func(t *testing.T) (*KeyStore, http.Handler) {
		store := newTestKeyStore(t)
		multi := NewMultiAuthenticator(store, fileAuth)
		handler := Middleware(multi, nil, true, LoginLimits{})(RequireRole(RoleJobsread)(http.NotFoundHandler()))
		return store, handler
	}

	t.Run("revoked", func(t *testing.T) {
		store, handler := setup(t)
		key, secret, err := store.Create("deploy", []Role{RoleJobsread}, nil, "")
		require.NoError(t, err)
		require.Equal(t, http.StatusNotFound, serve(handler, secret))

		require.NoError(t, store.Delete(key.ID))
		assert.Equal(t, http.StatusUnauthorized, serve(handler, secret))
	})

	t.Run("roles removed", func(t *testing.T) {
		store, handler := setup(t)
		key, secret, err := store.Create("deploy", []Role{RoleJobsread}, nil, "")
		require.NoError(t, err)
		require.Equal(t, http.StatusNotFound, serve(handler, secret))

		_, err = store.Update(key.ID, "deploy", nil, nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusForbidden, serve(handler, secret))
	})

	t.Run("expired", func(t *testing.T) {
		user := &User{Name: "deploy", Roles: []Role{RoleJobsread}, ExpiresAt: time.Now().Add(time.Hour)}
		keys := newMockAuthenticator(map[string]*User{"key": user})
		handler := Middleware(keys, nil, true, LoginLimits{})(http.NotFoundHandler())
		require.Equal(t, http.StatusNotFound, serve(handler, "key"))

		// time passes for the cached user, while the store no longer accepts the key
		user.ExpiresAt = time.Now().Add(-time.Second)
		delete(keys.users, "key")
		assert.Equal(t, http.StatusUnauthorized, serve(handler, "key"))
	})
}

func newTestFileAuthenticator(t *testing.T) *FileAuthenticator {
	t.Helper()
	hash, err := HashKey("file-key")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "auth")
	require.NoError(t, os.WriteFile(path, []byte("admin:"+string(hash)+":jobs:read\n"), 0600))
	fileAuth, err := NewFileAuthenticator(path)
	require.NoError(t, err)
	return fileAuth
}
