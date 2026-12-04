package engine

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskingWriter(t *testing.T) {
	tests := map[string]struct {
		secrets []string
		input   string
		want    string
	}{
		"single":                 {[]string{"s3cret"}, "key=s3cret!\n", "key=***!\n"},
		"multiline":              {[]string{"line1\nline2"}, "a line1\nline2 b", "a *** b"},
		"contains other secret":  {[]string{"abc", "abcdef"}, "abcdef abc", "*** ***"},
		"self-overlapping":       {[]string{"aba"}, "xaba", "x***"},
		"incomplete secret kept": {[]string{"s3cret"}, "s3cre", "s3cre"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			secrets := NewSecretManager()
			for _, s := range tt.secrets {
				secrets.Set(s, s)
			}

			// Every chunk size must give the same result
			for size := 1; size <= len(tt.input); size++ {
				var out bytes.Buffer
				w := newMaskingWriter(&out)
				w.AddSecrets(secrets)
				for rest := []byte(tt.input); len(rest) > 0; {
					n := min(size, len(rest))
					_, err := w.Write(rest[:n])
					require.NoError(t, err)
					rest = rest[n:]
				}
				require.NoError(t, w.Flush())
				assert.Equal(t, tt.want, out.String(), "chunk size %d", size)
			}
		})
	}
}

func TestEngine_Run_MasksSecretsInLog(t *testing.T) {
	t.Setenv("FLOW_TOKEN", "flow-token-abc")
	t.Setenv("STEP_TOKEN", "step-token-xyz")

	// Step 2 prints the step-level secret of step 1.
	e := NewEngine()
	flow, err := e.LoadBytes([]byte(`
runs-on: host
secrets:
  - name: token
    from: {env: FLOW_TOKEN}
steps:
  - kind: shell
    secrets:
      - name: token
        from: {env: STEP_TOKEN}
    cmd: |
      echo "${{ secrets.token }}" | tee saved
      echo "${{ secrets.token }}" >&2
  - kind: shell
    cmd: |
      cat saved
      echo "${{ secrets.token }}"
`))
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, e.Run(context.Background(), flow, WithLogWriter(&out)))
	assert.Equal(t, "***\n***\n***\n***\n", out.String())
}

func TestShellStep_ScriptIsPrivate(t *testing.T) {
	e := NewEngine()
	flow, err := e.LoadBytes([]byte(`
runs-on: host
steps:
  - kind: shell
    cmd: ls -l "$0" | cut -c1-10
`))
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, e.Run(context.Background(), flow, WithLogWriter(&out)))
	assert.Equal(t, "-rwx------\n", out.String())
}
