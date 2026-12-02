package config

import (
	"github.com/loveRyujin/ReviewBot/git"
	"github.com/loveRyujin/ReviewBot/llm/anthropic"
	"github.com/loveRyujin/ReviewBot/llm/gemini"
	"github.com/loveRyujin/ReviewBot/llm/openai"
	"github.com/loveRyujin/ReviewBot/proxy"
)

// GitCommandConfig converts git settings into a git command configuration.
func (c *Config) GitCommandConfig() *git.Config {
	return &git.Config{
		DiffUnified:  c.Git.DiffUnified,
		ExcludedList: c.Git.ExcludedList,
		IsAmend:      c.Git.Amend,
	}
}

// OpenAIConfig returns the OpenAI configuration derived from settings.
func (c *Config) OpenAIConfig() *openai.Config {
	return &openai.Config{
		BaseURL:          c.AI.BaseURL,
		ApiKey:           c.AI.APIKey,
		Model:            c.AI.Model,
		MaxTokens:        c.AI.MaxTokens,
		Temperature:      c.AI.Temperature,
		TopP:             c.AI.TopP,
		PresencePenalty:  c.AI.PresencePenalty,
		FrequencyPenalty: c.AI.FrequencyPenalty,
	}
}

// DeepSeekConfig mirrors the OpenAI configuration for DeepSeek, defaulting
// to DeepSeek's endpoint and model. The built-in DefaultModel is OpenAI's and
// counts as unset.
func (c *Config) DeepSeekConfig() *openai.Config {
	baseURL := c.AI.BaseURL
	if baseURL == "" {
		baseURL = openai.DeepSeekAPI
	}
	model := c.AI.Model
	if model == "" || model == DefaultModel {
		model = openai.DeepSeekModel
	}
	return &openai.Config{
		BaseURL:          baseURL,
		ApiKey:           c.AI.APIKey,
		Model:            model,
		MaxTokens:        c.AI.MaxTokens,
		Temperature:      c.AI.Temperature,
		TopP:             c.AI.TopP,
		PresencePenalty:  c.AI.PresencePenalty,
		FrequencyPenalty: c.AI.FrequencyPenalty,
	}
}

// AnthropicConfig maps shared settings to the Messages API.
func (c *Config) AnthropicConfig() *anthropic.Config {
	return &anthropic.Config{
		BaseURL:   c.AI.BaseURL,
		APIKey:    c.AI.APIKey,
		Model:     c.AI.Model,
		MaxTokens: c.AI.MaxTokens,
	}
}

// GeminiConfig exposes Gemini-specific configuration values.
func (c *Config) GeminiConfig() *gemini.Config {
	return &gemini.Config{
		BaseURL:     c.AI.BaseURL,
		ApiKey:      c.AI.APIKey,
		Model:       c.AI.Model,
		MaxTokens:   c.AI.MaxTokens,
		Temperature: c.AI.Temperature,
		TopP:        c.AI.TopP,
	}
}

// ProxyConfig returns proxy settings for downstream clients.
func (c *Config) ProxyConfig() *proxy.Config {
	return &proxy.Config{
		ProxyURL:   c.Proxy.ProxyURL,
		SocksURL:   c.Proxy.SocksURL,
		Timeout:    c.Proxy.Timeout,
		Headers:    c.Proxy.Headers,
		SkipVerify: c.Proxy.SkipVerify,
	}
}
