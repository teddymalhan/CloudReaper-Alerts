// Package onboarding provides the interactive first-run CloudReaper setup flow.
package onboarding

import (
	"context"
	"errors"
)

// ErrNoJoinedChannels indicates that Slack returned no non-archived channels containing the bot.
var ErrNoJoinedChannels = errors.New("no joined Slack channels; invite the bot to a destination channel and refresh")

// SlackChannel is a Slack channel that the configured bot may post to.
type SlackChannel struct {
	ID        string
	Name      string
	IsPrivate bool
}

// SlackVerifier validates a Slack bot token and returns channels joined by that bot.
type SlackVerifier interface {
	VerifyAndListChannels(ctx context.Context, token string) (workspace string, channels []SlackChannel, err error)
}

// AWSResolver exposes the AWS identity and regions required by the wizard.
type AWSResolver interface {
	AccountID(ctx context.Context) (string, error)
	Regions(ctx context.Context) ([]string, error)
}

// Result is the deployable configuration selected by the onboarding wizard.
type Result struct {
	Region, SlackBotToken, SlackChannelID, Schedule string
	Realtime, InitialScan                           bool
}
