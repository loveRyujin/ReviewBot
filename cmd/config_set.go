package cmd

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/loveRyujin/ReviewBot/pkg/provider"
	"github.com/loveRyujin/ReviewBot/proxy"
	"github.com/spf13/cobra"
)

func init() {
	configCmd.AddCommand(configSetCmd)
}

var configSetCmd = &cobra.Command{
	Use:   "set",
	Short: "Set configuration value",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		// check if the key is valid
		if _, exist := availableKeys[args[0]]; !exist {
			return errors.New("invalid config key, please use 'reviewbot config list' to see all available keys")
		}

		opts, err := configOptions()
		if err != nil {
			return err
		}
		value, err := parseConfigValue(args[0], args[1])
		if err != nil {
			return err
		}
		path, err := config.SetFileValue(opts, args[0], value)
		if err != nil {
			return err
		}

		_, _ = color.New(color.FgGreen).Fprintf(cmd.OutOrStdout(), "set config value successfully, you can see the config file: %s\n", path)

		return nil
	},
}

// parseConfigValue converts raw CLI input to the expected config type and
// rejects malformed values before they are written to disk.
func parseConfigValue(key, raw string) (any, error) {
	switch key {
	case "git.exclude_list":
		if raw == "" {
			return []string{}, nil
		}
		return strings.Split(raw, ","), nil
	case "proxy.headers":
		return proxy.ParseHeaders(raw), nil
	case "git.diff_unified", "git.max_input_size", "ai.max_tokens", "runtime.review.max_input_size":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid integer value for %s: %q", key, raw)
		}
		return n, nil
	case "ai.temperature", "ai.top_p", "ai.frequency_penalty", "ai.presence_penalty":
		f, err := strconv.ParseFloat(raw, 32)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("invalid number value for %s: %q", key, raw)
		}
		return float32(f), nil
	case "git.amend", "proxy.skip_verify", "runtime.commit.preview", "runtime.review.stream":
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid boolean value for %s: %q (use true or false)", key, raw)
		}
		return b, nil
	case "proxy.timeout":
		if _, err := time.ParseDuration(raw); err != nil {
			return nil, fmt.Errorf("invalid duration value for %s: %q (e.g. 30s, 2m)", key, raw)
		}
		return raw, nil
	case "ai.provider":
		if !slices.Contains(provider.Names(), raw) {
			return nil, fmt.Errorf("unsupported provider %q (supported: %s)", raw, strings.Join(provider.Names(), ", "))
		}
		return raw, nil
	default:
		return raw, nil
	}
}
