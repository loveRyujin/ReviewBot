package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/pkg/auth/chatgpt"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolate points the user config and cache dirs at a temp dir.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, dir)
	}
	return dir
}

func cfgFor(provider, auth, key string) *config.Config {
	cfg := config.NewDefault()
	cfg.AI.Provider, cfg.AI.Auth, cfg.AI.APIKey = provider, auth, key
	return cfg
}

func withModel(cfg *config.Config, model string) *config.Config {
	cfg.AI.Model = model
	return cfg
}

func TestNewWithAPIKey(t *testing.T) {
	for _, name := range []string{"openai", "deepseek", "gemini", "anthropic"} {
		t.Run(name, func(t *testing.T) {
			cfg := cfgFor(name, "", "test-key")
			cfg.AI.Model = "test-model"
			client, err := New(t.Context(), cfg)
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
			wantMsg: []string{`unsupported LLM provider "unsupported"`, "anthropic, cursor, deepseek, gemini, openai"},
		},
		{
			name:     "missing key, subscription available",
			cfg:      cfgFor("openai", "", ""),
			wantKind: ai.ErrAuthRequired,
			wantMsg:  []string{"ai.api_key is required for provider openai", "set ai.auth to subscription"},
		},
		{
			name:     "missing key, no subscription",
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
		{
			name:     "gemini without a model",
			cfg:      cfgFor("gemini", "", "k"),
			wantKind: ai.ErrInvalidRequest,
			wantMsg:  []string{"ai.model is required for provider gemini", "reviewbot config set ai.model", "--ai-model"},
		},
		{
			name:     "anthropic with an empty model",
			cfg:      withModel(cfgFor("anthropic", "", "k"), " "),
			wantKind: ai.ErrInvalidRequest,
			wantMsg:  []string{"ai.model is required for provider anthropic"},
		},
		{
			name:     "cursor with an api key but none set",
			cfg:      cfgFor("cursor", "api_key", ""),
			wantKind: ai.ErrAuthRequired,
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

func TestNewWithBadProxy(t *testing.T) {
	proxies := []struct {
		name    string
		set     func(*config.Config)
		wantMsg string
	}{
		{name: "http proxy", set: func(c *config.Config) { c.Proxy.ProxyURL = "://invalid" }, wantMsg: "invalid proxy URL"},
		{name: "socks proxy", set: func(c *config.Config) { c.Proxy.SocksURL = "http://proxy.example.com:8080" }, wantMsg: "invalid SOCKS URL"},
	}
	for _, name := range []string{"openai", "deepseek", "gemini", "anthropic"} {
		for _, p := range proxies {
			t.Run(name+"/"+p.name, func(t *testing.T) {
				cfg := cfgFor(name, "", "test-key")
				cfg.AI.Model = "test-model" // gemini and anthropic need one
				p.set(cfg)
				var err error
				require.NotPanics(t, func() { _, err = New(t.Context(), cfg) })
				require.ErrorContains(t, err, p.wantMsg)
			})
		}
	}
}

func TestResolveAuth(t *testing.T) {
	tests := []struct {
		provider, auth string
		want           Auth
	}{
		{"openai", "", APIKey},
		{"openai", "subscription", Subscription},
		{"anthropic", "", APIKey},
		{"cursor", "", Subscription},
		{"cursor", "api_key", APIKey},
	}
	for _, tt := range tests {
		got, err := ResolveAuth(cfgFor(tt.provider, tt.auth, ""))
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "%s/%q", tt.provider, tt.auth)
	}
	assert.Equal(t, []Auth{APIKey, Subscription}, Auths("openai"))
	assert.Equal(t, []Auth{Subscription, APIKey}, Auths("cursor"))
	assert.Nil(t, Auths("nope"))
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

// fakePlanAPI answers /models and /responses for a saved ChatGPT sign-in.
func fakePlanAPI(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var models []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer plan-access", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/models":
			_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-plan-default","visibility":"list"},{"slug":"gpt-plan-other","visibility":"list"}]}`)
		case "/responses":
			var body struct{ Model string }
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			models = append(models, body.Model)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"plan review\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{}}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	previous := planBaseURL
	planBaseURL = server.URL
	t.Cleanup(func() { planBaseURL = previous })
	return server, &models
}

func signIn(t *testing.T) {
	t.Helper()
	dir, err := config.DefaultDir()
	require.NoError(t, err)
	require.NoError(t, chatgpt.Store{Path: chatgpt.DefaultPath(dir)}.Save(&chatgpt.Record{
		ClientID: "oaiapp_test", Email: "user@example.com",
		AccessToken: "plan-access", RefreshToken: "plan-refresh",
		ExpiresAt: time.Now().Add(time.Hour), Scopes: []string{"chatgpt.tokens.use.direct"},
	}))
}

func TestOpenAIPlan(t *testing.T) {
	tests := []struct {
		name      string
		model     string
		wantModel string
	}{
		{name: "built-in default model asks the plan", model: config.DefaultModel, wantModel: "gpt-plan-default"},
		{name: "no model asks the plan", model: "", wantModel: "gpt-plan-default"},
		{name: "chosen model is kept", model: "gpt-plan-other", wantModel: "gpt-plan-other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t)
			_, sent := fakePlanAPI(t)
			signIn(t)
			cfg := cfgFor("openai", "subscription", "")
			cfg.AI.Model = tt.model
			cfg.AI.BaseURL = "http://127.0.0.1:1/not-for-plan-tokens"

			client, err := New(t.Context(), cfg)
			require.NoError(t, err)
			assert.Equal(t, tt.wantModel, cfg.AI.Model)
			assert.Equal(t, "Using ChatGPT plan · "+tt.wantModel+" · Manage usage: https://chatgpt.com/settings/usage", Notice(cfg))

			resp, err := client.ChatCompletion(t.Context(), "diff")
			require.NoError(t, err)
			assert.Equal(t, "plan review", resp.Text)
			assert.Equal(t, []string{tt.wantModel}, *sent, "ai.base_url is ignored for plan tokens")
		})
	}
}

func TestOpenAIPlanNotSignedIn(t *testing.T) {
	isolate(t)
	fakePlanAPI(t)
	_, err := New(t.Context(), cfgFor("openai", "subscription", ""))
	assert.Equal(t, ai.ErrAuthRequired, ai.KindOf(err))
	assert.Contains(t, err.Error(), "reviewbot auth login openai")
}

func TestCursor(t *testing.T) {
	isolate(t)
	cfg := cfgFor("cursor", "", "")
	cfg.AI.CLIPath = os.Args[0] // any executable will do; nothing is run here
	client, err := New(t.Context(), cfg)
	require.NoError(t, err)
	assert.NotNil(t, client)
	assert.Equal(t, "Using Cursor via cursor-agent · account default", Notice(cfg))
	cfg.AI.Model = "composer-2.5"
	assert.Equal(t, "Using Cursor via cursor-agent · composer-2.5", Notice(cfg))

	cfg.AI.CLIPath = filepath.Join(t.TempDir(), "missing")
	_, err = New(t.Context(), cfg)
	assert.Equal(t, ai.ErrNotInstalled, ai.KindOf(err))

	assert.Empty(t, Notice(cfgFor("openai", "", "k")))
}

func TestChatGPTAuthAndPlanClientOmitCustomProxyHeaders(t *testing.T) {
	isolate(t)
	signIn(t)

	var seenAuthHeader, seenPlanHeader string
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthHeader = r.Header.Get("X-Gateway-Key")
		w.WriteHeader(http.StatusOK)
	}))
	defer authServer.Close()

	planServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPlanHeader = r.Header.Get("X-Gateway-Key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-plan","display_name":"GPT Plan","visibility":"list"}]}`)
	}))
	defer planServer.Close()

	previous := planBaseURL
	planBaseURL = planServer.URL
	t.Cleanup(func() { planBaseURL = previous })

	cfg := cfgFor("openai", "subscription", "")
	cfg.Proxy.Headers = []string{"X-Gateway-Key=secret"}

	authClient, err := ChatGPTAuth(cfg)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, authServer.URL, nil)
	require.NoError(t, err)
	resp, err := authClient.HTTP.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Empty(t, seenAuthHeader, "custom proxy.headers must not be sent to OAuth endpoints")

	planClient, err := PlanClient(cfg)
	require.NoError(t, err)
	models, err := planClient.Models(t.Context())
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Empty(t, seenPlanHeader, "custom proxy.headers must not be sent to ChatGPT plan endpoints")
}
