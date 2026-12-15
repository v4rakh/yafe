package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testDaemon drives a real daemon through the client commands, as a user would.
func testDaemon(t *testing.T) {
	dir := t.TempDir()
	hash := strings.TrimSpace(mustYafe(t, e2eEnv(dir), "auth", "hash", "--key", adminKey))
	d := startDaemon(t, dir, "--auth-user", "admin", "--auth-key", hash,
		"--auth-role", strings.Join(auth.RoleNames(), ","))
	env := d.env()

	t.Run("flow runs with inputs", func(t *testing.T) {
		mustYafe(t, env, "flows", "add", "greet", writeFlow(t, dir, "greet", greetFlow))
		assert.Equal(t, greetFlow, mustYafe(t, env, "flows", "get", "greet"))
		assert.Contains(t, mustYafe(t, env, "flows", "list", "--raw"), `"greet"`)

		id := enqueue(t, env, "greet", "-i", "name=world")
		job := waitForStatus(t, env, id, "done", "failed")
		require.Equal(t, "done", job.Status, job.Error)
		assert.Equal(t, map[string]string{"name": "world"}, job.Inputs)
		assert.Contains(t, mustYafe(t, env, "jobs", "logs", id), "hello world")
	})

	t.Run("failing flow fails its job", func(t *testing.T) {
		mustYafe(t, env, "flows", "add", "broken", writeFlow(t, dir, "broken", "runs-on: host\nsteps:\n  - kind: shell\n    cmd: exit 3\n"))
		job := waitForStatus(t, env, enqueue(t, env, "broken"), "done", "failed")
		assert.Equal(t, "failed", job.Status)
		assert.NotEmpty(t, job.Error)
	})

	t.Run("running job can be canceled and deleted", func(t *testing.T) {
		mustYafe(t, env, "flows", "add", "slow", writeFlow(t, dir, "slow", "runs-on: host\nsteps:\n  - kind: shell\n    cmd: sleep 60\n"))
		id := enqueue(t, env, "slow")
		waitForStatus(t, env, id, "running")

		mustYafe(t, env, "jobs", "cancel", id)
		job := waitForStatus(t, env, id, "failed", "done")
		assert.Equal(t, "failed", job.Status)
		assert.Contains(t, job.Error, "cancel")

		mustYafe(t, env, "jobs", "dequeue", id)
		out, err := yafe(t, env, "jobs", "get", id)
		require.Error(t, err)
		assert.Contains(t, out, "not found")
	})

	t.Run("unknown flow is rejected", func(t *testing.T) {
		out, err := yafe(t, env, "jobs", "enqueue", "missing")
		require.Error(t, err)
		assert.Contains(t, out, "not found")
	})

	t.Run("schedule runs its flow and follows a rename", func(t *testing.T) {
		mustYafe(t, env, "flows", "add", "ticker", writeFlow(t, dir, "ticker", greetFlow))
		mustYafe(t, env, "schedules", "add", "tick", "-f", "ticker", "--interval", "1s", "-i", "name=schedule")

		job := waitForFlowJob(t, env, "ticker")
		assert.Equal(t, map[string]string{"name": "schedule"}, job.Inputs)
		assert.Contains(t, mustYafe(t, env, "jobs", "logs", job.ID), "hello schedule")

		mustYafe(t, env, "flows", "rename", "ticker", "tocker")
		assert.Equal(t, "tocker", getSchedule(t, env, "tick").Flow)
		waitForFlowJob(t, env, "tocker")

		mustYafe(t, env, "schedules", "update", "tick", "--interval", "1h")
		mustYafe(t, env, "schedules", "disable", "tick")
		sched := getSchedule(t, env, "tick")
		assert.False(t, sched.Enabled)
		assert.Equal(t, "1h", sched.Expression)
		assert.Equal(t, map[string]string{"name": "schedule"}, sched.Inputs, "update without inputs keeps them")

		mustYafe(t, env, "schedules", "enable", "tick")
		assert.True(t, getSchedule(t, env, "tick").Enabled)

		mustYafe(t, env, "schedules", "rm", "tick")
		assert.Equal(t, "[]\n", mustYafe(t, env, "schedules", "list", "--raw"))
	})

	t.Run("deleted flow is gone", func(t *testing.T) {
		mustYafe(t, env, "flows", "add", "doomed", writeFlow(t, dir, "doomed", greetFlow))
		mustYafe(t, env, "flows", "rm", "doomed")
		out, err := yafe(t, env, "flows", "get", "doomed")
		require.Error(t, err)
		assert.Contains(t, out, "not found")
	})

	t.Run("HTTP requires credentials and enforces roles", func(t *testing.T) {
		mustYafe(t, env, "flows", "add", "visible", writeFlow(t, dir, "visible", greetFlow))
		httpEnv := e2eEnv(dir, envHTTP+"="+d.httpURL)

		out, err := yafe(t, httpEnv, "flows", "list")
		require.Error(t, err)
		assert.Contains(t, out, "authentication required")

		adminEnv := append(slices.Clone(httpEnv), envAPIKey+"="+adminKey)
		assert.Contains(t, mustYafe(t, adminEnv, "flows", "list", "--raw"), `"visible"`)

		// A key created through the API only gets the roles it is created with
		body := `{"name": "reader", "roles": ["flows:read", "jobs:read"]}`
		req, err := http.NewRequest(http.MethodPost, d.httpURL+"/api/v1/keys", strings.NewReader(body)) //nolint:noctx
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", adminKey)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close() //nolint:errcheck
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		var created struct {
			Key string `json:"key"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&created))

		readerEnv := append(slices.Clone(httpEnv), envAPIKey+"="+created.Key)
		assert.Contains(t, mustYafe(t, readerEnv, "flows", "list", "--raw"), `"visible"`)
		out, err = yafe(t, readerEnv, "jobs", "enqueue", "visible")
		require.Error(t, err)
		assert.Contains(t, out, "insufficient permissions")
	})
}

// testDaemonRestart checks what survives a daemon which was killed: schedules stay, the job it was running is
// failed instead of staying running forever, and old jobs are cleaned up at the start.
func testDaemonRestart(t *testing.T) {
	dir := t.TempDir()
	d := startDaemon(t, dir, "--http=false")
	env := d.env()

	mustYafe(t, env, "flows", "add", "quick", writeFlow(t, dir, "quick", greetFlow))
	doneID := enqueue(t, env, "quick", "-i", "name=quick")
	waitForStatus(t, env, doneID, "done")

	// The killed daemon can't stop the step, so it must not outlast the test by much
	mustYafe(t, env, "flows", "add", "slow", writeFlow(t, dir, "slow", "runs-on: host\nsteps:\n  - kind: shell\n    cmd: sleep 10\n"))
	mustYafe(t, env, "schedules", "add", "nightly", "-f", "slow", "--cron", "0 2 * * *", "--disabled")
	id := enqueue(t, env, "slow")
	waitForStatus(t, env, id, "running")

	require.NoError(t, d.cmd.Process.Kill())
	_ = d.cmd.Wait()

	// The killed daemon left its socket file behind
	d = startDaemon(t, dir, "--http=false", "--cleanup-done", "1ms")
	env = d.env()

	job := waitForStatus(t, env, id, "failed", "done")
	assert.Equal(t, "failed", job.Status)
	assert.Contains(t, job.Error, "interrupted")

	assert.Eventually(t, func() bool {
		_, err := yafe(t, env, "jobs", "get", doneID)
		return err != nil
	}, 10*time.Second, 100*time.Millisecond, "done job was not cleaned up")
	assert.Len(t, listJobs(t, env), 1, "only the failed job is kept")

	sched := getSchedule(t, env, "nightly")
	assert.Equal(t, "slow", sched.Flow)
	assert.False(t, sched.Enabled)

	d.stop(t)
	_, err := os.Stat(d.socket)
	assert.ErrorIs(t, err, os.ErrNotExist, "a stopped daemon removes its socket")
}

// testDaemonStopDuringJob checks a stop as on every deploy: the daemon ends the running step and stores the
// job as failed itself, instead of leaving it running for the next start to find interrupted.
func testDaemonStopDuringJob(t *testing.T) {
	dir := t.TempDir()
	d := startDaemon(t, dir, "--http=false")
	env := d.env()

	pidFile := filepath.Join(dir, "step.pid")
	mustYafe(t, env, "flows", "add", "slow", writeFlow(t, dir, "slow",
		"runs-on: host\nsteps:\n  - kind: shell\n    cmd: sleep 60 & echo $! > "+pidFile+"; wait\n"))
	id := enqueue(t, env, "slow")
	waitForStatus(t, env, id, "running")
	var pid int
	require.Eventually(t, func() bool {
		content, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(content)))
		return err == nil
	}, 10*time.Second, 50*time.Millisecond, "step did not start")

	d.stop(t)
	assert.Eventually(t, func() bool {
		return syscall.Kill(pid, 0) != nil
	}, 10*time.Second, 50*time.Millisecond, "step outlived the daemon")

	d = startDaemon(t, dir, "--http=false")
	job := getJob(t, d.env(), id)
	assert.Equal(t, "failed", job.Status)
	assert.NotContains(t, job.Error, "interrupted", "the stopped daemon did not store the job's result")
}
