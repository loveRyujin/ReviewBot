package cmd

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// runCLIResult runs the CLI in a fresh process and returns its output and
// whether it succeeded.
func runCLIResult(t *testing.T, dir string, args ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	process.Dir = dir
	output, err := process.CombinedOutput()
	return string(output), err == nil
}

func TestCLIProviderErrors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		wantOut []string
	}{
		{
			name:    "API key provider without a key",
			env:     map[string]string{"REVIEWBOT_AI_PROVIDER": "openai"},
			args:    []string{"review", "--mode", "external", "diff"},
			wantOut: []string{"ai.api_key is required for provider openai", "set ai.auth to subscription"},
		},
		{
			name:    "ChatGPT plan without a sign-in",
			env:     map[string]string{"REVIEWBOT_AI_PROVIDER": "openai"},
			args:    []string{"review", "--mode", "external", "--ai-auth", "subscription", "diff"},
			wantOut: []string{"Not signed in to ChatGPT", "reviewbot auth login openai"},
		},
		{
			name:    "unknown auth mode",
			args:    []string{"review", "--mode", "external", "--ai-auth", "password", "diff"},
			wantOut: []string{`auth must be api_key or subscription, got "password"`},
		},
		{
			name:    "auth the provider lacks",
			env:     map[string]string{"REVIEWBOT_AI_PROVIDER": "deepseek"},
			args:    []string{"review", "--mode", "external", "--ai-auth", "subscription", "diff"},
			wantOut: []string{`provider "deepseek" does not support auth "subscription"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setConfigEnv(t, dir)
			t.Setenv("REVIEWBOT_AI_API_KEY", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			out, ok := runCLIResult(t, dir, tt.args...)
			assert.False(t, ok, out)
			for _, want := range tt.wantOut {
				assert.Contains(t, out, want)
			}
			assert.False(t, strings.Contains(out, "panic"), out)
		})
	}
}
