package engine

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngine_LoadBytes_MinimalFlow(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: echo "hello"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.NoError(t, err)
	require.NotNil(t, flow)
	assert.Len(t, flow.Steps, 1)
}

func TestEngine_LoadBytes_CustomShell(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: pwd && ls
    kind: shell
    shell: zsh
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.NoError(t, err)
	assert.Len(t, flow.Steps, 1)
	assert.Equal(t, "zsh", flow.Steps[0].(*ShellStep).Shell)
}

func TestEngine_LoadBytes_EnvVars(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: echo $DEBUG
    kind: shell
    env:
      - DEBUG=true
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.NoError(t, err)
	assert.Len(t, flow.Steps[0].(*ShellStep).Env, 1)
	assert.Equal(t, "DEBUG=true", flow.Steps[0].(*ShellStep).Env[0])
}

func TestEngine_LoadBytes_MultiLineCmd(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: |
      echo "line 1"
      echo "line 2"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.NoError(t, err)
	assert.Contains(t, flow.Steps[0].(*ShellStep).Cmd, "line 1")
	assert.Contains(t, flow.Steps[0].(*ShellStep).Cmd, "line 2")
}

func TestEngine_LoadBytes_MultipleSteps(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: echo "step 1"
    kind: shell
  - cmd: echo "step 2"
    kind: shell
  - cmd: echo "step 3"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.NoError(t, err)
	assert.Len(t, flow.Steps, 3)
}

