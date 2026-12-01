package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		fmt.Fprintf(&b, "event: x\ndata: %s\n\n", e)
	}
	return b.String()
}

const (
	deltaHello = `{"type":"response.output_text.delta","delta":"Hello"}`
	deltaWorld = `{"type":"response.output_text.delta","delta":", world"}`
	completed  = `{"type":"response.completed","response":{"usage":{"input_tokens":12,"input_tokens_details":{"cached_tokens":4},"output_tokens":3,"output_tokens_details":{"reasoning_tokens":2},"total_tokens":15}}}`
)

func planServer(t *testing.T, status int, body string, check func(r *http.Request, payload map[string]any)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer plan-token", r.Header.Get("Authorization"))
		if r.URL.Path == "/responses" {
			var payload map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			if check != nil {
				check(r, payload)
			}
			w.Header().Set("Content-Type", "text/event-stream")
		}
		w.Header().Set("x-request-id", "req_123")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func planClient(t *testing.T, baseURL string) *PlanClient {
	t.Helper()
	c, err := (&PlanConfig{
		BaseURL: baseURL,
		Model:   "gpt-plan",
		Token:   func(context.Context) (string, error) { return "plan-token", nil },
	}).New(&proxy.Config{})
	require.NoError(t, err)
	return c
}

func TestPlanRequestShape(t *testing.T) {
	server := planServer(t, http.StatusOK, sse(deltaHello, completed), func(r *http.Request, payload map[string]any) {
		assert.Equal(t, "text/event-stream", r.Header.Get("Accept"))
		assert.Equal(t, "gpt-plan", payload["model"])
		assert.Equal(t, true, payload["stream"], "plan requests must stream")
		assert.Equal(t, false, payload["store"], "plan requests must not be stored")
		assert.Equal(t, instructions, payload["instructions"], "system text goes in instructions, not a system message")
		assert.Equal(t, []any{map[string]any{"role": "user", "content": "review this"}}, payload["input"])
		for _, unsupported := range []string{"temperature", "top_p", "max_output_tokens", "previous_response_id", "metadata"} {
			assert.NotContains(t, payload, unsupported)
		}
	})
	resp, err := planClient(t, server.URL).ChatCompletion(t.Context(), "review this")
	require.NoError(t, err)
	assert.Equal(t, "Hello", resp.Text)
}

func TestPlanStream(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantText  string
		wantUsage ai.TokenUsage
		wantKind  ai.ErrorKind
		wantMsg   string
	}{
		{
			name:     "completed",
			status:   http.StatusOK,
			body:     sse(`{"type":"response.created"}`, deltaHello, deltaWorld, completed),
			wantText: "Hello, world",
		},
		{
			name:     "multi-line data and CRLF",
			status:   http.StatusOK,
			body:     "data: {\"type\":\"response.output_text.delta\",\r\ndata: \"delta\":\"Hi\"}\r\n\r\n" + sse(completed),
			wantText: "Hi",
		},
		{
			name:     "ends without response.completed",
			status:   http.StatusOK,
			body:     sse(deltaHello),
			wantKind: ai.ErrTransient,
			wantMsg:  "ended before it completed",
		},
		{
			name:     "usage limit mid-stream",
			status:   http.StatusOK,
			body:     sse(deltaHello, `{"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit"}}}`),
			wantKind: ai.ErrQuotaExceeded,
			wantMsg:  "Usage limit reached",
		},
		{
			name:     "incomplete",
			status:   http.StatusOK,
			body:     sse(`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`),
			wantKind: ai.ErrFailed,
			wantMsg:  "content_filter",
		},
		{
			name:     "error event",
			status:   http.StatusOK,
			body:     sse(`{"type":"error","code":"subscription_sharing_usage_unavailable","message":"busy"}`),
			wantKind: ai.ErrTransient,
		},
		{
			name:     "usage limit before the stream",
			status:   http.StatusTooManyRequests,
			body:     `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit"}}`,
			wantKind: ai.ErrQuotaExceeded,
			wantMsg:  "chatgpt.com/settings/usage",
		},
		{
			name:     "not eligible",
			status:   http.StatusForbidden,
			body:     `{"error":{"code":"subscription_sharing_user_not_eligible","message":"no"}}`,
			wantKind: ai.ErrNotEligible,
		},
		{
			name:     "unsupported model",
			status:   http.StatusBadRequest,
			body:     `{"error":{"code":"subscription_sharing_unsupported_capability","message":"no","param":"model"}}`,
			wantKind: ai.ErrInvalidRequest,
			wantMsg:  "(model)",
		},
		{
			name:     "invalid user",
			status:   http.StatusUnauthorized,
			body:     `{"error":{"code":"subscription_sharing_invalid_user","message":"who"}}`,
			wantKind: ai.ErrAuthRequired,
		},
		{
			name:     "admission refusal",
			status:   http.StatusUnauthorized,
			body:     `{"detail":"Not authorized"}`,
			wantKind: ai.ErrAuthRequired,
		},
		{
			name:     "region refusal",
			status:   http.StatusForbidden,
			body:     `{"detail":"unsupported_country_region_territory"}`,
			wantKind: ai.ErrNotEligible,
			wantMsg:  "unsupported_country_region_territory",
		},
		{
			name:     "routing unavailable",
			status:   http.StatusServiceUnavailable,
			body:     `{"detail":"unavailable"}`,
			wantKind: ai.ErrTransient,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := planServer(t, tt.status, tt.body, nil)
			resp, err := planClient(t, server.URL).ChatCompletion(t.Context(), "x")
			if tt.wantKind != "" {
				require.Error(t, err)
				assert.Equal(t, tt.wantKind, ai.KindOf(err))
				assert.Contains(t, err.Error(), "req_123", "the request ID is kept")
				if tt.wantMsg != "" {
					assert.Contains(t, err.Error(), tt.wantMsg)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantText, resp.Text)
		})
	}
}

