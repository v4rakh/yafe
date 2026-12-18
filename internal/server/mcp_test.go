package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bearerTransport sends the API key the way MCP clients do.
type bearerTransport struct{ key string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.key != "" {
		r.Header.Set("Authorization", "Bearer "+b.key)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// connectMCP connects to the MCP endpoint of h over HTTP.
func connectMCP(t *testing.T, h http.Handler, key string) (*mcp.ClientSession, error) {
	t.Helper()
	httpServer := httptest.NewServer(h)
	t.Cleanup(httpServer.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   httpServer.URL + "/api/v1/mcp",
		HTTPClient: &http.Client{Transport: bearerTransport{key: key}},
		MaxRetries: -1,
	}, nil)
	if err == nil {
		t.Cleanup(func() { _ = session.Close() })
	}
	return session, err
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	tools, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// callTool returns the structured result of a tool, or the text of its error.
func callTool(t *testing.T, session *mcp.ClientSession, name string, args any) (map[string]any, string) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	if result.IsError {
		require.NotEmpty(t, result.Content)
		return nil, result.Content[0].(*mcp.TextContent).Text
	}
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(data, &out))
	return out, ""
}

func TestMCP_DisabledByDefault(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	srv.socketHandler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestMCP_Auth(t *testing.T) {
	srv, _ := setupTestServerWithAuth(t)

	_, err := connectMCP(t, srv.httpHandler, "")
	require.Error(t, err)
	_, err = connectMCP(t, srv.httpHandler, "invalid")
	require.Error(t, err)

	reader, err := connectMCP(t, srv.httpHandler, "reader-key")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"list_flows", "get_flow", "list_jobs", "get_job", "get_job_logs"},
		toolNames(t, reader))
	_, err = reader.CallTool(t.Context(), &mcp.CallToolParams{Name: "run_flow", Arguments: map[string]any{"flow": "any"}})
	assert.ErrorContains(t, err, "unknown tool")

	admin, err := connectMCP(t, srv.httpHandler, "admin-key")
	require.NoError(t, err)
	assert.Contains(t, toolNames(t, admin), "put_flow")
	assert.Contains(t, toolNames(t, admin), "run_flow")
	assert.NotContains(t, toolNames(t, admin), "list_schedules", "no scheduler configured")
}

func TestMCP_RunFlow(t *testing.T) {
	env := setupE2EEnvironment(t)
	defer env.cleanup()

	session, err := connectMCP(t, env.server.httpHandler, "")
	require.NoError(t, err)

	_, msg := callTool(t, session, "put_flow", map[string]any{"name": "greet", "content": `runs-on: host
steps:
  - kind: shell
    cmd: |
      for i in 1 2 3; do echo "line $i"; done
      echo "hello $YAFE_INPUT_NAME"
`})
	require.Empty(t, msg)

	flows, _ := callTool(t, session, "list_flows", nil)
	assert.Equal(t, []any{"greet"}, flows["flows"])

	job, msg := callTool(t, session, "run_flow",
		map[string]any{"flow": "greet", "inputs": map[string]string{"name": "mcp"}, "wait_seconds": 30})
	require.Empty(t, msg)
	assert.Equal(t, "done", job["status"])
	id := job["id"].(string)

	logs, msg := callTool(t, session, "get_job_logs", map[string]any{"id": id})
	require.Empty(t, msg)
	assert.Contains(t, logs["logs"], "hello mcp")
	assert.Equal(t, false, logs["truncated"])

	logs, _ = callTool(t, session, "get_job_logs", map[string]any{"id": id, "lines": 1})
	assert.Equal(t, true, logs["truncated"])
	assert.NotContains(t, logs["logs"], "line 1")
	logs, msg = callTool(t, session, "get_job_logs", map[string]any{"id": id, "lines": -1})
	require.Empty(t, msg)
	assert.Equal(t, true, logs["truncated"])

	jobs, _ := callTool(t, session, "list_jobs", map[string]any{"flow": "greet", "status": []string{"done"}})
	require.Len(t, jobs["jobs"], 1)
	jobs, _ = callTool(t, session, "list_jobs", map[string]any{"flow": "other"})
	assert.Empty(t, jobs["jobs"])
	_, msg = callTool(t, session, "list_jobs", map[string]any{"status": []string{"lost"}})
	assert.Contains(t, msg, "not a valid JobStatus")

	_, msg = callTool(t, session, "put_flow", map[string]any{"name": "greet", "content": "steps: []"})
	assert.Contains(t, msg, "invalid flow: runs-on")
	_, msg = callTool(t, session, "run_flow", map[string]any{"flow": "missing"})
	assert.Contains(t, msg, "flow not found")
	_, msg = callTool(t, session, "get_job", map[string]any{"id": "missing"})
	assert.Contains(t, msg, "job not found")

	_, msg = callTool(t, session, "delete_job", map[string]any{"id": id})
	require.Empty(t, msg)
	_, msg = callTool(t, session, "delete_flow", map[string]any{"name": "greet"})
	require.Empty(t, msg)
}

