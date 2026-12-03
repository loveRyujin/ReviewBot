package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/pkg/progress"
	"github.com/loveRyujin/ReviewBot/prompt"
	"github.com/spf13/cobra"
)

const (
	ModeLocal    = "local"
	ModeExternal = "external"
)

var (
	mode         string
	diffFile     string
	maxInputSize int
	outputLang   string
	stream       bool
)

func init() {
	reviewCmd.PersistentFlags().IntVar(&diffUnifiedLines, "diff_unified", 3, "number of context lines to show in diff")
	reviewCmd.PersistentFlags().StringArrayVar(&excludedList, "exclude_list", []string{}, "list of files to exclude from review")
	reviewCmd.PersistentFlags().BoolVar(&amend, "amend", false, "amend the commit message")
	reviewCmd.PersistentFlags().StringVar(&mode, "mode", ModeLocal, "mode of fetch git diff information (local or external)")
	reviewCmd.PersistentFlags().StringVar(&diffFile, "diff_file", "", "path of the diff file to be reviewed")
	reviewCmd.PersistentFlags().IntVar(&maxInputSize, "max_input_size", 20*1024*1024, "maximum git diff input size(default: 20MB, units: bytes)")
	reviewCmd.PersistentFlags().StringVar(&outputLang, "output_lang", "en", "output language of the review summary(default: English)")
	reviewCmd.PersistentFlags().BoolVar(&stream, "stream", false, "enable streaming mode for AI provider")
}

// reviewCmd defines the "review" command for auto-reviewing staged git code changes using AI.
var reviewCmd = &cobra.Command{
	Use:     "review",
	Short:   "Auto review code changes in git stage",
	PreRunE: loadCommandConfig,
	RunE: func(cmd *cobra.Command, args []string) error {
		// generate diff info
		diff, err := getDiffContent(args)
		if err != nil {
			return err
		}

		aiModelClient, err := newModelClient(cmd.Context())
		if err != nil {
			return err
		}

		// get file diff summary prompt for code review
		reviewPrompt, err := prompt.GetPromptTmpl(prompt.CodeReviewFileDiffTmpl, map[string]any{prompt.FileDiff: diff})
		if err != nil {
			return err
		}

		// get the language of output summary
		lang := prompt.GetLanguage(globalConfig.Git.Lang)

		color.Cyan("We are trying to review code changes")

		return executeReview(cmd.Context(), aiModelClient, reviewPrompt, lang)
	},
}

// getDiffContent get git diff content
func getDiffContent(args []string) (string, error) {
	var gitDiffContent string
	var err error

	switch globalConfig.Runtime.Review.Mode {
	case "", ModeLocal:
		g := globalConfig.GitCommandConfig().New()
		gitDiffContent, err = g.DiffFiles()
		if err != nil {
			return "", err
		}
		maxSize := globalConfig.Git.MaxInputSize
		if maxSize <= 0 {
			return "", fmt.Errorf("invalid max_input_size: %d", maxSize)
		}
		if len(gitDiffContent) >= maxSize {
			return "", errInputTooLarge
		}
	case ModeExternal:
		if len(args) != 0 { // get git diff content from arguments
			if len(args[0]) >= globalConfig.Git.MaxInputSize {
				return "", errInputTooLarge
			}
			gitDiffContent = args[0]
		} else if globalConfig.Git.DiffFile != "" { // get git diff content from file
			gitDiffContent, err = processFileInput(globalConfig.Git.DiffFile)
		} else { // get git diff content from stdin
			gitDiffContent, err = processStdinInput()
		}

		if err != nil {
			return "", err
		}
		if len(gitDiffContent) == 0 {
			return "", errors.New("please provide the diff content to review")
		}
	default:
		return "", errors.New("invalid input mode, please use 'local' or 'external'")
	}

	return gitDiffContent, err
}

// executeReview perform code review and process output
func executeReview(ctx context.Context, client ai.TextGenerator, reviewPrompt string, lang string) error {
	var summary string
	if globalConfig.Runtime.Review.Stream { // streaming mode
		yellow := color.New(color.FgYellow).PrintfFunc()

		if lang != prompt.DefaultLanguage {
			resp, err := client.ChatCompletion(ctx, reviewPrompt)
			if err != nil {
				return err
			}
			summary = resp.Text
			color.Magenta(resp.TokenUsage.String())

			return streamTranslation(ctx, client, summary, lang, yellow)
		} else {
			return streamOutput(ctx, client, reviewPrompt, yellow)
		}
	} else { // non-streaming mode
		var resp *ai.Response
		var err error

		// Use spinner for AI call in non-streaming mode
		spinnerErr := progress.WithSpinnerAndCustomMessages(
			"🤖 Analyzing code changes...",
			"Code analysis completed",
			"Failed to analyze code changes",
			func() error {
				resp, err = client.ChatCompletion(ctx, reviewPrompt)
				return err
			},
		)
		if spinnerErr != nil {
			return spinnerErr
		}

		summary = resp.Text
		color.Magenta(resp.TokenUsage.String())

		if lang != prompt.DefaultLanguage {
			summary, err = translateContent(ctx, client, summary, lang, "review summary")
			if err != nil {
				return err
			}
		}

		// output the review summary
		color.Yellow("================Review Summary====================")
		color.Yellow("\n" + strings.TrimSpace(summary) + "\n\n")
		color.Yellow("==================================================")
	}

	return nil
}

