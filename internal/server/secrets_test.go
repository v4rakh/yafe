package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"git.myservermanager.com/varakh/yafe/internal/engine"
	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/secrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSecretStore(t *testing.T, dir string) *secrets.Manager {
	t.Helper()
	fileStore, err := secrets.NewFileStore(filepath.Join(dir, "secrets.json"))
	require.NoError(t, err)
	store, err := secrets.NewManager(t.Context(), fileStore, bytes.Repeat([]byte{7}, secrets.KeySize))
	require.NoError(t, err)
	return store
}

func setupSecretsServer(t *testing.T) (*Server, *secrets.Manager) {
	t.Helper()
	tmpDir := t.TempDir()
	reg, err := registry.NewFileFlowRegistry(filepath.Join(tmpDir, "flows"))
	require.NoError(t, err)
	store := newSecretStore(t, tmpDir)

	flows := []auth.Role{auth.RoleFlowsread, auth.RoleFlowswrite}
	users := &testAuthenticator{users: map[string]*auth.User{
		"secrets-admin":  {Name: "secrets-admin", Roles: append(flows, auth.RoleSecretsread, auth.RoleSecretswrite)},
		"secrets-reader": {Name: "secrets-reader", Roles: []auth.Role{auth.RoleSecretsread}},
		"flow-writer":    {Name: "flow-writer", Roles: flows},
		"secrets-user":   {Name: "secrets-user", Roles: append(flows, auth.RoleSecretsuse)},
	}}
	return New(nil, reg, nil, Config{Auth: users, Secrets: store, MCP: true}, nil), store
}

