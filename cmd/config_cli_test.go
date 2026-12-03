package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/stretchr/testify/require"
)

// Run each invocation in a fresh process, just like the installed CLI.
func TestCLIProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i == -1 {
		return
	}
	rootCmd.SetArgs(os.Args[i+1:])
	Execute()
}

func runCLI(t *testing.T, dir string, input string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	process.Dir = dir
	process.Stdin = strings.NewReader(input)
	output, err := process.CombinedOutput()
	require.NoError(t, err, "%s", output)
	return string(output)
}

func TestCLIConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	setConfigEnv(t, dir)
	path := filepath.Join(dir, "selected.yaml")
	const other = "git:\n  exclude_list: [vendor, dist]\ncustom:\n  Keep.Me: {}\n"
	const initial = "AI:\n  Model: file-model\n  api_key: file-secret\n"
	require.NoError(t, os.WriteFile(path, []byte(initial+other), 0o600))
	const fallback = "ai:\n  model: fallback-model\n"
	defaultPath := filepath.Join(dir, "reviewbot.yaml")
	require.NoError(t, os.WriteFile(defaultPath, []byte(fallback), 0o600))
	t.Setenv("REVIEWBOT_AI_API_KEY", "")
	t.Setenv("REVIEWBOT_AI_MODEL", "")
	list := runCLI(t, dir, "", "--config", path, "config", "list")
	require.Contains(t, list, "file-model")
	require.Regexp(t, `(?m)^ai\.api_key\s+\*+\s`, list)
	require.NotContains(t, list, "file-secret")
	t.Setenv("REVIEWBOT_AI_API_KEY", "environment-secret")
	t.Setenv("REVIEWBOT_AI_MODEL", "environment-model")
	list = runCLI(t, dir, "", "--config", path, "config", "list")
	require.Contains(t, list, "environment-model")
	require.NotContains(t, list, "file-model")
	require.NotContains(t, list, "file-secret")
	require.NotContains(t, list, "environment-secret")
	runCLI(t, dir, "", "--config", path, "config", "set", "ai.model", "new-model")
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.YAMLEq(t, strings.Replace(initial, "file-model", "new-model", 1)+other, string(saved))
	savedDefault, err := os.ReadFile(defaultPath)
	require.NoError(t, err)
	require.Equal(t, fallback, string(savedDefault))
	t.Setenv("REVIEWBOT_AI_MODEL", "")
	require.Contains(t, runCLI(t, dir, "", "--config", path, "config", "list"), "new-model")
}

func TestCLIConfigSetFirstAPIKey(t *testing.T) {
	dir := t.TempDir()
	setConfigEnv(t, dir)
	t.Setenv("REVIEWBOT_AI_API_KEY", "")
	path := filepath.Join(dir, "settings", "first.yaml")
	output := runCLI(t, dir, "", "--config", path, "config", "set", "ai.api_key", "first-fake-key")
	require.NotContains(t, output, "first-fake-key")
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.YAMLEq(t, "ai:\n  api_key: first-fake-key\n", string(saved))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	list := runCLI(t, dir, "", "--config", path, "config", "list")
	require.Regexp(t, `(?m)^ai\.api_key\s+\*+\s`, list)
	require.NotContains(t, list, "first-fake-key")
}

func TestCLIConfigSetHeaders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.yaml")
	require.NoError(t, os.WriteFile(path, []byte("ai:\n  api_key: fake-key\n"), 0o600))
	runCLI(t, dir, "", "--config", path, "config", "set", "proxy.headers", "Authorization=Bearer a,b, X-Trace=1")
	runCLI(t, dir, "", "--config", path, "config", "set", "git.exclude_list", "vendor,dist")

	cfg, err := config.Load(config.LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT_SET_TEST"})
	require.NoError(t, err)
	require.Equal(t, []string{"Authorization=Bearer a,b", "X-Trace=1"}, cfg.Proxy.Headers)
	require.Equal(t, []string{"vendor", "dist"}, cfg.Git.ExcludedList)
}

