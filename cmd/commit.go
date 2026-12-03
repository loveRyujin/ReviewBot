package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/git"
	"github.com/loveRyujin/ReviewBot/llm/openai"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/loveRyujin/ReviewBot/prompt"
	"github.com/spf13/cobra"
)

var (
	preview          bool
	diffUnifiedLines int
	excludedList     []string
	amend            bool
	autoStage        bool
)

func init() {
	commitCmd.PersistentFlags().BoolVar(&preview, "preview", false, "preview the commit message before committing")
	commitCmd.PersistentFlags().IntVar(&diffUnifiedLines, "diff_unified", 3, "number of context lines to show in diff")
	commitCmd.PersistentFlags().StringArrayVar(&excludedList, "exclude_list", []string{}, "list of files to exclude from review")
	commitCmd.PersistentFlags().BoolVar(&amend, "amend", false, "amend the commit message")
	commitCmd.PersistentFlags().StringVar(&outputLang, "output_lang", "en", "output language of the commit message(default: English)")
	commitCmd.PersistentFlags().IntVar(&maxInputSize, "max_input_size", 20*1024*1024, "maximum git diff input size(default: 20MB, units: bytes)")
	commitCmd.PersistentFlags().BoolVar(&autoStage, "auto_stage", false, "automatically run 'git add .' before generating the commit message")
}

// commitCmd is a Cobra command that automates the generation of commit messages
var commitCmd = &cobra.Command{
	Use:     "commit",
	Short:   "Automatically generate commit message",
	PreRunE: loadCommandConfig,
	RunE: func(cmd *cobra.Command, args []string) error {
		g := globalConfig.GitCommandConfig().New()

		if autoStage {
			// Allow staging all changes before generating the commit message.
			color.Red("⚠️ Running 'git add .' will stage all modifications in the repository.")
			proceed, err := confirm("Continue with auto staging all changes?", false)
			if errors.Is(err, errNoAnswer) {
				return fmt.Errorf("auto staging needs confirmation: %w", err)
			}
			if err != nil {
				return err
			}
			if !proceed {
				color.Yellow("Auto staging cancelled. Please stage changes manually and retry.")
				return nil
			}

			color.Cyan("Running git add . ...")
			if _, err := g.Add("."); err != nil {
				return err
			}
			color.Green("git add . completed")
		}

		// generate diff info
		diff, err := g.DiffFiles()
		if err != nil {
			return err
		}

		maxInputSize := globalConfig.Git.MaxInputSize
		if maxInputSize <= 0 {
			return fmt.Errorf("invalid max_input_size: %d", maxInputSize)
		}
		if len(diff) >= maxInputSize {
			return fmt.Errorf("git diff input size (%d bytes) exceeds limit (%d). adjust --max_input_size or split changes", len(diff), maxInputSize)
		}

		client, err := newModelClient(cmd.Context())
		if err != nil {
			return err
		}
		// Read after building the client, which may pick the plan's model.
		currentModel := displayCommitModel(globalConfig)
		// get file diff summary prompt for commit message
		instruction, err := prompt.GetPromptTmpl(prompt.CommitFileDiffTmpl, map[string]any{prompt.FileDiff: diff})
		if err != nil {
			return err
		}

		color.Green("Using %s model for commit message generation\n", currentModel)
		color.Green("We are trying to generate commit message\n")

		// generate file diff summary
		color.Cyan("Generating file diff summary...\n")
		resp, err := client.ChatCompletion(cmd.Context(), instruction)
		if err != nil {
			return err
		}
		summary := resp.Text
		color.Magenta(resp.TokenUsage.String())

		// generate commit message prefix
		color.Cyan("Generating commit message prefix...\n")
		instruction, err = prompt.GetPromptTmpl(prompt.CommitMessagePrefixTmpl, map[string]any{prompt.SummaryPoint: summary})
		if err != nil {
			return err
		}
		resp, err = client.ChatCompletion(cmd.Context(), instruction)
		if err != nil {
			return err
		}
		prefix := resp.Text
		color.Magenta(resp.TokenUsage.String())

		// generate commit message title
		color.Cyan("Generating commit message title...\n")
		instruction, err = prompt.GetPromptTmpl(prompt.CommitMessageTitleTmpl, map[string]any{prompt.SummaryPoint: summary})
		if err != nil {
			return err
		}
		resp, err = client.ChatCompletion(cmd.Context(), instruction)
		if err != nil {
			return err
		}
		title := resp.Text
		color.Magenta(resp.TokenUsage.String())

		commitOutput, err := composeCommitMessage(cmd.Context(), client, prefix, title, summary, prompt.GetLanguage(globalConfig.Git.Lang))
		if err != nil {
			return err
		}

		// Output commit message from AI
		color.Yellow("================Commit Summary====================")
		color.Yellow("\n" + commitOutput + "\n")
		color.Yellow("==================================================")

		if globalConfig.Runtime.Commit.Preview {
			ready, err := confirm("\nWhether to commit this preview message?", true)
			if errors.Is(err, errNoAnswer) {
				return fmt.Errorf("the preview needs confirmation (%w); pass --preview=false to commit without one", err)
			}
			if err != nil {
				return err
			}
			if !ready {
				return nil
			}
		}

		output, err := g.Commit(commitOutput)
		if err != nil {
			return err
		}
		color.Yellow(output)

		return nil
	},
}

