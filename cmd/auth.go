package cmd

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/llm/cursor"
	"github.com/loveRyujin/ReviewBot/pkg/auth/chatgpt"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/loveRyujin/ReviewBot/pkg/provider"
	"github.com/spf13/cobra"
)

var authLoginPort int

// subscriptionProviders are the providers `auth` manages a sign-in for.
var subscriptionProviders = []string{ai.OpenAI.String(), ai.Cursor.String()}

func init() {
	authLoginCmd.Flags().IntVar(&authLoginPort, "port", 0, fmt.Sprintf("loopback port for the ChatGPT sign-in redirect (default %d, or any free port); set it when forwarding the port over SSH", chatgpt.DefaultPort))
	authCmd.AddCommand(authLoginCmd, authStatusCmd, authLogoutCmd)
	rootCmd.AddCommand(authCmd)
}

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Sign in to use a subscription (ChatGPT plan, Cursor) instead of an API key",
}

func subscriptionArgs() cobra.PositionalArgs {
	return cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs)
}

var authLoginCmd = &cobra.Command{
	Use:       "login <openai|cursor>",
	Short:     "Sign in to a subscription",
	Args:      subscriptionArgs(),
	ValidArgs: subscriptionProviders,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadAuthConfig()
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if args[0] == ai.Cursor.String() {
			bin, err := cursor.Find(cfg.AI.CLIPath)
			if err != nil {
				return err
			}
			if err := cursor.Login(cmd.Context(), bin, cmd.InOrStdin(), out, cmd.ErrOrStderr()); err != nil {
				return fmt.Errorf("cursor-agent login: %w", err)
			}
			printUseHint(out, cfg, ai.Cursor.String())
			return nil
		}

		client, err := provider.ChatGPTAuth(cfg)
		if err != nil {
			return err
		}
		client.Out = out
		res, err := client.Login(cmd.Context(), chatgpt.LoginOptions{Port: authLoginPort})
		if err != nil {
			return err
		}
		sayColor(color.New(color.FgGreen), out, "✓ Signed in to ChatGPT as %s\n", res.Email)
		if !res.PlanEnabled {
			sayColor(color.New(color.FgYellow), out, "This sign-in did not allow ReviewBot to use your ChatGPT plan. Sign in again and allow plan usage, or use an API key.\n")
			return nil
		}
		if res.FirstUse {
			sayln(out)
			sayColor(color.New(color.Bold), out, "You’re using your ChatGPT plan\n")
			sayf(out, "Eligible usage in this app uses your ChatGPT plan. Manage usage in your ChatGPT settings: %s\n", chatgpt.UsageURL)
		}
		printUseHint(out, cfg, ai.OpenAI.String())
		return nil
	},
}

// printUseHint says how to switch to the subscription when the config does
// not use it yet.
func printUseHint(out io.Writer, cfg *config.Config, name string) {
	auth, err := provider.ResolveAuth(cfg)
	if err == nil && cfg.AI.Provider == name && auth == provider.Subscription {
		return
	}
	sayf(out, "To use it, run `reviewbot config set ai.provider %s` and `reviewbot config set ai.auth subscription` (or pass --ai-provider %s --ai-auth subscription).\n", name, name)
}

var authStatusCmd = &cobra.Command{
	Use:       "status <openai|cursor>",
	Short:     "Show the subscription sign-in and the models it offers",
	Args:      subscriptionArgs(),
	ValidArgs: subscriptionProviders,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadAuthConfig()
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if args[0] == ai.Cursor.String() {
			bin, err := cursor.Find(cfg.AI.CLIPath)
			if err != nil {
				return err
			}
			status, err := cursor.Run(cmd.Context(), bin, "status")
			sayln(out, status)
			if err != nil {
				return err
			}
			models, err := cursor.Run(cmd.Context(), bin, "models")
			sayln(out, models)
			return err
		}

		client, err := provider.ChatGPTAuth(cfg)
		if err != nil {
			return err
		}
		st, err := client.Status()
		if err != nil {
			return err
		}
		if !st.SignedIn {
			sayln(out, "Not signed in to ChatGPT. Run `reviewbot auth login openai`.")
			return nil
		}
		sayf(out, "Signed in to ChatGPT as %s\n", st.Email)
		sayf(out, "Sign-in file: %s\n", st.Path)
		if !st.PlanEnabled {
			sayColor(color.New(color.FgYellow), out, "Plan usage was not granted to ReviewBot; run `reviewbot auth login openai` again to allow it.\n")
			return nil
		}
		sayf(out, "Access token renews automatically (current one expires %s)\n", st.ExpiresAt.Local().Format(time.DateTime))
		sayf(out, "Manage usage: %s\n", chatgpt.UsageURL)
		plan, err := provider.PlanClient(cfg)
		if err != nil {
			return err
		}
		models, err := plan.Models(cmd.Context())
		if err != nil {
			return err
		}
		sayln(out, "Models your plan offers (set one with `reviewbot config set ai.model <slug>`):")
		for i, m := range models {
			suffix := ""
			if i == 0 {
				suffix = "  (default)"
			}
			sayf(out, "  %s - %s%s\n", m.Slug, m.DisplayName, suffix)
		}
		return nil
	},
}

var authLogoutCmd = &cobra.Command{
	Use:       "logout <openai|cursor>",
	Short:     "Sign out of a subscription",
	Args:      subscriptionArgs(),
	ValidArgs: subscriptionProviders,
	RunE: func(cmd *cobra.Command, args []string) error {
		out := cmd.OutOrStdout()
		if args[0] == ai.Cursor.String() {
			// The sign-in belongs to the Cursor CLI, which other tools use too.
			sayln(out, "ReviewBot uses the Cursor CLI's own sign-in and does not sign you out of it. Run `cursor-agent logout` to sign out of Cursor.")
			return nil
		}
		cfg, err := loadAuthConfig()
		if err != nil {
			return err
		}
		client, err := provider.ChatGPTAuth(cfg)
		if err != nil {
			return err
		}
		err = client.Logout(cmd.Context())
		if errors.Is(err, chatgpt.ErrRevocationUnconfirmed) {
			sayColor(color.New(color.FgYellow), out, "%s\n", err.Error())
			return nil
		}
		if err != nil {
			return err
		}
		sayln(out, "Signed out of ChatGPT.")
		return nil
	},
}

// loadAuthConfig reads the settings the sign-in needs (proxy, cli_path)
// along with any provider override given on the command line.
func loadAuthConfig() (*config.Config, error) {
	opts, err := configOptions()
	if err != nil {
		return nil, err
	}
	opts.Overrides.Provider = aiProviderFlag
	opts.Overrides.Auth = aiAuthFlag
	return config.Load(opts)
}

// Terminal output: a failed write to the user's terminal is not worth
// failing the command over.
func sayf(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

func sayln(w io.Writer, a ...any) { _, _ = fmt.Fprintln(w, a...) }

func sayColor(c *color.Color, w io.Writer, format string, a ...any) {
	_, _ = c.Fprintf(w, format, a...)
}
