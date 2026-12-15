package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/client"
	"git.myservermanager.com/varakh/yafe/internal/auth"
	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain lets the end-to-end tests run the test binary as yafe itself, for the daemon and the client commands.
func TestMain(m *testing.M) {
	// go test passes -test. flags first, anything else is a yafe command, also the daemon's __sandbox
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

const adminKey = "admin-secret"

// e2eEnv is the environment of yafe processes started by a test: their own state and runtime directories, and no
// YAFE_ variables of the developer's shell.
func e2eEnv(dir string, extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra)+3)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "YAFE_") {
			env = append(env, kv)
		}
	}
	env = append(env, envXDGStateHome+"="+filepath.Join(dir, "state"), envXDGRuntime+"="+filepath.Join(dir, "run"),
		// With -race, every process would otherwise wait a second before it exits, and a race in the daemon would only
		// be reported when it exits, which a killed daemon doesn't
		"GORACE=atexit_sleep_ms=0 halt_on_error=1")
	return append(env, extra...)
}

// yafe runs a yafe command and returns its output, combined with stderr only when it fails.
func yafe(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(executable, args...) //nolint:gosec
	cmd.Env = env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out) + stderr.String(), err
	}
	return string(out), nil
}

func mustYafe(t *testing.T, env []string, args ...string) string {
	t.Helper()
	out, err := yafe(t, env, args...)
	require.NoError(t, err, "yafe %s: %s", strings.Join(args, " "), out)
	return out
}

type daemon struct {
	cmd     *exec.Cmd
	dir     string
	socket  string
	httpURL string
	logPath string
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	require.NoError(t, l.Close())
	return port
}

// startDaemon starts yafe serve on a socket and a free HTTP port, with its state in dir, and waits until it answers.
func startDaemon(t *testing.T, dir string, args ...string) *daemon {
	t.Helper()
	return startDaemonEnv(t, dir, nil, args...)
}

// startDaemonEnv is startDaemon with extra environment variables for the daemon, such as the secret store's key.
func startDaemonEnv(t *testing.T, dir string, env []string, args ...string) *daemon {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)

	// A socket path has at most 107 bytes, which dir exceeds under a long TMPDIR, as in CI, so the socket is in /tmp. Its
	// own directory, because the step sandbox hides the socket's directory. Derived from dir, a restarted daemon still
	// finds the socket file of the one before.
	sum := sha256.Sum256([]byte(dir))
	socketDir := fmt.Sprintf("/tmp/yafe-%x", sum[:6])
	require.NoError(t, os.MkdirAll(socketDir, 0700))
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	d := &daemon{
		dir:     dir,
		socket:  filepath.Join(socketDir, "yafe.sock"),
		logPath: filepath.Join(dir, fmt.Sprintf("daemon-%d.log", time.Now().UnixNano())),
	}
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	d.httpURL = "http://" + addr

	logFile, err := os.Create(d.logPath)
	require.NoError(t, err)
	defer logFile.Close() //nolint:errcheck

	serveArgs := append([]string{"serve", "--socket", "--socket-file", d.socket, "--http-listen", addr,
		// two workers, so a job which hangs doesn't hold up the jobs of the next tests
		"--poll-interval", "50ms", "--workers", "2"}, args...)
	d.cmd = exec.Command(executable, serveArgs...) //nolint:gosec
	d.cmd.Env = e2eEnv(dir, env...)
	d.cmd.Dir = dir
	d.cmd.Stdout = logFile
	d.cmd.Stderr = logFile
	require.NoError(t, d.cmd.Start())

	t.Cleanup(func() {
		d.kill()
		if t.Failed() {
			if out, err := os.ReadFile(d.logPath); err == nil {
				t.Logf("daemon log:\n%s", out)
			}
		}
	})

	httpEnabled := !slices.Contains(args, "--http=false")
	require.Eventually(t, func() bool {
		if !socketListens(t.Context(), d.socket) {
			return false
		}
		if !httpEnabled {
			return true
		}
		resp, err := http.Get(d.httpURL + "/api/v1/auth/config") //nolint:noctx
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 15*time.Second, 50*time.Millisecond, "daemon did not start")
	return d
}

func (d *daemon) kill() {
	if d.cmd.ProcessState == nil {
		_ = d.cmd.Process.Kill()
		_ = d.cmd.Wait()
	}
}

