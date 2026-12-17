package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/scheduler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupScheduleServer(t *testing.T) *Server {
	t.Helper()
	tmpDir := t.TempDir()

	reg, err := registry.NewFileFlowRegistry(filepath.Join(tmpDir, "flows"))
	require.NoError(t, err)
	require.NoError(t, reg.Add(t.Context(), "myflow", []byte("runs-on: host\nsteps:\n  - cmd: echo test\n    kind: shell")))

	jobStore, err := queue.NewFileStore(filepath.Join(tmpDir, "queue"))
	require.NoError(t, err)
	q := queue.New(jobStore, reg, queue.CleanupConfig{})

	schedStore, err := scheduler.NewFileStore(filepath.Join(tmpDir, "schedules"))
	require.NoError(t, err)

	return New(q, reg, scheduler.New(schedStore, q, reg), Config{MCP: true}, nil)
}

// The happy path runs in the daemon end-to-end test, these are the answers to requests which fail.
func TestSchedules_Errors(t *testing.T) {
	const existing = `{"name": "existing", "flow": "myflow", "type": "interval", "expression": "1h"}`

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		code   int
		msg    string
	}{
		{"create without name", http.MethodPost, "/api/v1/schedules",
			`{"flow": "myflow", "type": "interval", "expression": "1h"}`, http.StatusBadRequest, "name is required"},
		{"create with invalid name", http.MethodPost, "/api/v1/schedules",
			`{"name": "bad.name", "flow": "myflow", "type": "interval", "expression": "1h"}`, http.StatusBadRequest, "invalid schedule name"},
		{"create with unknown type", http.MethodPost, "/api/v1/schedules",
			`{"name": "s", "flow": "myflow", "type": "weekly", "expression": "1h"}`, http.StatusBadRequest, "not a valid ScheduleType"},
		{"create with too short interval", http.MethodPost, "/api/v1/schedules",
			`{"name": "s", "flow": "myflow", "type": "interval", "expression": "500ms"}`, http.StatusBadRequest, "shorter than 1s"},
		{"create with invalid cron", http.MethodPost, "/api/v1/schedules",
			`{"name": "s", "flow": "myflow", "type": "cron", "expression": "not cron"}`, http.StatusBadRequest, "invalid"},
		{"create with invalid input", http.MethodPost, "/api/v1/schedules",
			`{"name": "s", "flow": "myflow", "type": "interval", "expression": "1h", "inputs": {"a-b": "1"}}`, http.StatusBadRequest, "letters, digits and underscores"},
		{"create for unknown flow", http.MethodPost, "/api/v1/schedules",
			`{"name": "s", "flow": "missing", "type": "interval", "expression": "1h"}`, http.StatusBadRequest, "not found"},
		{"create duplicate", http.MethodPost, "/api/v1/schedules", existing, http.StatusConflict, "already exists"},
		{"create with invalid body", http.MethodPost, "/api/v1/schedules", `{`, http.StatusBadRequest, "invalid request body"},
		{"get unknown", http.MethodGet, "/api/v1/schedules/missing", "", http.StatusNotFound, "schedule not found"},
		{"get invalid name", http.MethodGet, "/api/v1/schedules/bad.name", "", http.StatusBadRequest, "invalid schedule name"},
		{"update unknown", http.MethodPut, "/api/v1/schedules/missing",
			`{"flow": "myflow", "type": "interval", "expression": "1h"}`, http.StatusNotFound, "schedule not found"},
		{"update to unknown flow", http.MethodPut, "/api/v1/schedules/existing",
			`{"flow": "missing", "type": "interval", "expression": "1h"}`, http.StatusBadRequest, "not found"},
		{"update with invalid expression", http.MethodPut, "/api/v1/schedules/existing",
			`{"flow": "myflow", "type": "interval", "expression": "soon"}`, http.StatusBadRequest, "invalid interval"},
		{"update without flow", http.MethodPut, "/api/v1/schedules/existing",
			`{"type": "interval", "expression": "1h"}`, http.StatusBadRequest, "flow is required"},
		{"delete unknown", http.MethodDelete, "/api/v1/schedules/missing", "", http.StatusNotFound, "schedule not found"},
		{"enable unknown", http.MethodPost, "/api/v1/schedules/missing/enable", "", http.StatusNotFound, "schedule not found"},
		{"disable unknown", http.MethodPost, "/api/v1/schedules/missing/disable", "", http.StatusNotFound, "schedule not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := setupScheduleServer(t)
			rec := doJSON(t, srv.socketHandler, http.MethodPost, "/api/v1/schedules", "", existing)
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

			rec = doJSON(t, srv.socketHandler, tt.method, tt.path, "", tt.body)
			assert.Equal(t, tt.code, rec.Code, rec.Body.String())
			assertJSONError(t, rec, tt.msg)
		})
	}
}

func TestSchedules_WithoutScheduler(t *testing.T) {
	srv := setupTestServer(t)
	rec := doJSON(t, srv.socketHandler, http.MethodGet, "/api/v1/schedules", "", "")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assertJSONError(t, rec, "scheduler not configured")
}
