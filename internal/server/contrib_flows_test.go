package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/engine"
	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeUpda stands in for upda's webhook and for the GitHub, Forgejo and registry APIs the flows query
type fakeUpda struct {
	*httptest.Server
	mu      sync.Mutex
	reports []map[string]any
}

func newFakeUpda(t *testing.T) *fakeUpda {
	t.Helper()
	f := &fakeUpda{}
	release := `{"tag_name": "v1.2.3", "html_url": "https://example.com/o/r/releases/v1.2.3"}`

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/webhooks/wh", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Webhook-Token") != "s3cret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var report map[string]any
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.reports = append(f.reports, report)
		f.mu.Unlock()
	})
	mux.HandleFunc("GET /repos/o/r/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(release))
	})
	mux.HandleFunc("GET /api/v1/repos/o/r/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(release))
	})
	// a private project, as GitLab answers without its token
	mux.HandleFunc("GET /api/v4/projects/{project}/releases", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("project") != "o/r" || r.Header.Get("PRIVATE-TOKEN") != "gl-t0ken" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name": "v2.0.0", "_links": {"self": "https://example.com/o/r/-/releases/v2.0.0"}}]`))
	})
	mux.HandleFunc("GET /token", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"token": "t0ken"}`))
	})
	mux.HandleFunc("HEAD /v2/{repo}/manifests/{tag}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t0ken" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="fake"`, f.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Docker-Content-Digest", "sha256:new")
	})

	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeUpda) received() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reports
}

// stubCommands puts shell scripts first in the PATH the steps inherit
func stubCommands(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, script := range scripts {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755))
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// runContribFlow runs a flow granted upda-webhook-token and the extra stored secrets
func runContribFlow(t *testing.T, flow string, inputs map[string]string, extra map[string]string) (queue.JobStatus, string) {
	t.Helper()
	tmpDir := t.TempDir()
	reg, err := registry.NewFileFlowRegistry(filepath.Join(tmpDir, "flows"))
	require.NoError(t, err)
	jobStore, err := queue.NewFileStore(filepath.Join(tmpDir, "queue"))
	require.NoError(t, err)
	q := queue.New(jobStore, reg, queue.CleanupConfig{})
	store := newSecretStore(t, tmpDir)
	_, err = store.Create(t.Context(), "upda-webhook-token", "s3cret", []string{flow}, "")
	require.NoError(t, err)
	for name, value := range extra {
		_, err = store.Create(t.Context(), name, value, []string{flow}, "")
		require.NoError(t, err)
	}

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

	env.addFlowFromFile(t, flow, filepath.Join(getExamplesDir(t), "..", "contrib", "flows", flow, "flow.yaml"))
	jobID := env.enqueueJob(t, flow, inputs)
	status := env.waitForJob(t, jobID, 30*time.Second)
	return status, env.getJobLogs(t, jobID)
}