// stop shuts the daemon down like a service manager does.
func (d *daemon) stop(t *testing.T) {
	t.Helper()
	require.NoError(t, d.cmd.Process.Signal(syscall.SIGTERM))
	require.NoError(t, d.cmd.Wait())
}

// env is the environment of a client command that connects through the daemon's socket.
func (d *daemon) env() []string {
	return e2eEnv(d.dir, envSocket+"="+d.socket)
}

func writeFlow(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name+".yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	return path
}

func enqueue(t *testing.T, env []string, args ...string) string {
	t.Helper()
	out := mustYafe(t, env, append([]string{"jobs", "enqueue"}, args...)...)
	id, ok := strings.CutPrefix(strings.TrimSpace(out), "Job enqueued: ")
	require.True(t, ok, "unexpected output: %s", out)
	return id
}

func getJob(t *testing.T, env []string, id string) client.JobWithStatus {
	t.Helper()
	var job client.JobWithStatus
	require.NoError(t, json.Unmarshal([]byte(mustYafe(t, env, "jobs", "get", "--raw", id)), &job))
	return job
}

func waitForStatus(t *testing.T, env []string, id string, statuses ...string) client.JobWithStatus {
	t.Helper()
	var job client.JobWithStatus
	require.Eventually(t, func() bool {
		job = getJob(t, env, id)
		return slices.Contains(statuses, job.Status)
	}, 20*time.Second, 100*time.Millisecond, "job %s did not reach %v", id, statuses)
	return job
}

func listJobs(t *testing.T, env []string) []client.JobWithStatus {
	t.Helper()
	var jobs []client.JobWithStatus
	require.NoError(t, json.Unmarshal([]byte(mustYafe(t, env, "jobs", "list", "--raw")), &jobs))
	return jobs
}

// waitForFlowJob waits until a job of flow is done and returns it.
func waitForFlowJob(t *testing.T, env []string, flow string) client.JobWithStatus {
	t.Helper()
	var found client.JobWithStatus
	require.Eventually(t, func() bool {
		for _, job := range listJobs(t, env) {
			if job.Flow == flow && job.Status == "done" {
				found = job
				return true
			}
		}
		return false
	}, 20*time.Second, 200*time.Millisecond, "no done job of flow %s", flow)
	return found
}

func getSchedule(t *testing.T, env []string, name string) client.Schedule {
	t.Helper()
	var sched client.Schedule
	require.NoError(t, json.Unmarshal([]byte(mustYafe(t, env, "schedules", "get", "--raw", name)), &sched))
	return sched
}

const greetFlow = `runs-on: host
steps:
  - kind: shell
    cmd: echo "hello $YAFE_INPUT_NAME"
`

// TestE2E_Daemon drives a real daemon through the client commands, as a user would.
func TestE2E_Daemon(t *testing.T) {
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

// TestE2E_DaemonRestart checks what survives a daemon which was killed: schedules stay, the job it was running is
// failed instead of staying running forever, and old jobs are cleaned up at the start.
func TestE2E_DaemonRestart(t *testing.T) {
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

// TestE2E_DaemonStopDuringJob checks a stop as on every deploy: the daemon ends the running step and stores the
// job as failed itself, instead of leaving it running for the next start to find interrupted.
func TestE2E_DaemonStopDuringJob(t *testing.T) {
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

// TestE2E_StepSandbox checks that serve hands the sandbox to its steps, which then can't read yafe's own data.
func TestE2E_StepSandbox(t *testing.T) {
	if version, err := llsys.LandlockGetABIVersion(); err != nil || version < 1 {
		t.Skip("Landlock not available")
	}
	dir := t.TempDir()
	d := startDaemon(t, dir, "--http=false", "--step-sandbox")
	env := d.env()

	// The first step shows that steps still run, the second that the daemon's data is out of their reach
	flowsDir := filepath.Join(dir, "state", "yafe", "flows")
	mustYafe(t, env, "flows", "add", "snoop", writeFlow(t, dir, "snoop",
		"runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo step runs\n  - kind: shell\n    cmd: ls "+flowsDir+"\n"))
	id := enqueue(t, env, "snoop")
	job := waitForStatus(t, env, id, "done", "failed")
	assert.Equal(t, "failed", job.Status)
	logs := mustYafe(t, env, "jobs", "logs", id)
	assert.Contains(t, logs, "step runs")
	assert.Contains(t, logs, "Permission denied")
}