func TestMCP_FlowGuard(t *testing.T) {
	srv, store := setupSecretsServer(t)
	_, err := store.Create(t.Context(), "token", "s3cret", []string{"deploy"}, "test")
	require.NoError(t, err)
	flow := map[string]any{"name": "deploy", "content": "runs-on: host\nsteps:\n  - kind: shell\n    cmd: env\n"}

	writer, err := connectMCP(t, srv.httpHandler, "flow-writer")
	require.NoError(t, err)
	_, msg := callTool(t, writer, "put_flow", flow)
	assert.Contains(t, msg, "requires secrets:use")

	user, err := connectMCP(t, srv.httpHandler, "secrets-user")
	require.NoError(t, err)
	_, msg = callTool(t, user, "put_flow", flow)
	assert.Empty(t, msg)
}

func TestMCP_Schedules(t *testing.T) {
	srv := setupScheduleServer(t)
	session, err := connectMCP(t, srv.httpHandler, "")
	require.NoError(t, err)

	sched, msg := callTool(t, session, "create_schedule",
		map[string]any{"name": "nightly", "flow": "myflow", "type": "cron", "expression": "0 3 * * *", "enabled": true})
	require.Empty(t, msg)
	assert.Equal(t, "nightly", sched["name"])

	sched, msg = callTool(t, session, "set_schedule_enabled", map[string]any{"name": "nightly", "enabled": false})
	require.Empty(t, msg)
	assert.Equal(t, false, sched["enabled"])

	_, msg = callTool(t, session, "update_schedule",
		map[string]any{"name": "nightly", "flow": "myflow", "type": "interval", "expression": "never", "enabled": true})
	assert.Contains(t, msg, "invalid expression")

	list, _ := callTool(t, session, "list_schedules", nil)
	require.Len(t, list["schedules"], 1)

	_, msg = callTool(t, session, "delete_schedule", map[string]any{"name": "nightly"})
	require.Empty(t, msg)
	_, msg = callTool(t, session, "delete_schedule", map[string]any{"name": "nightly"})
	assert.Contains(t, msg, "schedule not found")
}

func TestMCP_RunFlowWithoutWait(t *testing.T) {
	srv := setupScheduleServer(t) // no worker, so the job stays pending
	session, err := connectMCP(t, srv.httpHandler, "")
	require.NoError(t, err)

	start := time.Now()
	job, msg := callTool(t, session, "run_flow", map[string]any{"flow": "myflow", "wait_seconds": 1})
	require.Empty(t, msg)
	assert.Equal(t, "pending", job["status"])
	assert.GreaterOrEqual(t, time.Since(start), time.Second)

	_, msg = callTool(t, session, "get_job_logs", map[string]any{"id": job["id"]})
	assert.Equal(t, "job logs not yet available", msg)
	_, msg = callTool(t, session, "cancel_job", map[string]any{"id": job["id"]})
	assert.Empty(t, msg)
}
