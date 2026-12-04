package engine

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runJob runs the flow like the daemon does and returns its log.
func runJob(t *testing.T, ctx context.Context, content string) (string, error) {
	t.Helper()
	e := NewEngine()
	flow, err := e.LoadBytes([]byte(content))
	require.NoError(t, err)

	var out bytes.Buffer
	err = e.Run(ctx, flow, WithLogWriter(&out))
	return out.String(), err
}

func loggedPid(t *testing.T, logs string) int {
	t.Helper()
	match := regexp.MustCompile(`pid=(\d+)`).FindStringSubmatch(logs)
	require.NotNil(t, match, logs)
	pid, err := strconv.Atoi(match[1])
	require.NoError(t, err)
	return pid
}

func assertStopped(t *testing.T, pid int) {
	t.Helper()
	assert.Eventually(t, func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH }, 2*time.Second, 10*time.Millisecond)
}

func TestEngine_Run_LeftoverProcesses(t *testing.T) {
	t.Run("usable by later steps and stopped when the job ends", func(t *testing.T) {
		start := time.Now()
		logs, err := runJob(t, t.Context(), `
runs-on: host
steps:
  - kind: shell
    cmd: |
      sleep 60 &
      echo $! > pid
  - kind: shell
    cmd: |
      kill -0 "$(cat pid)"
      echo "pid=$(cat pid)"
`)
		require.NoError(t, err)
		assertStopped(t, loggedPid(t, logs))
		assert.Less(t, time.Since(start), leftoverWaitTime)
	})

	t.Run("stopped when the job fails", func(t *testing.T) {
		logs, err := runJob(t, t.Context(), `
runs-on: host
steps:
  - kind: shell
    cmd: |
      sleep 60 &
      echo "pid=$!"
      exit 1
`)
		require.Error(t, err)
		assertStopped(t, loggedPid(t, logs))
	})

	t.Run("foreground process stopped when the job is cancelled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		logs, err := runJob(t, ctx, `
runs-on: host
steps:
  - kind: shell
    cmd: |
      bash -c 'echo "pid=$$"; sleep 60; true'
      true
`)
		require.Error(t, err)
		assertStopped(t, loggedPid(t, logs))
	})

	t.Run("killed when ignoring the stop signal", func(t *testing.T) {
		logs, err := runJob(t, t.Context(), `
runs-on: host
steps:
  - kind: shell
    cmd: |
      (trap '' TERM; sleep 60) &
      echo "pid=$!"
      sleep 0.2
`)
		require.NoError(t, err)
		assertStopped(t, loggedPid(t, logs))
	})

	t.Run("detached process keeps running", func(t *testing.T) {
		// set -m gives the process its own group, like setsid but without an extra program
		logs, err := runJob(t, t.Context(), `
runs-on: host
steps:
  - kind: shell
    cmd: |
      set -m
      sleep 60 > /dev/null 2>&1 &
      echo "pid=$!"
`)
		require.NoError(t, err)
		pid := loggedPid(t, logs)
		require.NoError(t, syscall.Kill(pid, 0))
		require.NoError(t, syscall.Kill(pid, syscall.SIGKILL))
	})
}

func TestEngine_Run_JobLog(t *testing.T) {
	t.Run("masks output of background processes during later steps", func(t *testing.T) {
		t.Setenv("API_TOKEN", "secret-token-789")
		logs, err := runJob(t, t.Context(), `
runs-on: host
secrets:
  - name: token
    from: {env: API_TOKEN}
steps:
  - kind: shell
    cmd: (sleep 0.3; echo "late ${{ secrets.token }}") &
  - kind: shell
    cmd: sleep 1; echo done
`)
		require.NoError(t, err)
		assert.Equal(t, "late ***\ndone\n", logs)
	})

	t.Run("keeps large output", func(t *testing.T) {
		logs, err := runJob(t, t.Context(), `
runs-on: host
steps:
  - kind: shell
    cmd: printf '%01000000d' 0
`)
		require.NoError(t, err)
		assert.Len(t, logs, 1_000_000)
	})

	t.Run("does not wait forever for detached processes", func(t *testing.T) {
		start := time.Now()
		logs, err := runJob(t, t.Context(), `
runs-on: host
steps:
  - kind: shell
    cmd: |
      set -m
      sleep 20 &
      echo started
`)
		require.NoError(t, err)
		assert.Equal(t, "started\n", logs)
		assert.Less(t, time.Since(start), 15*time.Second)
	})
}