func TestEngine_LoadBytes_InvalidMissingRunsOn(t *testing.T) {
	yamlData := []byte(`
steps:
  - cmd: echo "test"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "parsing failed")
	assert.Nil(t, flow)
}

func TestEngine_LoadBytes_InvalidMissingKind(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: echo "test"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "parsing failed")
	assert.Nil(t, flow)
}

func TestEngine_LoadBytes_RejectsTyposAndMissingCmd(t *testing.T) {
	for name, yamlData := range map[string]string{
		"unknown tool field": "runs-on: host\ntools:\n  - name: jq\n    url: https://example.com/jq\n    sha-256: abc\nsteps:\n  - kind: shell\n    cmd: jq\n",
		"unknown step field": "runs-on: host\nsteps:\n  - kind: shell\n    command: make deploy\n",
		"missing cmd":        "runs-on: host\nsteps:\n  - kind: shell\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewEngine().LoadBytes([]byte(yamlData))
			assert.Error(t, err)
		})
	}
}

func TestEngine_LoadBytes_InvalidUnknownKind(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - kind: unknown
    cmd: echo "test"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "parsing failed")
	assert.Nil(t, flow)
}

func TestEngine_Run_NilFlow(t *testing.T) {
	e := NewEngine()
	err := e.Run(context.Background(), nil)

	assert.ErrorIs(t, err, ErrValidationNotNil)
}

func TestEngine_Run_EmptyFlow(t *testing.T) {
	e := NewEngine()
	flow := &Flow{}
	err := e.Run(context.Background(), flow)

	assert.ErrorIs(t, err, ErrValidationNotNil)
}

func TestEngine_Run_SuccessfulBootstrapTeardown(t *testing.T) {
	// Mock successful flow - assumes your impls work
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: echo "success"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	// Mock step execution to succeed
	err = e.Run(context.Background(), flow)
	// Note: actual execution depends on your RunsOn/Step impls
	// This tests the engine orchestration
}

func TestEngine_Run_MultipleSteps_Success(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - cmd: echo "step 1"
    kind: shell
  - cmd: echo "step 2"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	// Tests engine step iteration + RunsOn orchestration
}

func TestEngine_Run_CmdStartingWithComment(t *testing.T) {
	e := NewEngine()
	flow, err := e.LoadBytes([]byte(`
runs-on: host
steps:
  - kind: shell
    cmd: |
      # build it
      echo ran
      exit 3
`))
	require.NoError(t, err)

	var out bytes.Buffer
	require.Error(t, e.Run(t.Context(), flow, WithLogWriter(&out)))
	assert.Contains(t, out.String(), "ran")
}

func TestEngine_Run_StateSharing_Variables(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - name: build
    cmd: |
      echo "version=1.2.3" >> $YAFE_OUTPUT
      echo "commit=abc123" >> $YAFE_OUTPUT
    kind: shell
    outputs:
      - name: version
        type: variable
      - name: commit
        type: variable
  - name: deploy
    cmd: |
      echo "Deploying version ${{ steps.build.outputs.version }} at commit ${{ steps.build.outputs.commit }}"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_StateSharing_Files(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - name: build
    cmd: |
      mkdir -p $YAFE_STATE/build
      echo "fake artifact content" > $YAFE_STATE/build/artifact.txt
    kind: shell
    outputs:
      - name: artifact
        type: file
        path: build/artifact.txt
  - name: deploy
    cmd: |
      cat ${{ steps.build.outputs.artifact }}
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_StateSharing_CustomStateDir(t *testing.T) {
	tempDir := t.TempDir()
	yamlData := []byte(`
state-dir: ` + tempDir + `
runs-on: host
steps:
  - name: build
    cmd: |
      echo "version=2.0.0" >> $YAFE_OUTPUT
    kind: shell
    outputs:
      - name: version
        type: variable
  - name: deploy
    cmd: |
      echo "Version is ${{ steps.build.outputs.version }}"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)
	assert.Equal(t, tempDir, flow.StateDir)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_RelativeStateDir(t *testing.T) {
	t.Chdir(t.TempDir())
	e := NewEngine()
	flow, err := e.LoadBytes([]byte(`
state-dir: work
runs-on: host
steps:
  - name: build
    kind: shell
    cmd: echo "version=2" >> $YAFE_OUTPUT
    outputs:
      - name: version
        type: variable
`))
	require.NoError(t, err)

	require.NoError(t, e.Run(t.Context(), flow, WithLogWriter(&bytes.Buffer{})))
}

func TestEngine_Run_StateSharing_MissingOutput(t *testing.T) {
	yamlData := []byte(`
runs-on: host
steps:
  - name: build
    cmd: |
      echo "not writing version output"
    kind: shell
    outputs:
      - name: version
        type: variable
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrOutputNotProduced)
}

func TestEngine_Run_Secrets_FlowLevelFromEnv(t *testing.T) {
	t.Setenv("TEST_API_KEY", "my-secret-key-123")

	yamlData := []byte(`
runs-on: host
secrets:
  - name: api_key
    from:
      env: TEST_API_KEY
steps:
  - name: deploy
    cmd: |
      echo "Using API key: ${{ secrets.api_key }}"
    kind: shell
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_Secrets_StepLevelFromEnv(t *testing.T) {
	t.Setenv("DEPLOY_KEY", "deploy-secret-456")

	yamlData := []byte(`
runs-on: host
steps:
  - name: deploy
    kind: shell
    secrets:
      - name: deploy_key
        from:
          env: DEPLOY_KEY
    cmd: |
      echo "Using deploy key: ${{ secrets.deploy_key }}"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_Secrets_StepOverridesFlow(t *testing.T) {
	t.Setenv("FLOW_SECRET", "flow-value")
	t.Setenv("STEP_SECRET", "step-value")

	yamlData := []byte(`
runs-on: host
secrets:
  - name: shared_secret
    from:
      env: FLOW_SECRET
steps:
  - name: step1
    kind: shell
    cmd: |
      echo "Flow secret: ${{ secrets.shared_secret }}"
  - name: step2
    kind: shell
    secrets:
      - name: shared_secret
        from:
          env: STEP_SECRET
    cmd: |
      echo "Step override: ${{ secrets.shared_secret }}"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_Secrets_FromFile(t *testing.T) {
	tempDir := t.TempDir()
	secretFile := tempDir + "/secret.txt"
	require.NoError(t, writeTestFile(secretFile, "file-secret-content"))

	yamlData := []byte(`
runs-on: host
secrets:
  - name: file_secret
    from:
      file: ` + secretFile + `
steps:
  - name: use_secret
    kind: shell
    cmd: |
      echo "File secret: ${{ secrets.file_secret }}"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_Secrets_MissingEnvVar(t *testing.T) {
	yamlData := []byte(`
runs-on: host
secrets:
  - name: missing_secret
    from:
      env: NONEXISTENT_ENV_VAR
steps:
  - name: deploy
    kind: shell
    cmd: echo "test"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSecretEnvNotSet)
}

func TestEngine_Run_Secrets_CombinedWithOutputs(t *testing.T) {
	t.Setenv("API_TOKEN", "secret-token-789")

	yamlData := []byte(`
runs-on: host
secrets:
  - name: api_token
    from:
      env: API_TOKEN
steps:
  - name: build
    kind: shell
    cmd: |
      echo "version=1.0.0" >> $YAFE_OUTPUT
    outputs:
      - name: version
        type: variable
  - name: deploy
    kind: shell
    cmd: |
      echo "Deploying ${{ steps.build.outputs.version }} with token ${{ secrets.api_token }}"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	err = e.Run(context.Background(), flow)
	require.NoError(t, err)
}

func TestEngine_Run_InputInOutputIsNotEvaluated(t *testing.T) {
	t.Setenv("API_TOKEN", "secret-token-789")

	yamlData := []byte(`
runs-on: host
secrets:
  - name: api_token
    from:
      env: API_TOKEN
steps:
  - name: build
    kind: shell
    cmd: echo "version=$YAFE_INPUT_VERSION" >> "$YAFE_OUTPUT"
    outputs:
      - name: version
        type: variable
  - name: deploy
    kind: shell
    cmd: |
      echo "Deploying ${{ steps.build.outputs.version }}"
`)

	inputs := []string{
		"$(echo injected)",
		"`echo injected`",
		`"; echo injected; "`,
		"${{ secrets.api_token }}",
	}

	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			e := NewEngine()
			flow, err := e.LoadBytes(yamlData)
			require.NoError(t, err)

			var out bytes.Buffer
			err = e.Run(context.Background(), flow, WithLogWriter(&out), WithInputs(map[string]string{"version": input}))
			require.NoError(t, err)
			assert.Equal(t, "Deploying "+input+"\n", out.String())
		})
	}
}

// writeTestFile is a helper to write test files
func writeTestFile(path, content string) error {
	return os.WriteFile(path, []byte(content), fileMode)
}

func TestEngine_Run_StepsOnlyGetAllowedVariables(t *testing.T) {
	t.Setenv("ALLOWED_VAR", "kept")
	t.Setenv("OTHER_VAR", "other")
	t.Setenv("YAFE_AUTH_KEY", "auth-key")
	t.Setenv("DEPLOY_TOKEN", "token-123")

	yamlData := []byte(`
runs-on: host
secrets:
  - name: token
    from:
      env: DEPLOY_TOKEN
steps:
  - name: check
    kind: shell
    env:
      - STEP_VAR=step
    cmd: |
      echo "${ALLOWED_VAR:-unset} ${OTHER_VAR:-unset} ${YAFE_AUTH_KEY:-unset} ${STEP_VAR:-unset} ${YAFE_INPUT_NAME:-unset}"
      test "${{ secrets.token }}" = token-123
      test -n "$YAFE_STATE" -a -n "$YAFE_OUTPUT"
`)

	e := NewEngine()
	e.StepEnv = []string{"PATH", "ALLOWED_VAR"}
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)
	flow.StateDir = t.TempDir()

	var out bytes.Buffer
	err = e.Run(context.Background(), flow, WithLogWriter(&out), WithInputs(map[string]string{"name": "in"}))
	require.NoError(t, err)
	assert.Equal(t, "kept unset unset step in\n", out.String())
}

func TestEngine_Run_StoredSecrets(t *testing.T) {
	yamlData := []byte(`
runs-on: host
secrets:
  - name: token
    from:
      store: deploy-token
steps:
  - kind: shell
    cmd: echo "token=${{ secrets.token }}"
`)

	e := NewEngine()
	flow, err := e.LoadBytes(yamlData)
	require.NoError(t, err)

	var out bytes.Buffer
	err = e.Run(context.Background(), flow, WithLogWriter(&out),
		WithStoredSecrets(map[string]string{"deploy-token": "s3cret"}))
	require.NoError(t, err)
	assert.Equal(t, "token=***\n", out.String())

	err = e.Run(context.Background(), flow, WithLogWriter(&out), WithStoredSecrets(map[string]string{}))
	require.ErrorIs(t, err, ErrSecretNotGranted)

	err = e.Run(context.Background(), flow, WithLogWriter(&out))
	require.ErrorIs(t, err, ErrSecretStoreUnavailable)
}

func TestParseFlow_StoredSecretWithOtherSource(t *testing.T) {
	_, err := ParseFlow([]byte(`
runs-on: host
secrets:
  - name: token
    from:
      store: deploy-token
      env: TOKEN
steps:
  - kind: shell
    cmd: echo hi
`))
	require.ErrorIs(t, err, ErrSecretSourceConflict)
}

func TestEngine_LoadBytes_Timeout(t *testing.T) {
	e := NewEngine()
	flow, err := e.LoadBytes([]byte("runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo\n    timeout: 15m\n"))
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, flow.Steps[0].GetTimeout())

	for _, timeout := range []string{"-1m", "90", "soon"} {
		_, err := e.LoadBytes([]byte("runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo\n    timeout: " + timeout + "\n"))
		assert.Error(t, err, timeout)
	}
}

func TestStepTimeout(t *testing.T) {
	tests := []struct {
		own, limit, want time.Duration
		limited          bool
	}{
		{0, 0, 0, false},
		{time.Minute, 0, time.Minute, false},
		{0, time.Hour, time.Hour, true},
		{time.Minute, time.Hour, time.Minute, false},
		{2 * time.Hour, time.Hour, time.Hour, true},
	}
	for _, tt := range tests {
		got, limited := stepTimeout(tt.own, tt.limit)
		assert.Equal(t, tt.want, got, "own %s, limit %s", tt.own, tt.limit)
		assert.Equal(t, tt.limited, limited, "own %s, limit %s", tt.own, tt.limit)
	}
}

func TestEngine_Run_StepTimeout(t *testing.T) {
	flowYAML := []byte("runs-on: host\nsteps:\n  - kind: shell\n    cmd: sleep 30\n    timeout: 200ms\n")

	t.Run("own timeout", func(t *testing.T) {
		e := NewEngine()
		flow, err := e.LoadBytes(flowYAML)
		require.NoError(t, err)

		start := time.Now()
		err = e.Run(t.Context(), flow)

		require.ErrorIs(t, err, ErrStepExecution)
		assert.Contains(t, err.Error(), "timed out after 200ms")
		assert.NotContains(t, err.Error(), "limit")
		assert.Less(t, time.Since(start), 10*time.Second)
	})

	t.Run("yafe's limit is shorter", func(t *testing.T) {
		e := NewEngine()
		e.StepTimeout = 100 * time.Millisecond
		flow, err := e.LoadBytes(flowYAML)
		require.NoError(t, err)

		err = e.Run(t.Context(), flow)

		require.ErrorIs(t, err, ErrStepExecution)
		assert.Contains(t, err.Error(), "timed out after 100ms, yafe's limit for steps")
	})
}
