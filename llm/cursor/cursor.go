// Package cursor uses a Cursor subscription through Cursor's own
// command-line agent, cursor-agent, run in its read-only "ask" mode.
//
// Cursor offers no public model API for subscriptions; its CLI is the
// supported way to use a plan outside the editor. The prompt goes in on
// stdin (when a prompt argument is also given, cursor-agent ignores stdin),
// and the answer comes back as JSON events on stdout.
package cursor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/sashabaranov/go-openai"
)

// Binary is the CLI looked up on PATH when no path is configured.
const Binary = "cursor-agent"

var _ ai.TextGenerator = (*Client)(nil)

// Config configures the CLI runs.
type Config struct {
	// CLIPath is cursor-agent's path; empty looks it up on PATH.
	CLIPath string
	// Model is passed as --model; empty uses the account's default.
	Model string
	// APIKey, when set, is given to the CLI as CURSOR_API_KEY in its
	// environment (never on the command line, where other users could see
	// it). Empty uses the CLI's own sign-in.
	APIKey string
	// WorkDir is the empty directory the CLI runs in, so it never reads the
	// repository. A fixed one avoids a new project entry in ~/.cursor for
	// every run.
	WorkDir string
}

// Client runs cursor-agent.
type Client struct {
	bin     string
	model   string
	apiKey  string
	workDir string
}

// New finds the CLI and prepares the working directory.
func (cfg *Config) New() (*Client, error) {
	bin, err := Find(cfg.CLIPath)
	if err != nil {
		return nil, err
	}
	if cfg.WorkDir == "" {
		return nil, errors.New("cursor: a working directory is required")
	}
	if err := os.MkdirAll(cfg.WorkDir, 0o700); err != nil {
		return nil, err
	}
	return &Client{bin: bin, model: cfg.Model, apiKey: cfg.APIKey, workDir: cfg.WorkDir}, nil
}

// Find resolves the CLI: the configured path, else cursor-agent on PATH.
func Find(path string) (string, error) {
	name := path
	if name == "" {
		name = Binary
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return "", &ai.Error{
			Kind:    ai.ErrNotInstalled,
			Message: fmt.Sprintf("Cannot find the Cursor CLI (%s)", name),
			Hint:    "Install the Cursor CLI and run `cursor-agent login`, or set ai.cli_path to its location.",
			Err:     err,
		}
	}
	return bin, nil
}

func (c *Client) args(format string) []string {
	args := []string{"-p", "--mode", "ask", "--trust", "--output-format", format}
	if format == "stream-json" {
		args = append(args, "--stream-partial-output")
	}
	if c.model != "" {
		args = append(args, "--model", c.model)
	}
	return args
}

// env is the CLI's environment: the key when one is configured, and
// otherwise no inherited key, so a subscription sign-in is what is used.
func (c *Client) env() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CURSOR_API_KEY=") {
			env = append(env, kv)
		}
	}
	if c.apiKey != "" {
		env = append(env, "CURSOR_API_KEY="+c.apiKey)
	}
	return env
}

func (c *Client) command(ctx context.Context, prompt string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Dir = c.workDir
	cmd.Env = c.env()
	cmd.Stdin = strings.NewReader(prompt)
	cmd.WaitDelay = 5 * time.Second
	killProcessGroup(cmd)
	return cmd
}

// event is one line of cursor-agent's JSON output.
type event struct {
	Type        string  `json:"type"`
	Subtype     string  `json:"subtype"`
	TimestampMs *int64  `json:"timestamp_ms"`
	ModelCallID *string `json:"model_call_id"`
	Message     struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
	Usage   struct {
		InputTokens      int `json:"inputTokens"`
		OutputTokens     int `json:"outputTokens"`
		CacheReadTokens  int `json:"cacheReadTokens"`
		CacheWriteTokens int `json:"cacheWriteTokens"`
		ReasoningTokens  int `json:"reasoningTokens"`
	} `json:"usage"`
}

