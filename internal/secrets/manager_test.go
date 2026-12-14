package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testKey(b byte) []byte {
	return bytes.Repeat([]byte{b}, KeySize)
}

func newTestManager(t *testing.T, path string, key []byte) (*Manager, error) {
	t.Helper()
	store, err := NewFileStore(path)
	require.NoError(t, err)
	return NewManager(t.Context(), store, key)
}

func newTestStore(t *testing.T) (*Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secrets.json")
	store, err := newTestManager(t, path, testKey(1))
	require.NoError(t, err)
	return store, path
}

func TestManager_Lifecycle(t *testing.T) {
	store, path := newTestStore(t)

	created, err := store.Create(t.Context(), "token", "s3cret-value", []string{"deploy", "build", "deploy"}, "alice")
	require.NoError(t, err)
	assert.Equal(t, []string{"build", "deploy"}, created.Flows)
	assert.Equal(t, "alice", created.CreatedBy)

	_, err = store.Create(t.Context(), "token", "other", nil, "")
	require.ErrorIs(t, err, ErrSecretExists)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "s3cret-value")

	values, err := store.ForFlow(t.Context(), "deploy")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"token": "s3cret-value"}, values)

	values, err = store.ForFlow(t.Context(), "other")
	require.NoError(t, err)
	assert.Empty(t, values)

	// Without a value, only the flows change
	_, err = store.Update(t.Context(), "token", nil, []string{"other"})
	require.NoError(t, err)
	values, err = store.ForFlow(t.Context(), "other")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"token": "s3cret-value"}, values)
	assert.False(t, granted(t, store, "deploy"))

	value := "new-value"
	_, err = store.Update(t.Context(), "token", &value, []string{"other"})
	require.NoError(t, err)

	reloaded, err := newTestManager(t, path, testKey(1))
	require.NoError(t, err)
	values, err = reloaded.ForFlow(t.Context(), "other")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"token": "new-value"}, values)
	assert.Equal(t, list(t, store), list(t, reloaded))

	require.NoError(t, store.Delete(t.Context(), "token"))
	require.ErrorIs(t, store.Delete(t.Context(), "token"), ErrSecretNotFound)
	assert.Empty(t, list(t, store))
}

func TestManager_Validation(t *testing.T) {
	store, _ := newTestStore(t)

	_, err := store.Create(t.Context(), "../escape", "value", nil, "")
	require.ErrorIs(t, err, ErrInvalidSecret)
	_, err = store.Create(t.Context(), "token", "", nil, "")
	require.ErrorIs(t, err, ErrInvalidSecret)
	_, err = store.Create(t.Context(), "token", "value", []string{"bad/flow"}, "")
	require.ErrorIs(t, err, ErrInvalidSecret)

	_, err = store.Create(t.Context(), "token", "value", nil, "")
	require.NoError(t, err)
	empty := ""
	_, err = store.Update(t.Context(), "token", &empty, nil)
	require.ErrorIs(t, err, ErrInvalidSecret)
	_, err = store.Update(t.Context(), "missing", nil, nil)
	require.ErrorIs(t, err, ErrSecretNotFound)
}

func TestManager_WrongKeyFailsOnLoad(t *testing.T) {
	store, path := newTestStore(t)
	_, err := store.Create(t.Context(), "token", "value", nil, "")
	require.NoError(t, err)

	_, err = newTestManager(t, path, testKey(2))
	require.Error(t, err)
}

func TestManager_ValueIsBoundToName(t *testing.T) {
	store, path := newTestStore(t)
	_, err := store.Create(t.Context(), "a", "value-a", nil, "")
	require.NoError(t, err)
	_, err = store.Create(t.Context(), "b", "value-b", nil, "")
	require.NoError(t, err)

	// Swapping encrypted values in the file must not hand one secret's value to the other
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var list []map[string]any
	require.NoError(t, json.Unmarshal(data, &list))
	list[0]["value"], list[1]["value"] = list[1]["value"], list[0]["value"]
	data, err = json.Marshal(list)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0600))

	_, err = newTestManager(t, path, testKey(1))
	require.Error(t, err)
}

func TestManager_RenameAndRemoveFlow(t *testing.T) {
	store, _ := newTestStore(t)
	_, err := store.Create(t.Context(), "a", "value", []string{"old", "keep"}, "")
	require.NoError(t, err)
	_, err = store.Create(t.Context(), "b", "value", []string{"new"}, "")
	require.NoError(t, err)

	require.NoError(t, store.RenameFlow(t.Context(), "old", "new"))
	a, err := store.Get(t.Context(), "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"keep", "new"}, a.Flows)
	assert.False(t, granted(t, store, "old"))

	require.NoError(t, store.RemoveFlow(t.Context(), "new"))
	a, err = store.Get(t.Context(), "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"keep"}, a.Flows)
	b, err := store.Get(t.Context(), "b")
	require.NoError(t, err)
	assert.Equal(t, []string{}, b.Flows)
}

// staleListStore lists a secret which was deleted after the listing.
type staleListStore struct {
	Store
	deleted StoredSecret
}

func (s staleListStore) List(ctx context.Context) ([]StoredSecret, error) {
	stored, err := s.Store.List(ctx)
	return append([]StoredSecret{s.deleted}, stored...), err
}

func TestManager_RenameFlowSkipsDeletedSecrets(t *testing.T) {
	fileStore, err := NewFileStore(filepath.Join(t.TempDir(), "secrets.json"))
	require.NoError(t, err)
	m, err := NewManager(t.Context(), fileStore, testKey(1))
	require.NoError(t, err)
	_, err = m.Create(t.Context(), "b", "value", []string{"old"}, "")
	require.NoError(t, err)
	m.store = staleListStore{Store: fileStore, deleted: StoredSecret{Secret: Secret{Name: "a", Flows: []string{"old"}}}}

	require.NoError(t, m.RenameFlow(t.Context(), "old", "new"))
	b, err := m.Get(t.Context(), "b")
	require.NoError(t, err)
	assert.Equal(t, []string{"new"}, b.Flows)
}

func TestParseKey(t *testing.T) {
	_, err := ParseKey("dG9vIHNob3J0")
	require.ErrorIs(t, err, ErrInvalidKey)
	_, err = ParseKey("not base64!")
	require.ErrorIs(t, err, ErrInvalidKey)

	key, err := ParseKey(" AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=\n")
	require.NoError(t, err)
	assert.Equal(t, testKey(1), key)
}

func granted(t *testing.T, m *Manager, flows ...string) bool {
	t.Helper()
	granted, err := m.Granted(t.Context(), flows...)
	require.NoError(t, err)
	return granted
}

func list(t *testing.T, m *Manager) []Secret {
	t.Helper()
	secrets, err := m.List(t.Context())
	require.NoError(t, err)
	return secrets
}