func TestCLIConfigSetRejectsInvalidValuesWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.yaml")
	const initial = "ai:\n  provider: openai\n  temperature: 0.5\n"
	require.NoError(t, os.WriteFile(path, []byte(initial), 0o600))

	for _, tc := range []struct {
		key, val, wantErr string
	}{
		{"ai.temperature", "abc", "invalid number"},
		{"ai.temperature", "NaN", "invalid number"},
		{"ai.temperature", "Inf", "invalid number"},
		{"ai.temperature", "-Inf", "invalid number"},
		{"ai.top_p", "NaN", "invalid number"},
		{"ai.presence_penalty", "Inf", "invalid number"},
		{"ai.frequency_penalty", "-Inf", "invalid number"},
		{"ai.temperature", "2.5", "temperature must be between 0 and 1"},
		{"git.lang", "fr", "invalid language"},
		{"runtime.review.output_lang", "fr", "invalid language"},
		{"runtime.commit.output_lang", "fr", "invalid language"},
		{"ai.provider", "nonexistent", "unsupported provider"},
		{"runtime.review.stream", "maybe", "invalid boolean"},
		{"proxy.timeout", "forever", "invalid duration"},
		{"proxy.proxy_url", "http://user:S3CRETX@bad host:8080", "proxy_url invalid"},
		{"proxy.proxy_url", "http://user:S3CRETX/Y@proxy.example:8080", "proxy_url invalid"},
		{"proxy.proxy_url", "http://user:S3CRETX?Y@proxy.example:8080", "proxy_url invalid"},
		{"proxy.socks_url", "socks5://user:S3CRETX@bad host:1080", "socks_url invalid"},
		{"proxy.socks_url", "socks5://user:S3CRETX/Y@proxy.example:1080", "socks_url invalid"},
		{"proxy.socks_url", "socks5://user:S3CRETX?Y@proxy.example:1080", "socks_url invalid"},
		{"proxy.socks_url", "https://proxy.example:1080", "unsupported scheme"},
	} {
		out, ok := runCLIResult(t, dir, "--config", path, "config", "set", "--", tc.key, tc.val)
		require.False(t, ok, "expected error for %s=%s, got output: %s", tc.key, tc.val, out)
		require.Contains(t, out, tc.wantErr)
		require.NotContains(t, out, "S3CRETX", "proxy credentials must never appear in CLI error output")
	}

	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, initial, string(saved), "invalid config set must not corrupt the file")
}

func TestCLIConfigSetRepairsLegacyMultipleErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.yaml")
	require.NoError(t, os.WriteFile(path, []byte("ai:\n  temperature: 5\ngit:\n  lang: fr\n"), 0o600))

	// Invalid edits are still rejected even on a legacy broken file.
	out, ok := runCLIResult(t, dir, "--config", path, "config", "set", "ai.temperature", "9")
	require.False(t, ok, out)
	require.Contains(t, out, "temperature must be between 0 and 1")

	// Repair one invalid key at a time without deadlocking on the other.
	runCLI(t, dir, "", "--config", path, "config", "set", "ai.temperature", "0.7")
	runCLI(t, dir, "", "--config", path, "config", "set", "git.lang", "en")

	cfg, err := config.Load(config.LoadOptions{ExplicitPath: path, EnvPrefix: "REVIEWBOT_REPAIR_TEST"})
	require.NoError(t, err)
	require.Equal(t, float32(0.7), cfg.AI.Temperature)
	require.Equal(t, "en", cfg.Git.Lang)
}

