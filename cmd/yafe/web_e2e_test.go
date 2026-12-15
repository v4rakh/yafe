package main

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"testing"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"github.com/stretchr/testify/require"
)

const envTestWebDir = "TEST_WEB_DIR"

// TestE2E_WebInterface runs the Playwright suite of the web directory in a browser against a daemon of this binary. The
// binary only embeds the web interface when the tests are built with -tags embed, and the browsers come from the Nix
// devShell, so the test skips unless make test-web or test-coverage sets the web directory.
func TestE2E_WebInterface(t *testing.T) {
	webDir := os.Getenv(envTestWebDir)
	if webDir == "" {
		t.Skipf("'%s' environment not set", envTestWebDir)
	}

	dir := t.TempDir()
	hash := strings.TrimSpace(mustYafe(t, e2eEnv(dir), "auth", "hash", "--key", adminKey))
	secretsKey := make([]byte, 32)
	_, _ = rand.Read(secretsKey)
	d := startDaemonEnv(t, dir, []string{envSecretsKey + "=" + base64.StdEncoding.EncodeToString(secretsKey)},
		// the secret store requires credentials on every listener
		"--auth-socket", "--auth-user", "admin", "--auth-key", hash, "--auth-role", strings.Join(auth.RoleNames(), ","),
		// every test signs in from 127.0.0.1, so the failed logins of all of them would block it
		"--auth-limit-max-failures", "10000")

	cmd := exec.CommandContext(t.Context(), "pnpm", "exec", "playwright", "test")
	cmd.Dir = webDir
	cmd.Env = append(os.Environ(), "E2E_BASE_URL="+d.httpURL, "E2E_ADMIN_KEY="+adminKey)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	require.NoError(t, err, "the Playwright suite failed, see its output above")
}
