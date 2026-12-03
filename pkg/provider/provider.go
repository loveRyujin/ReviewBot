// Package provider builds the model client for the configured provider and
// auth mode. Each provider says which ways of accessing it it supports, so
// adding one is a single entry here plus its own package.
package provider

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/llm/cursor"
	"github.com/loveRyujin/ReviewBot/llm/openai"
	"github.com/loveRyujin/ReviewBot/pkg/auth/chatgpt"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/loveRyujin/ReviewBot/proxy"
)

// Auth is how a provider is accessed.
type Auth string

const (
	// APIKey uses ai.api_key.
	APIKey Auth = "api_key"
	// Subscription uses the user's plan: a ChatGPT sign-in for openai, the
	// cursor-agent sign-in for cursor.
	Subscription Auth = "subscription"
)

type builder func(ctx context.Context, cfg *config.Config, auth Auth) (ai.TextGenerator, error)

type method struct {
	needsKey bool
	build    builder
}

type spec struct {
	defaultAuth Auth
	methods     map[Auth]method
	// needsModel: the provider has no sensible default model, so ai.model
	// must be set rather than falling back to the built-in OpenAI one.
	needsModel bool
}

// planBaseURL is where ChatGPT plan requests go; tests replace it.
var planBaseURL = openai.PlanAPI

var registry = map[string]spec{
	ai.OpenAI.String(): {
		defaultAuth: APIKey,
		methods: map[Auth]method{
			APIKey:       {needsKey: true, build: openAIWithKey},
			Subscription: {build: openAIWithPlan},
		},
	},
	ai.DeepSeek.String(): {
		defaultAuth: APIKey,
		methods: map[Auth]method{APIKey: {needsKey: true, build: func(_ context.Context, cfg *config.Config, _ Auth) (ai.TextGenerator, error) {
			return cfg.DeepSeekConfig().New(cfg.ProxyConfig())
		}}},
	},
	ai.Gemini.String(): {
		defaultAuth: APIKey,
		needsModel:  true,
		methods: map[Auth]method{APIKey: {needsKey: true, build: func(ctx context.Context, cfg *config.Config, _ Auth) (ai.TextGenerator, error) {
			return cfg.GeminiConfig().New(ctx, cfg.ProxyConfig())
		}}},
	},
	ai.Anthropic.String(): {
		defaultAuth: APIKey,
		needsModel:  true,
		methods: map[Auth]method{APIKey: {needsKey: true, build: func(_ context.Context, cfg *config.Config, _ Auth) (ai.TextGenerator, error) {
			return cfg.AnthropicConfig().New(cfg.ProxyConfig())
		}}},
	},
	ai.Cursor.String(): {
		defaultAuth: Subscription,
		methods: map[Auth]method{
			Subscription: {build: cursorClient},
			APIKey:       {needsKey: true, build: cursorClient},
		},
	},
}

