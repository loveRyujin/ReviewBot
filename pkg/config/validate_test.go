package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAIConfigValidate(t *testing.T) {
	valid := NewDefault().AI
	tests := []struct {
		name    string
		change  func(*AIConfig)
		wantErr string
	}{
		{name: "defaults without a key", change: func(*AIConfig) {}},
		{name: "api_key auth", change: func(a *AIConfig) { a.Auth = "api_key" }},
		{name: "subscription auth", change: func(a *AIConfig) { a.Auth = "subscription" }},
		{name: "unknown auth", change: func(a *AIConfig) { a.Auth = "password" }, wantErr: `auth must be api_key or subscription, got "password"`},
		{name: "missing provider", change: func(a *AIConfig) { a.Provider = " " }, wantErr: "provider cannot be empty"},
		{name: "temperature out of range", change: func(a *AIConfig) { a.Temperature = 1.5 }, wantErr: "temperature"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := valid
			tt.change(&a)
			err := a.Validate()
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestLoadAuthSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviewbot.yaml")
	require.NoError(t, os.WriteFile(path, []byte("ai:\n  provider: cursor\n  auth: api_key\n  cli_path: /opt/cursor-agent\n"), 0o600))
	t.Setenv("REVIEWBOT_TEST_AI_AUTH", "")

	cfg, err := Load(LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT_TEST"})
	require.NoError(t, err, "a missing api_key is checked by the provider, not here")
	assert.Equal(t, "api_key", cfg.AI.Auth)
	assert.Equal(t, "/opt/cursor-agent", cfg.AI.CLIPath)

	t.Setenv("REVIEWBOT_TEST_AI_AUTH", "subscription")
	cfg, err = Load(LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT_TEST"})
	require.NoError(t, err)
	assert.Equal(t, "subscription", cfg.AI.Auth, "the environment overrides the file")

	cfg, err = Load(LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT_TEST", Overrides: Overrides{Auth: "api_key"}})
	require.NoError(t, err)
	assert.Equal(t, "api_key", cfg.AI.Auth, "a flag overrides the environment")

	_, err = Load(LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT_TEST", Overrides: Overrides{Auth: "token"}})
	assert.ErrorContains(t, err, "ai: auth must be api_key or subscription")
}

func TestDirs(t *testing.T) {
	// Separate roots, as on a real system: on Linux both dirs would
	// otherwise resolve to the same <dir>/reviewbot.
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("APPDATA", filepath.Join(dir, "roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "local"))
	configDir, err := DefaultDir()
	require.NoError(t, err)
	assert.Equal(t, "reviewbot", filepath.Base(configDir))
	cacheDir, err := CacheDir()
	require.NoError(t, err)
	assert.Equal(t, "reviewbot", filepath.Base(cacheDir))
	assert.NotEqual(t, configDir, cacheDir)
}
