package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.myservermanager.com/varakh/yafe/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// e2eEnv is the environment of yafe processes started by a test: their own state and runtime directories, and no
// YAFE_ variables of the developer's shell.
func e2eEnv(dir string, extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra)+4)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "YAFE_") {
			env = append(env, kv)
		}
	}
	env = append(env, envXDGStateHome+"="+filepath.Join(dir, "state"), envXDGRuntime+"="+filepath.Join(dir, "run"),
		// With -race, every process would otherwise wait a second before it exits, and a race in the daemon would only
		// be reported when it exits, which a killed daemon doesn't
		"GORACE=atexit_sleep_ms=0 halt_on_error=1",
		// every process writes its coverage there when it exits
		"GOCOVERDIR="+os.Getenv(envTestDir))
	return append(env, extra...)
}

// yafe runs a yafe command and returns its output, combined with stderr only when it fails.
func yafe(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Getenv(envTestBinary), args...) //nolint:gosec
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
	d.cmd = exec.Command(os.Getenv(envTestBinary), serveArgs...) //nolint:gosec
	d.cmd.Env = e2eEnv(dir, env...)
	d.cmd.Dir = dir
	d.cmd.Stdout = logFile
	d.cmd.Stderr = logFile
	require.NoError(t, d.cmd.Start())

	t.Cleanup(func() {
		// stopped rather than killed, the daemon writes its coverage, and a race it found fails the test
		if d.cmd.ProcessState == nil {
			assert.NoError(t, d.terminate(), "daemon did not stop cleanly")
		}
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

// terminate shuts the daemon down like a service manager does, and kills it when it does not stop in time.
func (d *daemon) terminate() error {
	if err := d.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- d.cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(daemonStopTimeout):
		_ = d.cmd.Process.Kill()
		<-done
		return errors.New("daemon did not stop in time")
	}
}

// stop shuts the daemon down and requires that it exits cleanly.
func (d *daemon) stop(t *testing.T) {
	t.Helper()
	require.NoError(t, d.terminate())
}

// socketListens reports whether a daemon accepts connections on the Unix socket at path.
func socketListens(ctx context.Context, path string) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", path)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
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