func TestPlanUsage(t *testing.T) {
	server := planServer(t, http.StatusOK, sse(deltaHello, completed), nil)
	resp, err := planClient(t, server.URL).ChatCompletion(t.Context(), "x")
	require.NoError(t, err)
	u := resp.TokenUsage
	assert.Equal(t, 12, u.PromptTokens)
	assert.Equal(t, 3, u.CompletionTokens)
	assert.Equal(t, 15, u.TotalTokens)
	require.NotNil(t, u.PromptTokensDetails)
	assert.Equal(t, 4, u.PromptTokensDetails.CachedTokens)
	require.NotNil(t, u.CompletionTokensDetails)
	assert.Equal(t, 2, u.CompletionTokensDetails.ReasoningTokens)
}

func TestPlanStreamHandler(t *testing.T) {
	server := planServer(t, http.StatusOK, sse(deltaHello, deltaWorld, completed), nil)
	c := planClient(t, server.URL)
	var chunks []string
	require.NoError(t, c.StreamChatCompletion(t.Context(), "x", func(s string) error {
		chunks = append(chunks, s)
		return nil
	}))
	assert.Equal(t, []string{"Hello", ", world"}, chunks)

	stop := errors.New("stop")
	err := c.StreamChatCompletion(t.Context(), "x", func(string) error { return stop })
	assert.ErrorIs(t, err, stop)
}

func TestPlanTokenError(t *testing.T) {
	want := &ai.Error{Kind: ai.ErrAuthRequired, Message: "Not signed in"}
	c, err := (&PlanConfig{BaseURL: "http://127.0.0.1:1", Token: func(context.Context) (string, error) { return "", want }}).New(&proxy.Config{})
	require.NoError(t, err)
	_, err = c.ChatCompletion(t.Context(), "x")
	assert.ErrorIs(t, err, want)
}

func TestPlanModels(t *testing.T) {
	server := planServer(t, http.StatusOK, `{"models":[
		{"slug":"hidden-model","display_name":"Hidden","visibility":"hide"},
		{"slug":"gpt-first","display_name":"First","visibility":"list"},
		{"slug":"gpt-second","display_name":"Second","visibility":"list"}]}`, nil)
	c := planClient(t, server.URL)
	models, err := c.Models(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []PlanModel{
		{Slug: "gpt-first", DisplayName: "First", Visibility: "list"},
		{Slug: "gpt-second", DisplayName: "Second", Visibility: "list"},
	}, models)
	require.NoError(t, c.UseDefaultModel(t.Context()))
	assert.Equal(t, "gpt-first", c.Model())

	empty := planServer(t, http.StatusOK, `{"models":[]}`, nil)
	assert.Equal(t, ai.ErrNotEligible, ai.KindOf(planClient(t, empty.URL).UseDefaultModel(t.Context())))
}