func TestCLIOutputLangOverridesInvalidRuntimeLang(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer server.Close()

	dir := t.TempDir()
	t.Setenv("REVIEWBOT_AI_BASE_URL", server.URL)
	t.Setenv("REVIEWBOT_AI_API_KEY", "test-key")

	// Review with invalid runtime.review.output_lang in file.
	reviewCfg := filepath.Join(dir, "review.yaml")
	require.NoError(t, os.WriteFile(reviewCfg, []byte("runtime:\n  review:\n    mode: external\n    diff_file: patch.txt\n    output_lang: fr\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "patch.txt"), []byte("fixture diff"), 0o600))

	out, ok := runCLIResult(t, dir, "-c", reviewCfg, "review")
	require.False(t, ok, out)
	require.Contains(t, out, "invalid language: fr")

	require.Contains(t, runCLI(t, dir, "", "-c", reviewCfg, "review", "--output_lang=en"), "ok")

	// Commit with invalid runtime.commit.output_lang in file.
	commitCfg := filepath.Join(dir, "commit.yaml")
	require.NoError(t, os.WriteFile(commitCfg, []byte("runtime:\n  commit:\n    preview: false\n    output_lang: fr\n"), 0o600))

	gitCmd := func(args ...string) {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = dir
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
	gitCmd("init")
	gitCmd("config", "user.name", "Tester")
	gitCmd("config", "user.email", "test@example.org")
	gitCmd("config", "commit.gpgsign", "false")
	gitCmd("add", "patch.txt")

	out, ok = runCLIResult(t, dir, "-c", commitCfg, "commit")
	require.False(t, ok, out)
	require.Contains(t, out, "invalid language: fr")

	require.Contains(t, runCLI(t, dir, "", "-c", commitCfg, "commit", "--output_lang=en"), "Commit Summary")

	// Cross-command isolation: invalid commit output_lang must not break review, and vice versa.
	crossReviewCfg := filepath.Join(dir, "cross_review.yaml")
	require.NoError(t, os.WriteFile(crossReviewCfg, []byte("runtime:\n  review:\n    mode: external\n    diff_file: patch.txt\n  commit:\n    output_lang: fr\n"), 0o600))
	require.Contains(t, runCLI(t, dir, "", "-c", crossReviewCfg, "review", "--output_lang=en"), "ok")
	require.Contains(t, runCLI(t, dir, "", "-c", crossReviewCfg, "review"), "ok")

	crossCommitCfg := filepath.Join(dir, "cross_commit.yaml")
	require.NoError(t, os.WriteFile(crossCommitCfg, []byte("runtime:\n  review:\n    output_lang: fr\n  commit:\n    preview: false\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "patch.txt"), []byte("fixture diff 2"), 0o600))
	gitCmd("add", "patch.txt")
	require.Contains(t, runCLI(t, dir, "", "-c", crossCommitCfg, "commit", "--output_lang=en"), "Commit Summary")
}

func TestCLIExplicitEmptyFlagClearsConfiguredValues(t *testing.T) {
	var seenPrompts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.Messages) > 0 {
			seenPrompts = append(seenPrompts, req.Messages[len(req.Messages)-1].Content)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer server.Close()

	dir := t.TempDir()
	t.Setenv("REVIEWBOT_AI_BASE_URL", server.URL)
	t.Setenv("REVIEWBOT_AI_API_KEY", "test-key")

	cfgPath := filepath.Join(dir, "review.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("runtime:\n  review:\n    mode: external\n    diff_file: missing.patch\n    output_lang: zh-cn\n"), 0o600))

	// Explicit --diff_file= clears missing.patch and reads stdin;
	// explicit --output_lang= clears zh-cn and skips translation (single request).
	out := runCLI(t, dir, "diff --git a/x b/x\n", "-c", cfgPath, "review", "--diff_file=", "--output_lang=")
	require.Contains(t, out, "ok")
	require.Len(t, seenPrompts, 1, "explicit --output_lang= must fall back to English without a translation call")
	require.Contains(t, seenPrompts[0], "diff --git a/x b/x")
}

func TestCLIVersionSkipsWelcomeBanner(t *testing.T) {
	dir := t.TempDir()
	out := runCLI(t, dir, "", "--version")
	require.Contains(t, out, "version:")
	require.NotContains(t, out, "Welcome to ReviewBot")
}

func TestCLIRuntimeSettings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Stream {
			if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "fixture diff") {
				t.Error("configured diff file missing from review prompt")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"stream 90% done\"}}]}\n\ndata: {\"choices\":[],\"usage\":{\"total_tokens\":3}}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"fixture response"}}]}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	t.Setenv("REVIEWBOT_AI_BASE_URL", server.URL)
	t.Setenv("REVIEWBOT_AI_API_KEY", "test-key")
	path := filepath.Join(dir, "reviewbot.yaml")
	require.NoError(t, os.WriteFile(path, []byte("runtime:\n  review:\n    mode: external\n    diff_file: patch.txt\n    stream: true\n  commit:\n    preview: true\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "patch.txt"), []byte("fixture diff"), 0o600))
	require.Contains(t, runCLI(t, dir, "", "-c", path, "review"), "stream 90% done")
	require.Contains(t, runCLI(t, dir, "", "-c", path, "review", "--stream=false"), "fixture response")

	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = dir
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return string(bytes.TrimSpace(output))
	}
	git("init")
	git("config", "user.name", "Tester")
	git("config", "user.email", "test@example.org")
	git("config", "commit.gpgsign", "false")
	git("commit", "--allow-empty", "-m", "initial")
	before := git("rev-parse", "HEAD")
	git("add", "patch.txt")
	runCLI(t, dir, "n\r", "-c", path, "commit")
	require.Equal(t, before, git("rev-parse", "HEAD"))
	// No answer at all (stdin empty, not a terminal) must not confirm.
	out, ok := runCLIResult(t, dir, "-c", path, "commit")
	require.False(t, ok, out)
	require.Contains(t, out, "--preview=false")
	require.Equal(t, before, git("rev-parse", "HEAD"))
	runCLI(t, dir, "", "-c", path, "commit", "--preview=false")
	require.NotEqual(t, before, git("rev-parse", "HEAD"))
}
