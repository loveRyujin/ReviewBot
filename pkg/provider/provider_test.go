package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cfgFor(provider, auth, key string) *config.Config {
	cfg := config.NewDefault()
	cfg.AI.Provider, cfg.AI.Auth, cfg.AI.APIKey = provider, auth, key
	return cfg
}

func TestNewWithAPIKey(t *testing.T) {
	for _, name := range []string{"openai", "deepseek", "gemini", "anthropic"} {
		t.Run(name, func(t *testing.T) {
			client, err := New(t.Context(), cfgFor(name, "", "test-key"))
			require.NoError(t, err)
			assert.NotNil(t, client)
		})
	}
}

func TestNewErrors(t *testing.T) {
	tests := []struct {
		name     string
		cfg      *config.Config
		wantKind ai.ErrorKind
		wantMsg  []string
		notMsg   string
	}{
		{
			name:    "unsupported provider",
			cfg:     cfgFor("unsupported", "", "k"),
			wantMsg: []string{`unsupported LLM provider "unsupported"`, "anthropic, deepseek, gemini, openai"},
		},
		{
			name:     "missing key",
			cfg:      cfgFor("openai", "", ""),
			wantKind: ai.ErrAuthRequired,
			wantMsg:  []string{"ai.api_key is required for provider openai", "REVIEWBOT_AI_API_KEY"},
		},
		{
			name:     "blank key",
			cfg:      cfgFor("deepseek", "api_key", " "),
			wantKind: ai.ErrAuthRequired,
			wantMsg:  []string{"ai.api_key is required for provider deepseek"},
			notMsg:   "subscription",
		},
		{
			name:    "auth the provider lacks",
			cfg:     cfgFor("gemini", "subscription", "k"),
			wantMsg: []string{`provider "gemini" does not support auth "subscription" (supported: api_key)`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := New(t.Context(), tt.cfg)
			require.Error(t, err)
			assert.Nil(t, client)
			assert.Equal(t, tt.wantKind, ai.KindOf(err))
			for _, msg := range tt.wantMsg {
				assert.Contains(t, err.Error(), msg)
			}
			if tt.notMsg != "" {
				assert.NotContains(t, err.Error(), tt.notMsg)
			}
		})
	}
}

func TestResolveAuth(t *testing.T) {
	tests := []struct {
		provider, auth string
		want           Auth
	}{
		{"openai", "", APIKey},
		{"openai", "api_key", APIKey},
		{"anthropic", "", APIKey},
	}
	for _, tt := range tests {
		got, err := ResolveAuth(cfgFor(tt.provider, tt.auth, ""))
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "%s/%q", tt.provider, tt.auth)
	}
	assert.Equal(t, []Auth{APIKey}, Auths("openai"))
	assert.Nil(t, Auths("nope"))
	assert.Empty(t, Notice(cfgFor("openai", "", "k")))
}

func TestAnthropicFromConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/messages", r.URL.Path)
		assert.Equal(t, "test-anthropic-key", r.Header.Get("x-api-key"))
		assert.Equal(t, "factory", r.Header.Get("X-Test"))
		var payload struct {
			Model     string
			MaxTokens int `json:"max_tokens"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		assert.Equal(t, "claude-test", payload.Model)
		assert.Equal(t, 2048, payload.MaxTokens)
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"review"}]}`)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "reviewbot.yaml")
	settings := "ai:\n  provider: anthropic\n  api_key: \"\"\n  model: claude-test\n  max_tokens: 2048\n  base_url: " + server.URL + "\nproxy:\n  headers: [\"X-Test=factory\"]\n"
	require.NoError(t, os.WriteFile(path, []byte(settings), 0o600))
	t.Setenv("REVIEWBOT_AI_API_KEY", "test-anthropic-key")
	cfg, err := config.Load(config.LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT"})
	require.NoError(t, err)

	client, err := New(t.Context(), cfg)
	require.NoError(t, err)
	resp, err := client.ChatCompletion(t.Context(), "test")
	require.NoError(t, err)
	assert.Equal(t, "review", resp.Text)

	cfg.Proxy.ProxyURL = "://invalid"
	client, err = New(t.Context(), cfg)
	require.ErrorContains(t, err, "invalid proxy URL")
	assert.Nil(t, client)
}
