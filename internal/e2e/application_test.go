package e2e

import (
	"os"
	"testing"
	"time"
)

const (
	envTestDir    = "TEST_DIR"
	envTestBinary = "TEST_BINARY"

	// the environment yafe reads, as cmd/yafe names it
	envSocket       = "YAFE_SOCKET"
	envHTTP         = "YAFE_HTTP"
	envAPIKey       = "YAFE_API_KEY"     //nolint:gosec
	envSecretsKey   = "YAFE_SECRETS_KEY" //nolint:gosec
	envXDGRuntime   = "XDG_RUNTIME_DIR"
	envXDGStateHome = "XDG_STATE_HOME"

	daemonStopTimeout = 10 * time.Second
)

const adminKey = "admin-secret"

// TestApplication drives the binary make test-binary builds with coverage and the race detector, for the daemon and
// the client commands alike. It skips unless make test-coverage or test-web sets the binary and its coverage directory.
func TestApplication(t *testing.T) {
	if os.Getenv(envTestBinary) == "" {
		t.Skipf("'%s' environment not set", envTestBinary)
	}
	if os.Getenv(envTestDir) == "" {
		t.Skipf("'%s' environment not set", envTestDir)
	}

	t.Run("daemon", testDaemon)
	t.Run("daemon restart", testDaemonRestart)
	t.Run("daemon stop during job", testDaemonStopDuringJob)
	t.Run("step sandbox", testStepSandbox)
	t.Run("metrics", testMetrics)
	t.Run("tracing", testTracing)
	t.Run("web interface", testWebInterface)
}
