package engine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain lets the test binary act as yafe's sandbox command, as the sandbox runs steps through it.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == SandboxCommand {
		_, _ = fmt.Fprintln(os.Stderr, RunSandbox(os.Args[2:]))
		os.Exit(126)
	}
	os.Exit(m.Run())
}

func requireLandlock(t *testing.T) {
	t.Helper()
	if version, err := llsys.LandlockGetABIVersion(); err != nil || version < 1 {
		t.Skip("Landlock not available")
	}
}

func TestSandbox_RestrictsSteps(t *testing.T) {
	requireLandlock(t)
	executable, err := os.Executable()
	require.NoError(t, err)

	dataDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "secret"), []byte("s3cret"), 0600))
	stateDir := filepath.Join(t.TempDir(), "state")
	rwDir := t.TempDir()

	flow, err := NewEngine().LoadBytes(fmt.Appendf(nil, `
runs-on: host
state-dir: %s
steps:
  - name: probe
    kind: shell
    cmd: |
      echo written > own && cat own
      echo x > /dev/null && echo devnull
      cat %s/secret || echo data-blocked
      touch %s/new || echo write-blocked
      touch "$TMPDIR/tmp" && echo tmp-ok
      touch %s/rw && echo rw-ok
`, stateDir, dataDir, filepath.Dir(stateDir), rwDir))
	require.NoError(t, err)

	e := NewEngine()
	e.Sandbox = &Sandbox{Executable: executable, Paths: DefaultSandboxPaths, RWPaths: []string{rwDir}, Forbidden: []string{dataDir}}
	require.NoError(t, e.Sandbox.Check())

	var out bytes.Buffer
	require.NoError(t, e.Run(t.Context(), flow, WithLogWriter(&out)))
	log := out.String()
	for _, want := range []string{"written", "devnull", "data-blocked", "write-blocked", "tmp-ok", "rw-ok"} {
		assert.Contains(t, log, want)
	}
	assert.NotContains(t, log, "s3cret")
}

func TestSandbox_RejectsStateDirInData(t *testing.T) {
	requireLandlock(t)
	dataDir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	require.NoError(t, os.Symlink(dataDir, link))

	e := NewEngine()
	e.Sandbox = &Sandbox{Executable: "/nonexistent", Forbidden: []string{dataDir}}
	for _, stateDir := range []string{filepath.Join(dataDir, "state"), filepath.Dir(dataDir), link} {
		flow, err := e.LoadBytes(fmt.Appendf(nil, "runs-on: host\nstate-dir: %s\nsteps:\n  - kind: shell\n    cmd: echo hi\n", stateDir))
		require.NoError(t, err)
		err = e.Run(t.Context(), flow, WithLogWriter(&bytes.Buffer{}))
		require.ErrorIs(t, err, ErrSandbox, stateDir)
	}
}

func TestSandbox_CheckRejectsOverlappingPaths(t *testing.T) {
	requireLandlock(t)
	dataDir := t.TempDir()
	for _, paths := range [][]string{{filepath.Dir(dataDir)}, {dataDir + "/sub"}, {"relative"}} {
		s := &Sandbox{Paths: paths, Forbidden: []string{dataDir}}
		assert.ErrorIs(t, s.Check(), ErrSandbox, paths)
	}
}

func TestSandbox_LimitsSecretSources(t *testing.T) {
	dataDir := t.TempDir()
	rwDir := t.TempDir()
	otherDir := t.TempDir()
	for dir, value := range map[string]string{dataDir: "data", rwDir: "allowed", otherDir: "other"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "secret"), []byte(value), 0600))
	}
	require.NoError(t, os.Symlink(filepath.Join(dataDir, "secret"), filepath.Join(rwDir, "link")))
	t.Setenv("YAFE_TEST_HIDDEN", "hidden")

	m := NewSecretManager()
	m.sandbox = &Sandbox{RWPaths: []string{rwDir}, Forbidden: []string{dataDir}}
	m.env = []string{"VISIBLE=shown"}

	for _, from := range []SecretSource{
		{File: filepath.Join(dataDir, "secret")},
		{File: filepath.Join(otherDir, "secret")},
		{File: filepath.Join(rwDir, "link")},
		{Env: "YAFE_TEST_HIDDEN"},
	} {
		assert.Error(t, m.Load([]SecretDeclaration{{Name: "s", From: from}}), "%+v", from)
	}

	require.NoError(t, m.Load([]SecretDeclaration{
		{Name: "file", From: SecretSource{File: filepath.Join(rwDir, "secret")}},
		{Name: "env", From: SecretSource{Env: "VISIBLE"}},
	}))
	assert.Equal(t, map[string]string{"file": "allowed", "env": "shown"}, m.secrets)
}

func TestSandbox_IgnoresSymlinksOfSteps(t *testing.T) {
	requireLandlock(t)
	executable, err := os.Executable()
	require.NoError(t, err)

	dataDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "secret"), []byte("key=s3cret"), 0600))
	e := NewEngine()
	e.Sandbox = &Sandbox{Executable: executable, Paths: DefaultSandboxPaths, Forbidden: []string{dataDir}}

	for name, steps := range map[string]string{
		"output file of a later step in the data directory": `
  - name: plant
    kind: shell
    cmd: rm -rf "$YAFE_STATE/_outputs" && ln -s %[1]s "$YAFE_STATE/_outputs"
  - name: secret
    kind: shell
    cmd: echo hi`,
		"data file as outputs of the step": `
  - name: plant
    kind: shell
    outputs:
      - name: key
        type: variable
    cmd: rm "$YAFE_OUTPUT" && ln -s %[1]s/secret "$YAFE_OUTPUT"
  - name: leak
    kind: shell
    cmd: echo "${{ steps.plant.outputs.key }}"`,
	} {
		t.Run(name, func(t *testing.T) {
			flow, err := e.LoadBytes(fmt.Appendf(nil, "runs-on: host\nsteps:"+steps+"\n", dataDir))
			require.NoError(t, err)
			var out bytes.Buffer
			require.Error(t, e.Run(t.Context(), flow, WithLogWriter(&out)))
			assert.NotContains(t, out.String(), "s3cret")
			data, err := os.ReadFile(filepath.Join(dataDir, "secret"))
			require.NoError(t, err)
			assert.Equal(t, "key=s3cret", string(data))
		})
	}
}
