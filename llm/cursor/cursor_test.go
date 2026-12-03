package cursor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The test binary doubles as a fake cursor-agent: with
// REVIEWBOT_FAKE_CURSOR set it replays output recorded from the real CLI
// (2026.11.17) and exits.
func TestMain(m *testing.M) {
	if mode := os.Getenv("REVIEWBOT_FAKE_CURSOR"); mode != "" {
		os.Exit(fakeCursor(mode))
	}
	os.Exit(m.Run())
}

type invocation struct {
	Args   []string `json:"args"`
	Stdin  string   `json:"stdin"`
	Dir    string   `json:"dir"`
	APIKey string   `json:"api_key"`
	HasKey bool     `json:"has_key"`
}

const usageJSON = `{"inputTokens":120,"outputTokens":30,"cacheReadTokens":1000,"cacheWriteTokens":5,"reasoningTokens":7}`

func fakeCursor(mode string) int {
	stdin, _ := io.ReadAll(os.Stdin)
	dir, _ := os.Getwd()
	key, hasKey := os.LookupEnv("CURSOR_API_KEY")
	if path := os.Getenv("REVIEWBOT_FAKE_CURSOR_RECORD"); path != "" {
		data, _ := json.Marshal(invocation{Args: os.Args[1:], Stdin: string(stdin), Dir: dir, APIKey: key, HasKey: hasKey})
		_ = os.WriteFile(path, data, 0o600)
	}
	out := func(lines ...string) {
		for _, l := range lines {
			fmt.Println(l)
		}
	}
	delta := func(text string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"session_id":"s","timestamp_ms":1796131842545}`, text)
	}
	summary := func(text string) string {
		// Sent just before a tool call: the text so far, again.
		return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"session_id":"s","model_call_id":"m-0","timestamp_ms":1796133250099}`, text)
	}
	whole := func(text string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"session_id":"s"}`, text)
	}
	result := func(text string) string {
		return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%q,"session_id":"s","usage":%s}`, text, usageJSON)
	}
	switch mode {
	case "json":
		out(result("Looks good"))
	case "stream":
		out(`{"type":"system","subtype":"init","apiKeySource":"login","model":"Composer 2.5"}`,
			`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"x"}]}}`,
			`{"type":"thinking","subtype":"delta","text":"Let me look"}`,
			`{"type":"thinking","subtype":"completed"}`,
			delta("Looks"), delta(" good"), whole("Looks good"), result("Looks good"))
	case "repeat":
		// A delta equal to the text so far is still a delta.
		out(delta("1"), delta("1"), whole("11"), result("11"))
	case "segments":
		// Recorded shape (2026.11.17): a preamble, its summary with a
		// model_call_id, read-only tool calls, then the review and its
		// summary without a timestamp.
		out(`{"type":"thinking","subtype":"delta","text":"plan"}`,
			delta("Checking"), delta(" the workspace.\n"),
			summary("Checking the workspace.\n"),
			`{"type":"tool_call","subtype":"started","call_id":"c1","tool_call":{}}`,
			`{"type":"tool_call","subtype":"completed","call_id":"c1","tool_call":{}}`,
			`{"type":"thinking","subtype":"delta","text":"more"}`,
			delta("## Review"), delta("\nLooks good"), whole("## Review\nLooks good"),
			result("Checking the workspace.\n## Review\nLooks good"))
	case "auth":
		fmt.Fprintln(os.Stderr, "Error: Authentication required. Please run 'agent login' first, or set CURSOR_API_KEY environment variable.")
		return 1
	case "bad-key":
		fmt.Fprintln(os.Stderr, "\x1b[33m⚠ Warning: The provided API key is invalid.\x1b[0m\nThe API key was loaded from the CURSOR_API_KEY environment variable.")
		return 1
	case "bad-model":
		fmt.Fprintln(os.Stderr, "Cannot use this model: no-such-model. Available models: auto, composer-2.5")
		return 1
	case "limit":
		out(`{"type":"result","subtype":"error","is_error":true,"result":"Your team has reached its usage limit","session_id":"s"}`)
	case "headless":
		fmt.Fprintln(os.Stderr, "Headless mode is disabled for your team.")
		return 1
	case "silent":
		return 0
	case "hang":
		time.Sleep(30 * time.Second)
	}
	return 0
}

func fakeClient(t *testing.T, mode, model, apiKey string) (*Client, string) {
	t.Helper()
	record := filepath.Join(t.TempDir(), "invocation.json")
	t.Setenv("REVIEWBOT_FAKE_CURSOR", mode)
	t.Setenv("REVIEWBOT_FAKE_CURSOR_RECORD", record)
	// Under -race the fake (this test binary) would otherwise sleep 1s at exit.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	c, err := (&Config{CLIPath: os.Args[0], Model: model, APIKey: apiKey, WorkDir: filepath.Join(t.TempDir(), "work")}).New()
	require.NoError(t, err)
	return c, record
}

func recorded(t *testing.T, path string) invocation {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var inv invocation
	require.NoError(t, json.Unmarshal(data, &inv))
	return inv
}