// Names lists the supported providers.
func Names() []string {
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Auths lists the auth modes a provider supports, its default first.
func Auths(name string) []Auth {
	s, ok := registry[name]
	if !ok {
		return nil
	}
	auths := []Auth{s.defaultAuth}
	for a := range s.methods {
		if a != s.defaultAuth {
			auths = append(auths, a)
		}
	}
	slices.Sort(auths[1:])
	return auths
}

// ResolveAuth returns the configured auth mode, or the provider's default.
func ResolveAuth(cfg *config.Config) (Auth, error) {
	s, ok := registry[cfg.AI.Provider]
	if !ok {
		return "", fmt.Errorf("unsupported LLM provider %q (supported: %s)", cfg.AI.Provider, strings.Join(Names(), ", "))
	}
	auth := Auth(cfg.AI.Auth)
	if auth == "" {
		return s.defaultAuth, nil
	}
	if _, ok := s.methods[auth]; !ok {
		return "", fmt.Errorf("provider %q does not support auth %q (supported: %s)", cfg.AI.Provider, auth, joinAuths(Auths(cfg.AI.Provider)))
	}
	return auth, nil
}

func joinAuths(auths []Auth) string {
	s := make([]string, len(auths))
	for i, a := range auths {
		s[i] = string(a)
	}
	return strings.Join(s, ", ")
}

// New builds the client for the configured provider and auth mode. For a
// ChatGPT plan without a chosen model it asks the plan for its default and
// records it in cfg.AI.Model.
func New(ctx context.Context, cfg *config.Config) (ai.TextGenerator, error) {
	auth, err := ResolveAuth(cfg)
	if err != nil {
		return nil, err
	}
	s := registry[cfg.AI.Provider]
	m := s.methods[auth]
	if m.needsKey && strings.TrimSpace(cfg.AI.APIKey) == "" {
		hint := "Set it with `reviewbot config set ai.api_key <key>` or the REVIEWBOT_AI_API_KEY environment variable."
		if _, ok := s.methods[Subscription]; ok {
			hint += " Or use your subscription: set ai.auth to subscription."
		}
		return nil, &ai.Error{
			Kind:    ai.ErrAuthRequired,
			Message: fmt.Sprintf("ai.api_key is required for provider %s with auth %s", cfg.AI.Provider, auth),
			Hint:    hint,
		}
	}
	if s.needsModel && strings.TrimSpace(chosenModel(cfg)) == "" {
		return nil, &ai.Error{
			Kind:    ai.ErrInvalidRequest,
			Message: fmt.Sprintf("ai.model is required for provider %s", cfg.AI.Provider),
			Hint:    "Choose a model available to your account and set it with `reviewbot config set ai.model <model>`, the REVIEWBOT_AI_MODEL environment variable, or --ai-model.",
		}
	}
	return m.build(ctx, cfg, auth)
}

// Notice is the line to show before requests, or "" for none. ChatGPT plan
// usage must say so, with a way to manage it.
func Notice(cfg *config.Config) string {
	auth, err := ResolveAuth(cfg)
	if err != nil {
		return ""
	}
	switch {
	case cfg.AI.Provider == ai.OpenAI.String() && auth == Subscription:
		return fmt.Sprintf("Using ChatGPT plan · %s · Manage usage: %s", cfg.AI.Model, chatgpt.UsageURL)
	case cfg.AI.Provider == ai.Cursor.String():
		model := chosenModel(cfg)
		if model == "" {
			model = "account default"
		}
		return fmt.Sprintf("Using Cursor via cursor-agent · %s", model)
	}
	return ""
}

// chosenModel is ai.model unless it is the built-in default, which belongs
// to OpenAI's API and means "not chosen" for a subscription.
func chosenModel(cfg *config.Config) string {
	if cfg.AI.Model == config.DefaultModel {
		return ""
	}
	return cfg.AI.Model
}

func openAIWithKey(_ context.Context, cfg *config.Config, _ Auth) (ai.TextGenerator, error) {
	return cfg.OpenAIConfig().New(cfg.ProxyConfig())
}

// planProxyConfig returns the proxy settings for OpenAI's own endpoints
// without custom API gateway headers.
func planProxyConfig(cfg *config.Config) *proxy.Config {
	proxyCfg := cfg.ProxyConfig()
	proxyCfg.Headers = nil
	return proxyCfg
}

// ChatGPTAuth is the sign-in kept in ReviewBot's config dir, using the
// configured proxy.
func ChatGPTAuth(cfg *config.Config) (*chatgpt.Client, error) {
	dir, err := config.DefaultDir()
	if err != nil {
		return nil, err
	}
	httpClient, err := planProxyConfig(cfg).New()
	if err != nil {
		return nil, err
	}
	return chatgpt.New(chatgpt.DefaultPath(dir), httpClient), nil
}

// PlanClient is a ChatGPT plan client for the configured model. ai.base_url
// is ignored: plan tokens only ever go to OpenAI.
func PlanClient(cfg *config.Config) (*openai.PlanClient, error) {
	auth, err := ChatGPTAuth(cfg)
	if err != nil {
		return nil, err
	}
	return (&openai.PlanConfig{BaseURL: planBaseURL, Model: chosenModel(cfg), Token: auth.Token}).New(planProxyConfig(cfg))
}

func openAIWithPlan(ctx context.Context, cfg *config.Config, _ Auth) (ai.TextGenerator, error) {
	client, err := PlanClient(cfg)
	if err != nil {
		return nil, err
	}
	if client.Model() == "" {
		if err := client.UseDefaultModel(ctx); err != nil {
			return nil, err
		}
		cfg.AI.Model = client.Model()
	}
	return client, nil
}

func cursorClient(_ context.Context, cfg *config.Config, auth Auth) (ai.TextGenerator, error) {
	cache, err := config.CacheDir()
	if err != nil {
		return nil, err
	}
	c := &cursor.Config{
		CLIPath: cfg.AI.CLIPath,
		Model:   chosenModel(cfg),
		WorkDir: filepath.Join(cache, "cursor-workdir"),
	}
	if auth == APIKey {
		c.APIKey = cfg.AI.APIKey
	}
	return c.New()
}
