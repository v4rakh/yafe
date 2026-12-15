package e2e

import (
	"path/filepath"
	"testing"

	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"github.com/stretchr/testify/assert"
)

// testStepSandbox checks that serve hands the sandbox to its steps, which then can't read yafe's own data.
func testStepSandbox(t *testing.T) {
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
