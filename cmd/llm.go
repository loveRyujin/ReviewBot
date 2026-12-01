package cmd

import (
	"context"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/pkg/provider"
)

// newModelClient builds the client for the configured provider and auth
// mode, and shows the provider's notice (such as ChatGPT plan usage).
func newModelClient(ctx context.Context) (ai.TextGenerator, error) {
	client, err := provider.New(ctx, globalConfig)
	if err != nil {
		return nil, err
	}
	if notice := provider.Notice(globalConfig); notice != "" {
		color.Cyan(notice)
	}
	return client, nil
}
