package cmd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/loveRyujin/ReviewBot/pkg/auth/chatgpt"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCLIAuth(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantOK  bool
		wantOut []string
	}{
		{
			name:    "status when not signed in",
			args:    []string{"auth", "status", "openai"},
			wantOK:  true,
			wantOut: []string{"Not signed in to ChatGPT", "reviewbot auth login openai"},
		},
		{
			name:    "cursor logout leaves the CLI's sign-in alone",
			args:    []string{"auth", "logout", "cursor"},
			wantOK:  true,
			wantOut: []string{"cursor-agent logout"},
		},
		{
			name:    "logout when not signed in",
			args:    []string{"auth", "logout", "openai"},
			wantOK:  true,
			wantOut: []string{"Signed out of ChatGPT"},
		},
		{
			name:    "unknown provider",
			args:    []string{"auth", "login", "gemini"},
			wantOut: []string{`invalid argument "gemini"`},
		},
		{
			name:    "missing cursor CLI",
			args:    []string{"auth", "status", "cursor"},
			wantOut: []string{"Cannot find the Cursor CLI", "ai.cli_path"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setConfigEnv(t, dir)
			t.Setenv("PATH", dir) // no cursor-agent
			t.Setenv("REVIEWBOT_AI_CLI_PATH", filepath.Join(dir, "missing-cursor-agent"))
			out, ok := runCLIResult(t, dir, tt.args...)
			assert.Equal(t, tt.wantOK, ok, out)
			for _, want := range tt.wantOut {
				assert.Contains(t, out, want)
			}
		})
	}
}

func TestCLIAuthStatusSignedInWithoutPlan(t *testing.T) {
	dir := t.TempDir()
	setConfigEnv(t, dir)
	configDir, err := config.DefaultDir()
	require.NoError(t, err)
	require.NoError(t, chatgpt.Store{Path: chatgpt.DefaultPath(configDir)}.Save(&chatgpt.Record{
		Email: "user@example.com", ClientID: "oaiapp_test",
		AccessToken: "a", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour),
		Scopes: []string{"openid", "email"},
	}))
	out, ok := runCLIResult(t, dir, "auth", "status", "openai")
	require.True(t, ok, out)
	assert.Contains(t, out, "Signed in to ChatGPT as user@example.com")
	assert.Contains(t, out, "Plan usage was not granted")
}