func TestSecrets_Lifecycle(t *testing.T) {
	srv, store := setupSecretsServer(t)
	h := srv.httpHandler

	rec := doJSON(t, h, http.MethodPost, "/api/v1/secrets", "secrets-admin",
		`{"name":"token","value":"s3cret","flows":["deploy"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "s3cret")
	var created secrets.Secret
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Equal(t, "secrets-admin", created.CreatedBy)
	assert.Equal(t, []string{"deploy"}, created.Flows)

	assert.Equal(t, http.StatusConflict, doJSON(t, h, http.MethodPost, "/api/v1/secrets", "secrets-admin",
		`{"name":"token","value":"other"}`).Code)
	assert.Equal(t, http.StatusBadRequest, doJSON(t, h, http.MethodPost, "/api/v1/secrets", "secrets-admin",
		`{"name":"no-value"}`).Code)
	assert.Equal(t, http.StatusForbidden, doJSON(t, h, http.MethodPost, "/api/v1/secrets", "secrets-reader",
		`{"name":"other","value":"v"}`).Code)

	rec = doJSON(t, h, http.MethodGet, "/api/v1/secrets", "secrets-reader", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"name":"token"`)
	assert.NotContains(t, rec.Body.String(), "s3cret")
	assert.NotContains(t, rec.Body.String(), `"value"`)

	// Without a value, only the flows change
	rec = doJSON(t, h, http.MethodPut, "/api/v1/secrets/token", "secrets-admin", `{"flows":["build"]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	values, err := store.ForFlow(t.Context(), "build")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"token": "s3cret"}, values)

	assert.Equal(t, http.StatusNotFound, doJSON(t, h, http.MethodGet, "/api/v1/secrets/missing", "secrets-reader", "").Code)
	assert.Equal(t, http.StatusNoContent, doJSON(t, h, http.MethodDelete, "/api/v1/secrets/token", "secrets-admin", "").Code)
	assert.Equal(t, http.StatusNotFound, doJSON(t, h, http.MethodDelete, "/api/v1/secrets/token", "secrets-admin", "").Code)
}

// TestSecrets_FlowGuard also covers names which only differ by whitespace, as they must not reach the granted flow.
func TestSecrets_FlowGuard(t *testing.T) {
	srv, store := setupSecretsServer(t)
	h := srv.httpHandler
	flow := `{"content":"runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo hi\n"}`

	for _, name := range []string{"deploy", "plain"} {
		require.Equal(t, http.StatusCreated, doJSON(t, h, http.MethodPut, "/api/v1/flows/"+name, "flow-writer", flow).Code)
	}
	_, err := store.Create(t.Context(), "token", "s3cret", []string{"deploy", "future"}, "")
	require.NoError(t, err)

	// Without secrets:use, granted flows and names can't change
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/flows/deploy", flow},
		{http.MethodPut, "/api/v1/flows/future", flow},
		{http.MethodDelete, "/api/v1/flows/deploy", ""},
		{http.MethodPost, "/api/v1/flows/deploy/rename", `{"new_name":"other"}`},
		{http.MethodPost, "/api/v1/flows/plain/rename", `{"new_name":"future"}`},
	} {
		rec := doJSON(t, h, req.method, req.path, "flow-writer", req.body)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", req.method, req.path, rec.Body.String())
	}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/flows/deploy%20", flow},
		{http.MethodPut, "/api/v1/flows/deploy%09", flow},
		{http.MethodDelete, "/api/v1/flows/deploy%20", ""},
		{http.MethodPost, "/api/v1/flows/plain/rename", `{"new_name":"deploy "}`},
	} {
		rec := doJSON(t, h, req.method, req.path, "flow-writer", req.body)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "%s %s: %s", req.method, req.path, rec.Body.String())
	}
	assert.Equal(t, http.StatusCreated, doJSON(t, h, http.MethodPut, "/api/v1/flows/plain", "flow-writer", flow).Code)

	// secrets:use changes granted flows, but neither secrets nor their grants
	rec := doJSON(t, h, http.MethodPut, "/api/v1/flows/deploy", "secrets-user", flow)
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, http.StatusForbidden, doJSON(t, h, http.MethodPut, "/api/v1/secrets/token", "secrets-user",
		`{"flows":["deploy","plain"]}`).Code)

	// With secrets:write, grants follow a rename and go away with the flow
	rec = doJSON(t, h, http.MethodPost, "/api/v1/flows/deploy/rename", "secrets-admin", `{"new_name":"release"}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	secret, err := store.Get(t.Context(), "token")
	require.NoError(t, err)
	assert.Equal(t, []string{"future", "release"}, secret.Flows)

	require.Equal(t, http.StatusNoContent, doJSON(t, h, http.MethodDelete, "/api/v1/flows/release", "secrets-admin", "").Code)
	granted, err := store.Granted(t.Context(), "release")
	require.NoError(t, err)
	assert.False(t, granted)
}

func TestSecrets_NotRoutedWithoutStore(t *testing.T) {
	srv := New(nil, nil, nil, Config{}, nil)
	assert.Equal(t, http.StatusNotFound, doJSON(t, srv.socketHandler, http.MethodGet, "/api/v1/secrets", "", "").Code)
}

func TestE2E_StoredSecrets(t *testing.T) {
	tmpDir := t.TempDir()
	reg, err := registry.NewFileFlowRegistry(filepath.Join(tmpDir, "flows"))
	require.NoError(t, err)
	jobStore, err := queue.NewFileStore(filepath.Join(tmpDir, "queue"))
	require.NoError(t, err)
	q := queue.New(jobStore, reg, queue.CleanupConfig{})
	store := newSecretStore(t, tmpDir)

	w := queue.NewWorker(q, reg, engine.NewEngine(), queue.WorkerConfig{
		PollInterval:    50 * time.Millisecond,
		CleanupInterval: time.Hour,
		Secrets:         store.ForFlow,
	})
	ctx, cancel := context.WithCancel(context.Background())
	go w.Run(ctx)
	env := &testEnvironment{queue: q, registry: reg, worker: w, cancel: cancel, tmpDir: tmpDir,
		server: New(q, reg, nil, Config{Secrets: store}, nil)}
	defer env.cleanup()

	_, err = store.Create(t.Context(), "deploy-token", "s3cret-value", []string{"granted"}, "")
	require.NoError(t, err)
	example := filepath.Join(getExamplesDir(t), "16_secrets_store.yaml")
	env.addFlowFromFile(t, "granted", example)
	env.addFlowFromFile(t, "other", example)

	jobID := env.enqueueJob(t, "granted", nil)
	require.Equal(t, queue.JobStatusDone, env.waitForJob(t, jobID, 10*time.Second))
	logs := env.getJobLogs(t, jobID)
	assert.Contains(t, logs, "Using token: ***")
	assert.NotContains(t, logs, "s3cret-value")

	jobID = env.enqueueJob(t, "other", nil)
	require.Equal(t, queue.JobStatusFailed, env.waitForJob(t, jobID, 10*time.Second))
	job, _, err := q.GetJob(context.Background(), jobID)
	require.NoError(t, err)
	assert.Contains(t, job.Error, engine.ErrSecretNotGranted.Error())
}