// composeCommitMessage assembles the commit message from its parts. When
// lang is not English, the title and summary are translated first, so the
// Conventional Commits prefix never reaches the model and stays as is.
func composeCommitMessage(ctx context.Context, client ai.TextGenerator, prefix, title, summary, lang string) (string, error) {
	prefix = sanitizeCommitPrefix(prefix)
	title = strings.TrimSpace(title)
	if lang != prompt.DefaultLanguage {
		var err error
		title, summary, err = translateTitleAndSummary(ctx, client, title, summary, lang)
		if err != nil {
			return "", err
		}
	}

	commitMsg, err := git.GetCommitMessageTmpl(map[string]any{
		git.CommitMessagePrefix:  prefix,
		git.CommitMessageTitle:   title,
		git.CommitMessageSummary: summary,
	})
	if err != nil {
		return "", err
	}

	return commitMsg, nil
}

// sanitizeCommitPrefix trims whitespace, surrounding quotes/backticks, and
// trailing colons that models occasionally include around a commit type.
func sanitizeCommitPrefix(raw string) string {
	p := strings.TrimSpace(raw)
	p = strings.TrimRight(p, ":")
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "`\"'")
	p = strings.TrimSpace(p)
	p = strings.TrimRight(p, ":")
	return strings.TrimSpace(p)
}

// displayCommitModel returns the effective model name shown to the user.
func displayCommitModel(cfg *config.Config) string {
	switch cfg.AI.Provider {
	case ai.DeepSeek.String():
		if cfg.AI.Model == "" || cfg.AI.Model == config.DefaultModel {
			return openai.DeepSeekModel
		}
	case ai.Cursor.String():
		if cfg.AI.Model == "" || cfg.AI.Model == config.DefaultModel {
			return "account default"
		}
	}
	return cfg.AI.Model
}

// translateTitleAndSummary translates the title and summary in one model
// call. The first line of the translation is the title, the rest the summary.
func translateTitleAndSummary(ctx context.Context, client ai.TextGenerator, title, summary, lang string) (string, string, error) {
	translated, err := translateContent(ctx, client, title+"\n\n"+summary, lang, "commit message")
	if err != nil {
		return "", "", err
	}

	title, summary, _ = strings.Cut(strings.TrimSpace(translated), "\n")
	return strings.TrimSpace(title), strings.TrimLeft(summary, "\r\n"), nil
}
