package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeepSeekConfigDefaults(t *testing.T) {
	tests := []struct {
		name      string
		baseURL   string
		model     string
		wantURL   string
		wantModel string
	}{
		{
			name:      "built-in defaults",
			model:     DefaultModel,
			wantURL:   "https://api.deepseek.com",
			wantModel: "deepseek-chat",
		},
		{
			name:      "empty model",
			wantURL:   "https://api.deepseek.com",
			wantModel: "deepseek-chat",
		},
		{
			name:      "explicit base_url and model",
			baseURL:   "https://gateway.example.com/v1",
			model:     "deepseek-reasoner",
			wantURL:   "https://gateway.example.com/v1",
			wantModel: "deepseek-reasoner",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := NewDefault()
			cfg.AI.Provider = "deepseek"
			cfg.AI.APIKey = "sk-test"
			cfg.AI.BaseURL = tt.baseURL
			cfg.AI.Model = tt.model

			got := cfg.DeepSeekConfig()

			assert.Equal(t, tt.wantURL, got.BaseURL)
			assert.Equal(t, tt.wantModel, got.Model)
			assert.Equal(t, "sk-test", got.ApiKey)
		})
	}
}