// streamOutput streams AI-generated review output in real-time with colored formatting and token usage stats.
func streamOutput(ctx context.Context, client ai.TextGenerator, reviewPrompt string, colorF func(format string, a ...any)) error {
	chunkHandler := func(chunk string) error {
		colorF("%s", chunk)
		return nil
	}

	if err := client.StreamChatCompletion(ctx, reviewPrompt, chunkHandler); err != nil {
		return err
	}

	return nil
}

// streamTranslation streams the translation of a code review summary into the specified language using the AI client and colored output.
func streamTranslation(ctx context.Context, client ai.TextGenerator, content string, lang string, colorF func(format string, a ...any)) error {
	instruction, err := prompt.GetPromptTmpl(prompt.TranslationTmpl, map[string]any{
		prompt.OutputLang:    lang,
		prompt.OutputMessage: content,
	})
	if err != nil {
		return err
	}

	color.Cyan("We are trying to translate the code review summary to " + lang + " in streaming mode")
	return streamOutput(ctx, client, instruction, colorF)
}

// translateContent translates content into lang with the provided AI text
// generator; subject names what is translated (e.g. "review summary") in the
// progress output.
func translateContent(ctx context.Context, client ai.TextGenerator, content, lang, subject string) (string, error) {
	instruction, err := prompt.GetPromptTmpl(prompt.TranslationTmpl, map[string]any{
		prompt.OutputLang:    lang,
		prompt.OutputMessage: content,
	})
	if err != nil {
		return "", err
	}

	color.Cyan("Translating the " + subject + " to " + lang)

	var resp *ai.Response
	spinnerErr := progress.WithSpinnerAndCustomMessages(
		"🌐 Translating "+subject+"...",
		"Translation completed",
		"Failed to translate "+subject,
		func() error {
			resp, err = client.ChatCompletion(ctx, instruction)
			return err
		},
	)
	if spinnerErr != nil {
		return "", spinnerErr
	}

	color.Magenta(resp.TokenUsage.String())
	return resp.Text, nil
}

// processFileInput reads the diff content from a file
func processFileInput(filepath string) (string, error) {
	file, err := os.Open(filepath)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = file.Close()
	}()

	allowed, err := checkFileSize(file)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", errInputTooLarge
	}

	diff, err := readDiffInput(file, globalConfig.Git.MaxInputSize)
	if err != nil {
		return "", err
	}

	return diff, nil
}

// processStdinInput reads the diff content from stdin
func processStdinInput() (string, error) {
	hasInput, err := hasStdinInput()
	if err != nil {
		return "", err
	}
	if !hasInput {
		return "", nil
	}

	// A redirected file can be rejected by size up front; a pipe reports
	// size 0, so readDiffInput enforces the limit while reading.
	allowed, err := checkFileSize(os.Stdin)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", errInputTooLarge
	}

	diff, err := readDiffInput(os.Stdin, globalConfig.Git.MaxInputSize)
	if err != nil {
		return "", err
	}

	return diff, nil
}

// hasStdinInput checks if there is input from stdin.
func hasStdinInput() (bool, error) {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false, err
	}

	return (fi.Mode() & os.ModeCharDevice) == 0, nil
}

// errInputTooLarge reports diff input at or over git.max_input_size.
var errInputTooLarge = errors.New("git diff input size exceeds limit")

// readDiffInput reads diff content, failing once it reaches limit bytes.
// It never reads more than limit bytes, so a pipe, whose size is not known
// up front, cannot make it buffer unbounded input.
func readDiffInput(r io.Reader, limit int) (string, error) {
	diffContent, err := io.ReadAll(io.LimitReader(r, int64(limit)))
	if err != nil {
		return "", err
	}
	if len(diffContent) >= limit {
		return "", errInputTooLarge
	}
	return string(diffContent), nil
}

// checkFileSize checks if the file size is valid(less than 20MB).
func checkFileSize(f *os.File) (bool, error) {
	stat, err := f.Stat()
	if err != nil {
		return false, err
	}

	if stat.Size() >= int64(globalConfig.Git.MaxInputSize) {
		return false, nil
	}

	return true, nil
}
