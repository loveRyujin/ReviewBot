package openai

import (
	"encoding/json"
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

// chatServer answers /chat/completions with body and hands each decoded
// request payload to check.
func chatServer(t *testing.T, contentType, body string, check func(payload map[string]any)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/chat/completions", r.URL.Path)
		var payload map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		if check != nil {
			check(payload)
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("x-request-id", "req_chat")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func chatClient(t *testing.T, baseURL string) *Client {
	t.Helper()
	c, err := (&Config{BaseURL: baseURL, ApiKey: "sk-test", Model: "gpt-test"}).New(&proxy.Config{})
	require.NoError(t, err)
	return c
}

func chunks(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	return b.String() + "data: [DONE]\n\n"
}

func TestChatCompletionWithoutChoices(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "empty choices", body: `{"id":"x","choices":[],"usage":{"prompt_tokens":3,"total_tokens":3}}`},
		{name: "choices missing", body: `{"id":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := chatServer(t, "application/json", tt.body, nil)

			var (
				resp *ai.Response
				err  error
			)
			require.NotPanics(t, func() {
				resp, err = chatClient(t, server.URL).ChatCompletion(t.Context(), "hi")
			})
			require.Error(t, err)
			assert.Nil(t, resp)
			assert.Equal(t, ai.ErrFailed, ai.KindOf(err))
			assert.Contains(t, err.Error(), "no choices")
			assert.Contains(t, err.Error(), "req_chat")
		})
	}
}

func TestStreamChatCompletionSkipsChunksWithoutChoices(t *testing.T) {
	body := chunks(
		`{"id":"x","choices":[]}`,
		`{"id":"x","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
		`{"id":"x","choices":[{"index":0,"delta":{"content":", world"}}]}`,
		`{"id":"x","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
	)
	server := chatServer(t, "text/event-stream", body, nil)

	var got strings.Builder
	var err error
	require.NotPanics(t, func() {
		err = chatClient(t, server.URL).StreamChatCompletion(t.Context(), "hi", func(chunk string) error {
			got.WriteString(chunk)
			return nil
		})
	})
	require.NoError(t, err)
	assert.Equal(t, "Hello, world", got.String())
}

func TestChatRequestRoles(t *testing.T) {
	const okBody = `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}]}`
	tests := []struct {
		name        string
		contentType string
		body        string
		call        func(c *Client) error
	}{
		{
			name: "non-streaming", contentType: "application/json", body: okBody,
			call: func(c *Client) error {
				_, err := c.ChatCompletion(t.Context(), "review this")
				return err
			},
		},
		{
			name: "streaming", contentType: "text/event-stream",
			body: chunks(`{"id":"x","choices":[{"index":0,"delta":{"content":"ok"}}]}`),
			call: func(c *Client) error {
				return c.StreamChatCompletion(t.Context(), "review this", func(string) error { return nil })
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payloads := make(chan map[string]any, 1)
			server := chatServer(t, tt.contentType, tt.body, func(payload map[string]any) { payloads <- payload })

			require.NoError(t, tt.call(chatClient(t, server.URL)))
			messages, ok := (<-payloads)["messages"].([]any)
			require.True(t, ok)
			var roles []any
			for _, m := range messages {
				roles = append(roles, m.(map[string]any)["role"])
			}
			assert.Equal(t, []any{"system", "user"}, roles)
		})
	}
}

func TestChatCompletionCopiesPromptTokensDetails(t *testing.T) {
	const body = `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14,"prompt_tokens_details":{"cached_tokens":6}}}`
	server := chatServer(t, "application/json", body, nil)

	resp, err := chatClient(t, server.URL).ChatCompletion(t.Context(), "hi")
	require.NoError(t, err)
	require.NotNil(t, resp.TokenUsage.PromptTokensDetails)
	assert.Equal(t, 6, resp.TokenUsage.PromptTokensDetails.CachedTokens)
}
