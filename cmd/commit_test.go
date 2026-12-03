package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/loveRyujin/ReviewBot/prompt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTranslator answers every completion with a fixed reply and records
// the prompts it was sent.
type fakeTranslator struct {
	reply   string
	prompts []string
}

func (f *fakeTranslator) ChatCompletion(_ context.Context, text string) (*ai.Response, error) {
	f.prompts = append(f.prompts, text)
	return &ai.Response{Text: f.reply}, nil
}

func (f *fakeTranslator) StreamChatCompletion(context.Context, string, ai.ChunkHandler) error {
	return errors.New("unexpected streaming call")
}

func TestComposeCommitMessage(t *testing.T) {
	const (
		prefix  = "feat(cli)"
		title   = "Add login command"
		summary = "- Add a login command\n- Store the token"
	)
	tests := []struct {
		name      string
		lang      string
		reply     string
		want      string
		wantCalls int
	}{
		{
			name:      "English is not translated",
			lang:      prompt.DefaultLanguage,
			want:      "feat(cli): Add login command\n\n- Add a login command\n- Store the token\n",
			wantCalls: 0,
		},
		{
			name:      "translation keeps the prefix",
			lang:      "Simplified Chinese",
			reply:     "添加登录命令\n\n- 添加登录命令\n- 保存令牌",
			want:      "feat(cli): 添加登录命令\n\n- 添加登录命令\n- 保存令牌\n",
			wantCalls: 1,
		},
		{
			name:      "translation that drops the blank line",
			lang:      "Japanese",
			reply:     "  ログインコマンドを追加\n- ログインコマンドを追加\n- トークンを保存\n",
			want:      "feat(cli): ログインコマンドを追加\n\n- ログインコマンドを追加\n- トークンを保存\n",
			wantCalls: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeTranslator{reply: tt.reply}

			got, err := composeCommitMessage(t.Context(), client, prefix, title, summary, tt.lang)
			require.NoError(t, err)

			assert.Equal(t, tt.want, got)
			require.Len(t, client.prompts, tt.wantCalls)
			for _, sent := range client.prompts {
				assert.NotContains(t, sent, prefix, "the prefix must not be sent for translation")
				assert.Contains(t, sent, title)
				assert.Contains(t, sent, summary)
			}
		})
	}
}

func TestTranslateContentNamesWhatItTranslates(t *testing.T) {
	var out bytes.Buffer
	previous := color.Output
	color.Output = &out
	t.Cleanup(func() { color.Output = previous })

	client := &fakeTranslator{reply: "已翻译"}
	got, err := translateContent(t.Context(), client, "text", "Simplified Chinese", "commit message")
	require.NoError(t, err)
	assert.Equal(t, "已翻译", got)
	assert.Contains(t, out.String(), "Translating the commit message to Simplified Chinese")
	assert.NotContains(t, out.String(), "review summary")
}

func TestSanitizeCommitPrefix(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "feat", want: "feat"},
		{in: "  fix(cli): \n", want: "fix(cli)"},
		{in: "`refactor`:", want: "refactor"},
		{in: `"docs"`, want: "docs"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, sanitizeCommitPrefix(tt.in))
	}
}

func TestDisplayCommitModel(t *testing.T) {
	cfg := config.NewDefault()
	assert.Equal(t, config.DefaultModel, displayCommitModel(cfg))

	cfg.AI.Provider = ai.DeepSeek.String()
	assert.Equal(t, "deepseek-chat", displayCommitModel(cfg))

	cfg.AI.Provider = ai.Cursor.String()
	assert.Equal(t, "account default", displayCommitModel(cfg))

	cfg.AI.Model = "composer-2.5"
	assert.Equal(t, "composer-2.5", displayCommitModel(cfg))
}

func TestCommitCommandFlagsAndDescription(t *testing.T) {
	assert.NotNil(t, commitCmd.PersistentFlags().Lookup("max_input_size"))
	assert.Equal(t, "Automatically generate commit message", commitCmd.Short)
}