func TestE2E_ContribFlows(t *testing.T) {
	for _, tool := range []string{"curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("the flows need %s", tool)
		}
	}

	t.Run("github-releases", func(t *testing.T) {
		upda := newFakeUpda(t)
		status, logs := runContribFlow(t, "github-releases", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "repos": "o/r", "host": "node", "github_api": upda.URL,
		}, nil)

		require.Equal(t, queue.JobStatusDone, status, logs)
		assert.NotContains(t, logs, "s3cret")
		assert.Equal(t, []map[string]any{{
			"application": "o/r", "version": "v1.2.3", "host": "node",
			"metadata": map[string]any{"link": "https://example.com/o/r/releases/v1.2.3"},
		}}, upda.received())
	})

	t.Run("forgejo-releases", func(t *testing.T) {
		upda := newFakeUpda(t)
		status, logs := runContribFlow(t, "forgejo-releases", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "repos": "o/r", "host": "node", "forgejo_url": upda.URL,
		}, nil)

		require.Equal(t, queue.JobStatusDone, status, logs)
		require.Len(t, upda.received(), 1)
		assert.Equal(t, "v1.2.3", upda.received()[0]["version"])
	})

	t.Run("gitlab-releases of a private project with the optional token", func(t *testing.T) {
		upda := newFakeUpda(t)
		status, logs := runContribFlow(t, "gitlab-releases", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "repos": "o/r", "host": "node", "gitlab_url": upda.URL,
		}, map[string]string{"gitlab-token": "gl-t0ken"})

		require.Equal(t, queue.JobStatusDone, status, logs)
		assert.NotContains(t, logs, "gl-t0ken")
		assert.Equal(t, []map[string]any{{
			"application": "o/r", "version": "v2.0.0", "host": "node",
			"metadata": map[string]any{"link": "https://example.com/o/r/-/releases/v2.0.0"},
		}}, upda.received())
	})

	t.Run("gitlab-releases of a private project fail without the token", func(t *testing.T) {
		upda := newFakeUpda(t)
		status, logs := runContribFlow(t, "gitlab-releases", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "repos": "o/r", "gitlab_url": upda.URL,
		}, nil)

		assert.Equal(t, queue.JobStatusFailed, status)
		assert.Contains(t, logs, "[o/r] failed to fetch the latest release")
		assert.Empty(t, upda.received())
	})

	t.Run("releases fail on an unknown repository after reporting the others", func(t *testing.T) {
		upda := newFakeUpda(t)
		status, logs := runContribFlow(t, "github-releases", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "repos": "x/missing o/r", "github_api": upda.URL,
		}, nil)

		assert.Equal(t, queue.JobStatusFailed, status)
		assert.Contains(t, logs, "[x/missing] failed to fetch the latest release")
		assert.Len(t, upda.received(), 1)
	})

	t.Run("os-packages with apt", func(t *testing.T) {
		upda := newFakeUpda(t)
		stubCommands(t, map[string]string{"apt": `cat <<'EOF'
Listing...
bash/stable 5.2.15-2+b8 amd64 [upgradable from: 5.2.15-2+b7]
libc6/stable-security 2.36-9+deb12u9 amd64 [upgradable from: 2.36-9+deb12u8]
EOF
`})
		status, logs := runContribFlow(t, "os-packages", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "host": "node",
		}, nil)

		require.Equal(t, queue.JobStatusDone, status, logs)
		assert.Contains(t, logs, "apt: reported 2 pending updates")
		assert.Equal(t, []map[string]any{
			{"application": "bash", "version": "5.2.15-2+b8", "host": "node",
				"metadata": map[string]any{"manager": "apt", "installed": "5.2.15-2+b7"}},
			{"application": "libc6", "version": "2.36-9+deb12u9", "host": "node",
				"metadata": map[string]any{"manager": "apt", "installed": "2.36-9+deb12u8"}},
		}, upda.received())
	})

	t.Run("container-images", func(t *testing.T) {
		upda := newFakeUpda(t)
		reg := strings.TrimPrefix(upda.URL, "http://")
		stubCommands(t, map[string]string{"docker": fmt.Sprintf(`case "$1" in
ps) printf 'c1 web %[1]s/app:1.0\nc2 db %[1]s/db:2\nc3 pinned %[1]s/app@sha256:abc\n' ;;
inspect) echo "image-$4" ;;
image) case "$5" in
  image-c1) echo "%[1]s/app@sha256:old" ;;
  image-c2) echo "%[1]s/db@sha256:new" ;;
  esac ;;
esac
`, reg)})
		status, logs := runContribFlow(t, "container-images", map[string]string{
			"upda_url": upda.URL, "webhook_id": "wh", "host": "node", "runtime": "docker",
		}, nil)

		require.Equal(t, queue.JobStatusDone, status, logs)
		assert.Contains(t, logs, "[db] "+reg+"/db:2 is up to date")
		assert.Contains(t, logs, "[pinned] skipped")
		assert.Equal(t, []map[string]any{{
			"application": reg + "/app", "version": "1.0", "host": "node",
			"metadata": map[string]any{"digest": "sha256:new"},
		}}, upda.received())
	})

	// diun itself reports to upda, so the stub only shows what the flow hands it
	t.Run("diun", func(t *testing.T) {
		stubCommands(t, map[string]string{"diun": `env | grep '^DIUN_' | sort
echo "args: $*"
`})
		db := filepath.Join(t.TempDir(), "state", "diun.db")
		status, logs := runContribFlow(t, "diun", map[string]string{
			"upda_url": "https://upda.example.com", "webhook_id": "wh", "db_path": db,
		}, nil)

		require.Equal(t, queue.JobStatusDone, status, logs)
		assert.DirExists(t, filepath.Dir(db))
		assert.Contains(t, logs, "DIUN_DB_PATH="+db)
		assert.Contains(t, logs, "DIUN_NOTIF_WEBHOOK_ENDPOINT=https://upda.example.com/api/v1/webhooks/wh")
		assert.Contains(t, logs, "DIUN_NOTIF_WEBHOOK_HEADERS_X-WEBHOOK-TOKEN=***")
		assert.Contains(t, logs, "DIUN_PROVIDERS_DOCKER_WATCHBYDEFAULT=true")
		assert.Contains(t, logs, "args: serve --grpc-authority 127.0.0.1:42286 --log-nocolor")
		assert.NotContains(t, logs, "s3cret")
	})
}