func TestChatCompletion(t *testing.T) {
	c, record := fakeClient(t, "json", "composer-2.5", "")
	t.Setenv("CURSOR_API_KEY", "inherited-key")
	resp, err := c.ChatCompletion(t.Context(), "review this diff")
	require.NoError(t, err)
	assert.Equal(t, "Looks good", resp.Text)
	assert.Equal(t, 1125, resp.TokenUsage.PromptTokens)
	assert.Equal(t, 30, resp.TokenUsage.CompletionTokens)
	assert.Equal(t, 1155, resp.TokenUsage.TotalTokens)
	assert.Equal(t, 1000, resp.TokenUsage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 7, resp.TokenUsage.CompletionTokensDetails.ReasoningTokens)

	inv := recorded(t, record)
	assert.Equal(t, []string{"-p", "--mode", "ask", "--trust", "--output-format", "json", "--model", "composer-2.5"}, inv.Args)
	assert.Equal(t, "review this diff", inv.Stdin, "the prompt goes in on stdin, never as an argument")
	assert.Equal(t, resolve(t, c.workDir), resolve(t, inv.Dir), "the CLI runs in its own empty directory")
	assert.False(t, inv.HasKey, "a subscription run must not inherit CURSOR_API_KEY")
}

func resolve(t *testing.T, dir string) string {
	t.Helper()
	// macOS temp dirs are reached through a symlink (/var -> /private/var).
	got, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	return got
}

func TestAPIKeyGoesInTheEnvironment(t *testing.T) {
	c, record := fakeClient(t, "json", "", "cursor-secret")
	_, err := c.ChatCompletion(t.Context(), "x")
	require.NoError(t, err)
	inv := recorded(t, record)
	assert.Equal(t, "cursor-secret", inv.APIKey)
	assert.NotContains(t, strings.Join(inv.Args, " "), "cursor-secret")
	assert.NotContains(t, inv.Args, "--model", "no model configured uses the account default")
}

func TestStreamChatCompletion(t *testing.T) {
	tests := []struct {
		mode   string
		chunks []string
	}{
		{mode: "stream", chunks: []string{"Looks", " good"}},
		{mode: "repeat", chunks: []string{"1", "1"}},
		{mode: "segments", chunks: []string{"Checking", " the workspace.\n", "## Review", "\nLooks good"}},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			c, record := fakeClient(t, tt.mode, "", "")
			var chunks []string
			err := c.StreamChatCompletion(t.Context(), "x", func(s string) error {
				chunks = append(chunks, s)
				return nil
			})
			require.NoError(t, err)
			assert.Equal(t, tt.chunks, chunks, "deltas pass through once; the final whole text is not repeated")
			assert.Contains(t, recorded(t, record).Args, "--stream-partial-output")
		})
	}
}

func TestStreamHandlerError(t *testing.T) {
	c, _ := fakeClient(t, "stream", "", "")
	stop := errors.New("stop")
	err := c.StreamChatCompletion(t.Context(), "x", func(string) error { return stop })
	assert.ErrorIs(t, err, stop)
}

func TestFailures(t *testing.T) {
	tests := []struct {
		mode     string
		wantKind ai.ErrorKind
		wantMsg  string
	}{
		{mode: "auth", wantKind: ai.ErrAuthRequired, wantMsg: "reviewbot auth login cursor"},
		{mode: "bad-key", wantKind: ai.ErrAuthRequired, wantMsg: "rejected the API key"},
		{mode: "bad-model", wantKind: ai.ErrInvalidRequest, wantMsg: "Cannot use this model: no-such-model"},
		{mode: "limit", wantKind: ai.ErrQuotaExceeded, wantMsg: "usage limit"},
		{mode: "headless", wantKind: ai.ErrNotEligible, wantMsg: "team admin"},
		{mode: "silent", wantKind: ai.ErrFailed, wantMsg: "without a result"},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			for name, run := range map[string]func(*Client) error{
				"json": func(c *Client) error {
					_, err := c.ChatCompletion(t.Context(), "x")
					return err
				},
				"stream": func(c *Client) error {
					return c.StreamChatCompletion(t.Context(), "x", func(string) error { return nil })
				},
			} {
				c, _ := fakeClient(t, tt.mode, "", "")
				err := run(c)
				require.Error(t, err, name)
				assert.Equal(t, tt.wantKind, ai.KindOf(err), name)
				assert.Contains(t, err.Error(), tt.wantMsg, name)
				assert.NotContains(t, err.Error(), "\x1b[", "terminal colors are stripped")
			}
		})
	}
}

func TestCancel(t *testing.T) {
	c, _ := fakeClient(t, "hang", "", "")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.ChatCompletion(ctx, "x")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 10*time.Second)
}

func TestNotInstalled(t *testing.T) {
	_, err := (&Config{CLIPath: filepath.Join(t.TempDir(), "missing-cursor-agent"), WorkDir: t.TempDir()}).New()
	assert.Equal(t, ai.ErrNotInstalled, ai.KindOf(err))
	assert.Contains(t, err.Error(), "ai.cli_path")
}

// TestRecordedStream replays a real cursor-agent 2026.11.17 stream (thinking
// events and tool payloads removed) in which the model wrote a preamble,
// made a tool call, then wrote the review. The deltas must add up exactly to
// the CLI's own result text: no summary event may be printed twice.
func TestRecordedStream(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "stream_with_tool_call.jsonl"))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	var got strings.Builder
	res, err := readStream(f, func(s string) error {
		got.WriteString(s)
		return nil
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NoError(t, res.result())
	assert.Equal(t, res.Result, got.String())
	assert.Equal(t, 1, strings.Count(got.String(), "查看工作区中是否存在完整文件以获取更多上下文。"))
}

func TestClassifyTruncatesUTF8Safely(t *testing.T) {
	// Prefix with a single ASCII byte so byte 600 falls inside a 3-byte rune
	// (1 + 199*3 = 598, leaving 2 bytes of the 200th rune under byte slicing).
	longChinese := "a" + strings.Repeat("错", 700)
	err := classify(longChinese, nil)
	require.Error(t, err)
	assert.True(t, utf8.ValidString(err.Error()), "truncated error must stay valid UTF-8")
	assert.Equal(t, "a"+strings.Repeat("错", 599)+"...", err.Error())
}
