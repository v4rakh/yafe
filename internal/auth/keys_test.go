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

func newTestKeyStore(t *testing.T) *KeyManager {
	t.Helper()
	return newKeyManager(t, filepath.Join(t.TempDir(), "state", "keys.json"))
}

func newKeyManager(t *testing.T, path string) *KeyManager {
	t.Helper()
	store, err := NewFileKeyStore(path)
	require.NoError(t, err)
	return NewKeyManager(store)
}

func TestKeyManager_CreateAndAuthenticate(t *testing.T) {
	store := newTestKeyStore(t)

	key, secret, err := store.Create(t.Context(), " deploy ", []Role{RoleJobswrite}, nil, "alice")
	require.NoError(t, err)
	assert.Equal(t, "deploy", key.Name)
	assert.Equal(t, "alice", key.CreatedBy)
	assert.True(t, strings.HasPrefix(secret, keyPrefix+key.ID+"_"))
	assert.LessOrEqual(t, len(secret)-len(keyPrefix+key.ID+"_"), 72, "bcrypt only reads 72 bytes")

	user := store.Authenticate(t.Context(), secret)
	require.NotNil(t, user)
	assert.Equal(t, "key:deploy", user.Name)
	assert.Equal(t, []Role{RoleJobswrite}, user.Roles)

	assert.Nil(t, store.Authenticate(t.Context(), secret+"x"))
	assert.Nil(t, store.Authenticate(t.Context(), keyPrefix+key.ID))
	assert.Nil(t, store.Authenticate(t.Context(), keyPrefix+"0000000000000000_"+strings.TrimPrefix(secret, keyPrefix+key.ID+"_")))
	assert.Nil(t, store.Authenticate(t.Context(), "some-file-key"))
}

func TestKeyManager_Persists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	store := newKeyManager(t, path)
	key, secret, err := store.Create(t.Context(), "deploy", nil, nil, "")
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), strings.TrimPrefix(secret, keyPrefix+key.ID+"_"), "the secret must not be stored")

	reloaded := newKeyManager(t, path)
	assert.Equal(t, []APIKey{key}, listKeys(t, reloaded))
	assert.NotNil(t, reloaded.Authenticate(t.Context(), secret))
}

// Secrets are base64url, so they can start with or contain _; only the first _ after the prefix ends the id.
func TestKeyManager_SecretWithUnderscores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	store := newKeyManager(t, path)
	const id, secret = "0123456789abcdef", "_lead_inner"
	hash, err := HashKey(secret)
	require.NoError(t, err)
	require.NoError(t, store.store.Create(t.Context(), StoredKey{APIKey: APIKey{ID: id, Name: "deploy"}, Hash: string(hash)}))

	assert.NotNil(t, store.Authenticate(t.Context(), keyPrefix+id+"_"+secret))
	assert.Nil(t, store.Authenticate(t.Context(), keyPrefix+id+secret), "the separator is required")
	assert.Nil(t, store.Authenticate(t.Context(), keyPrefix+id+"_"+strings.TrimPrefix(secret, "_")))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), secret, "the secret must not be stored")
}

func TestKeyManager_UpdateAndDelete(t *testing.T) {
	store := newTestKeyStore(t)
	key, secret, err := store.Create(t.Context(), "deploy", []Role{RoleJobsread}, nil, "")
	require.NoError(t, err)

	updated, err := store.Update(t.Context(), key.ID, "renamed", []Role{RoleFlowsread}, nil)
	require.NoError(t, err)
	assert.Equal(t, "renamed", updated.Name)
	assert.Equal(t, key.CreatedAt, updated.CreatedAt)
	assert.Equal(t, []Role{RoleFlowsread}, store.Authenticate(t.Context(), secret).Roles)

	require.NoError(t, store.Delete(t.Context(), key.ID))
	assert.Nil(t, store.Authenticate(t.Context(), secret))
	assert.ErrorIs(t, store.Delete(t.Context(), key.ID), ErrKeyNotFound)
	_, err = store.Update(t.Context(), key.ID, "x", nil, nil)
	assert.ErrorIs(t, err, ErrKeyNotFound)
	_, err = store.Get(t.Context(), key.ID)
	assert.ErrorIs(t, err, ErrKeyNotFound)
}

func TestKeyManager_Validation(t *testing.T) {
	store := newTestKeyStore(t)
	past := time.Now().Add(-time.Minute)

	_, _, err := store.Create(t.Context(), " ", nil, nil, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, _, err = store.Create(t.Context(), strings.Repeat("x", keyNameMaxLength+1), nil, nil, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, _, err = store.Create(t.Context(), "deploy", []Role{"jobs:admin"}, nil, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	_, _, err = store.Create(t.Context(), "deploy", nil, &past, "")
	assert.ErrorIs(t, err, ErrInvalidKey)
	assert.Empty(t, listKeys(t, store))
}

func TestKeyManager_Expired(t *testing.T) {
	store := newTestKeyStore(t)
	future := time.Now().Add(time.Hour)
	key, secret, err := store.Create(t.Context(), "deploy", nil, &future, "")
	require.NoError(t, err)
	require.NotNil(t, store.Authenticate(t.Context(), secret))

	expire(t, store, key.ID)
	assert.Nil(t, store.Authenticate(t.Context(), secret))
}

// expire lets a key expire without counting as a change, as time passing does.
func expire(t *testing.T, m *KeyManager, id string) {
	t.Helper()
	key, err := m.store.Get(t.Context(), id)
	require.NoError(t, err)
	past := time.Now().Add(-time.Second)
	key.ExpiresAt = &past
	require.NoError(t, m.store.Update(t.Context(), key))
}

func listKeys(t *testing.T, m *KeyManager) []APIKey {
	t.Helper()
	keys, err := m.List(t.Context())
	require.NoError(t, err)
	return keys
}

// The limiter caches keys which passed, so it must notice changes and expiry.
func TestKeyManager_LimiterCache(t *testing.T) {
	fileAuth := newTestFileAuthenticator(t)
	serve := func(h http.Handler, key string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(HeaderAPIKey, key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	setup := func(t *testing.T) (*KeyManager, http.Handler) {
		store := newTestKeyStore(t)
		multi := NewMultiAuthenticator(store, fileAuth)
		handler := Middleware(multi, nil, true, LoginLimits{})(RequireRole(RoleJobsread)(http.NotFoundHandler()))
		return store, handler
	}

	t.Run("revoked", func(t *testing.T) {
		store, handler := setup(t)
		key, secret, err := store.Create(t.Context(), "deploy", []Role{RoleJobsread}, nil, "")
		require.NoError(t, err)
		require.Equal(t, http.StatusNotFound, serve(handler, secret))

		require.NoError(t, store.Delete(t.Context(), key.ID))
		assert.Equal(t, http.StatusUnauthorized, serve(handler, secret))
	})

	t.Run("roles removed", func(t *testing.T) {
		store, handler := setup(t)
		key, secret, err := store.Create(t.Context(), "deploy", []Role{RoleJobsread}, nil, "")
		require.NoError(t, err)
		require.Equal(t, http.StatusNotFound, serve(handler, secret))

		_, err = store.Update(t.Context(), key.ID, "deploy", nil, nil)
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