func (e *event) text() string {
	var b strings.Builder
	for _, part := range e.Message.Content {
		if part.Type == "text" {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

// usage maps the result's counts; Cursor counts cache reads and writes
// apart from the uncached input.
func (e *event) usage() ai.TokenUsage {
	u := e.Usage
	prompt := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
	usage := ai.TokenUsage{PromptTokens: prompt, CompletionTokens: u.OutputTokens, TotalTokens: prompt + u.OutputTokens}
	if u.CacheReadTokens > 0 {
		usage.PromptTokensDetails = &openai.PromptTokensDetails{CachedTokens: u.CacheReadTokens}
	}
	if u.ReasoningTokens > 0 {
		usage.CompletionTokensDetails = &openai.CompletionTokensDetails{ReasoningTokens: u.ReasoningTokens}
	}
	return usage
}

// result checks the final event.
func (e *event) result() error {
	if e.IsError || (e.Subtype != "" && e.Subtype != "success") {
		msg := e.Result
		if msg == "" {
			msg = "cursor-agent reported an error (" + e.Subtype + ")"
		}
		return classify(msg, nil)
	}
	return nil
}

// ChatCompletion runs the CLI once and returns its final answer.
func (c *Client) ChatCompletion(ctx context.Context, text string) (*ai.Response, error) {
	cmd := c.command(ctx, text, c.args("json")...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res := lastResult(stdout.Bytes())
	if res == nil {
		return nil, failure(runErr, stderr.String())
	}
	if err := res.result(); err != nil {
		return nil, err
	}
	return &ai.Response{Text: res.Result, TokenUsage: res.usage()}, nil
}

func lastResult(out []byte) *event {
	var found *event
	for _, line := range bytes.Split(out, []byte("\n")) {
		var e event
		if json.Unmarshal(bytes.TrimSpace(line), &e) == nil && e.Type == "result" {
			found = &e
		}
	}
	return found
}

// StreamChatCompletion prints the answer as the CLI streams it.
func (c *Client) StreamChatCompletion(ctx context.Context, text string, handler ai.ChunkHandler) error {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := c.command(runCtx, text, c.args("stream-json")...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return failure(err, "")
	}
	color.Yellow("================Review Summary====================\n\n")
	res, streamErr := readStream(stdout, handler)
	if streamErr != nil {
		// Stop the CLI (its whole process group); its exit no longer matters.
		stop()
		_ = cmd.Wait()
		return streamErr
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if res == nil {
		return failure(waitErr, stderr.String())
	}
	if err := res.result(); err != nil {
		return err
	}
	color.Yellow("\n==================================================")
	color.Magenta(res.usage().String())
	return nil
}

// readStream passes text deltas on until the result event.
//
// With --stream-partial-output, cursor-agent sends three kinds of assistant
// events: deltas (with timestamp_ms), a summary of the text so far just
// before a tool call (with timestamp_ms and model_call_id), and a summary
// of the last text segment at the end (without timestamp_ms). Only the
// deltas are new text; in recorded streams they add up exactly to the
// result event's text.
func readStream(r io.Reader, handler ai.ChunkHandler) (*event, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		var e event
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			continue
		}
		switch e.Type {
		case "assistant":
			if !e.isDelta() {
				continue
			}
			if text := e.text(); text != "" {
				if err := handler(text); err != nil {
					return nil, err
				}
			}
		case "result":
			return &e, nil
		}
	}
	return nil, scanner.Err()
}

func (e *event) isDelta() bool {
	return e.TimestampMs != nil && e.ModelCallID == nil
}

// failure explains a run that produced no result.
func failure(runErr error, stderr string) error {
	if errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist) {
		return &ai.Error{Kind: ai.ErrNotInstalled, Message: "Cannot run the Cursor CLI", Hint: "Install it or set ai.cli_path.", Err: runErr}
	}
	msg := strings.TrimSpace(stripANSI(stderr))
	if msg == "" {
		if runErr == nil {
			return &ai.Error{Kind: ai.ErrFailed, Message: "cursor-agent ended without a result"}
		}
		msg = "cursor-agent failed: " + runErr.Error()
	}
	return classify(msg, runErr)
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// classify turns cursor-agent's messages into error kinds. The CLI has no
// error codes, so this matches the wording it uses.
func classify(msg string, cause error) error {
	low := strings.ToLower(msg)
	short := msg
	if runes := []rune(short); len(runes) > 600 {
		short = string(runes[:600]) + "..."
	}
	mk := func(kind ai.ErrorKind, message, hint string) error {
		return &ai.Error{Kind: kind, Message: message, Hint: hint, Err: cause}
	}
	switch {
	case strings.Contains(low, "authentication required"), strings.Contains(low, "agent login"), strings.Contains(low, "not logged in"):
		return mk(ai.ErrAuthRequired, "Not signed in to Cursor",
			"Run `reviewbot auth login cursor` (or `cursor-agent login`), or set ai.auth to api_key with a Cursor API key.")
	case strings.Contains(low, "api key is invalid"), strings.Contains(low, "invalid api key"):
		return mk(ai.ErrAuthRequired, "Cursor rejected the API key", "Check ai.api_key, or set ai.auth to subscription to use the cursor-agent sign-in.")
	case strings.Contains(low, "cannot use this model"):
		first, _, _ := strings.Cut(short, ". Available models")
		return mk(ai.ErrInvalidRequest, first, "Run `reviewbot auth status cursor` to list the models your account offers.")
	case strings.Contains(low, "usage limit"), strings.Contains(low, "quota"):
		return mk(ai.ErrQuotaExceeded, short, "Review your usage in the Cursor dashboard.")
	case strings.Contains(low, "headless"):
		return mk(ai.ErrNotEligible, short, "Your team admin may have disabled the Cursor CLI's non-interactive mode.")
	}
	return mk(ai.ErrFailed, short, "")
}

// Login runs the CLI's own sign-in in the user's terminal.
func Login(ctx context.Context, bin string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, bin, "login")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

// Run runs a CLI subcommand (status, models) and returns its output.
func Run(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(stripANSI(string(out)))
	if err != nil {
		return text, classify(text, err)
	}
	return text, nil
}
