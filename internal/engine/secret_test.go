package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewSecretManager(t *testing.T) {
	sm := NewSecretManager()

	assert.NotNil(t, sm)
	assert.Empty(t, sm.secrets)
}

func TestSecretManager_Load_FromEnv(t *testing.T) {
	t.Setenv("TEST_SECRET", "secret_value")

	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{Env: "TEST_SECRET"}},
	})

	require.NoError(t, err)
	value, ok := sm.Get("my_secret")
	assert.True(t, ok)
	assert.Equal(t, "secret_value", value)
}

func TestSecretManager_Load_FromFile(t *testing.T) {
	tempDir := t.TempDir()
	secretFile := filepath.Join(tempDir, "secret")
	require.NoError(t, os.WriteFile(secretFile, []byte("file_secret_value\n"), fileMode))

	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{File: secretFile}},
	})

	require.NoError(t, err)
	value, ok := sm.Get("my_secret")
	assert.True(t, ok)
	assert.Equal(t, "file_secret_value", value) // trimmed
}

func TestSecretManager_Load_EnvFallbackToFile(t *testing.T) {
	// Env not set, should fall back to file
	tempDir := t.TempDir()
	secretFile := filepath.Join(tempDir, "secret")
	require.NoError(t, os.WriteFile(secretFile, []byte("fallback_value"), fileMode))

	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{Env: "NONEXISTENT_VAR", File: secretFile}},
	})

	require.NoError(t, err)
	value, ok := sm.Get("my_secret")
	assert.True(t, ok)
	assert.Equal(t, "fallback_value", value)
}

func TestSecretManager_Load_EnvPreferredOverFile(t *testing.T) {
	t.Setenv("TEST_SECRET", "env_value")

	tempDir := t.TempDir()
	secretFile := filepath.Join(tempDir, "secret")
	require.NoError(t, os.WriteFile(secretFile, []byte("file_value"), fileMode))

	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{Env: "TEST_SECRET", File: secretFile}},
	})

	require.NoError(t, err)
	value, ok := sm.Get("my_secret")
	assert.True(t, ok)
	assert.Equal(t, "env_value", value) // env takes precedence
}

func TestSecretManager_Load_MissingEnv(t *testing.T) {
	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{Env: "NONEXISTENT_VAR"}},
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSecretEnvNotSet)
}

func TestSecretManager_Load_MissingFile(t *testing.T) {
	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{File: "/nonexistent/path"}},
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSecretFileRead)
}

func TestSecretManager_Load_EmptySource(t *testing.T) {
	sm := NewSecretManager()
	err := sm.Load([]SecretDeclaration{
		{Name: "my_secret", From: SecretSource{}},
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSecretSourceEmpty)
}

func TestSecretManager_Get_NotFound(t *testing.T) {
	sm := NewSecretManager()

	_, ok := sm.Get("nonexistent")
	assert.False(t, ok)
}

func TestSecretManager_Mask(t *testing.T) {
	sm := NewSecretManager()
	sm.Set("api_key", "sk-12345")
	sm.Set("password", "secret123")

	input := "Using API key sk-12345 with password secret123"
	masked := sm.Mask(input)

	assert.Equal(t, "Using API key *** with password ***", masked)
	assert.NotContains(t, masked, "sk-12345")
	assert.NotContains(t, masked, "secret123")
}

// TestSecretManager_Mask_NestedSecrets masks repeatedly, as map order is random.
func TestSecretManager_Mask_NestedSecrets(t *testing.T) {
	sm := NewSecretManager()
	sm.Set("short", "hunter2")
	sm.Set("long", "hunter2-and-more")

	for range 50 {
		assert.Equal(t, "token ***", sm.Mask("token hunter2-and-more"))
	}
}

func TestSecretManager_Mask_EmptySecret(t *testing.T) {
	sm := NewSecretManager()
	sm.Set("empty", "")

	input := "This should not change"
	masked := sm.Mask(input)

	assert.Equal(t, input, masked)
}

func TestSecretManager_Clone(t *testing.T) {
	sm := NewSecretManager()
	sm.Set("original", "value")

	clone := sm.Clone()
	clone.Set("new", "new_value")

	// Original should not have the new secret
	assert.NotContains(t, sm.secrets, "new")
	// Clone should have both
	assert.Contains(t, clone.secrets, "original")
	assert.Contains(t, clone.secrets, "new")
}

func TestSecretManager_Clone_Override(t *testing.T) {
	sm := NewSecretManager()
	sm.Set("api_key", "original_value")

	clone := sm.Clone()
	clone.Set("api_key", "overridden_value")

	// Original should keep its value
	value, _ := sm.Get("api_key")
	assert.Equal(t, "original_value", value)

	// Clone should have the overridden value
	value, _ = clone.Get("api_key")
	assert.Equal(t, "overridden_value", value)
}

func TestSecretManager_Clear(t *testing.T) {
	sm := NewSecretManager()
	sm.Set("secret", "value")

	sm.Clear()

	assert.Empty(t, sm.secrets)
}

func TestSecretManager_Load_Optional(t *testing.T) {
	tests := []struct {
		name   string
		from   SecretSource
		stored map[string]string
	}{
		{name: "env not set", from: SecretSource{Env: "NONEXISTENT_VAR"}},
		{name: "file missing", from: SecretSource{File: "/nonexistent/path"}},
		{name: "not granted", from: SecretSource{Store: "token"}, stored: map[string]string{}},
		{name: "no store", from: SecretSource{Store: "token"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sm := NewSecretManager()
			sm.stored = tt.stored
			require.NoError(t, sm.Load([]SecretDeclaration{{Name: "my_secret", From: tt.from, Optional: true}}))

			value, ok := sm.Get("my_secret")
			assert.True(t, ok)
			assert.Empty(t, value)
		})
	}

	t.Run("granted", func(t *testing.T) {
		sm := NewSecretManager()
		sm.stored = map[string]string{"token": "s3cret"}
		require.NoError(t, sm.Load([]SecretDeclaration{{Name: "my_secret", From: SecretSource{Store: "token"}, Optional: true}}))

		value, _ := sm.Get("my_secret")
		assert.Equal(t, "s3cret", value)
	})

	// a secret which exists but can't be read is a misconfiguration, not a missing secret
	t.Run("unreadable file", func(t *testing.T) {
		sm := NewSecretManager()
		err := sm.Load([]SecretDeclaration{{Name: "my_secret", From: SecretSource{File: t.TempDir()}, Optional: true}})

		assert.ErrorIs(t, err, ErrSecretFileRead)
	})
}
