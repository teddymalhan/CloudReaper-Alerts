package main

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"strings"
	"testing"
)

func TestParseInstallOptionsRequiresSlackBotCredentials(t *testing.T) {
	t.Setenv("SLACK_BOT_TOKEN", "")
	t.Setenv("SLACK_CHANNEL_ID", "")

	for _, args := range [][]string{
		{"--slack-channel-id", "C0123"},
		{"--slack-bot-token", "xoxb-token"},
	} {
		_, err := parseInstallOptions(args)
		if err == nil || !strings.Contains(err.Error(), "--slack-bot-token and --slack-channel-id") {
			t.Fatalf("parseInstallOptions(%q) error = %v, want both Slack inputs required", args, err)
		}
	}
}

func TestParseInstallOptionsUsesBotCredentialFlags(t *testing.T) {
	options, err := parseInstallOptions([]string{
		"--region", "eu-west-1",
		"--slack-bot-token", "xoxb-token",
		"--slack-channel-id", "C0123",
		"--schedule", "rate(1 hour)",
		"--realtime=false",
		"--initial-scan=false",
	})
	if err != nil {
		t.Fatal(err)
	}
	if options.region != "eu-west-1" || options.slackBotToken != "xoxb-token" || options.slackChannelID != "C0123" || options.schedule != "rate(1 hour)" || options.realtime || options.initialScan {
		t.Fatalf("unexpected options: %+v", options)
	}
}

func TestOnboardRejectsInstallFlags(t *testing.T) {
	err := onboard(context.Background(), []string{"--region", "us-east-1"})
	if err == nil {
		t.Fatal("onboard accepted an install-only flag")
	}
}

func TestParseInstallOptionsConfiguresEndpointOverrides(t *testing.T) {
	options, err := parseInstallOptions([]string{
		"--slack-bot-token", "xoxb-token",
		"--slack-channel-id", "C0123",
		"--endpoint-url", "http://localhost:4566",
		"--lambda-endpoint-url", "http://floci:4566",
	})
	if err != nil {
		t.Fatal(err)
	}
	if options.endpointURL != "http://localhost:4566" || options.lambdaEndpointURL != "http://floci:4566" {
		t.Fatalf("unexpected endpoints: %+v", options)
	}
}

func TestParseInstallOptionsRejectsLambdaEndpointWithoutGateway(t *testing.T) {
	t.Setenv("AWS_ENDPOINT_URL", "")
	t.Setenv("AWS_LAMBDA_ENDPOINT_URL", "")
	_, err := parseInstallOptions([]string{
		"--slack-bot-token", "xoxb-token",
		"--slack-channel-id", "C0123",
		"--lambda-endpoint-url", "http://floci:4566",
	})
	if err == nil || !strings.Contains(err.Error(), "requires --endpoint-url") {
		t.Fatalf("endpoint validation error = %v", err)
	}
}

func TestParseOnboardOptionsForFloci(t *testing.T) {
	t.Setenv("AWS_ENDPOINT_URL", "")
	t.Setenv("AWS_LAMBDA_ENDPOINT_URL", "")
	options, err := parseOnboardOptions([]string{"--floci"})
	if err != nil {
		t.Fatal(err)
	}
	if !options.floci || options.endpointURL != "http://localhost:4566" || options.lambdaEndpointURL != "http://floci:4566" {
		t.Fatalf("unexpected Floci options: %+v", options)
	}
}

func TestParseOnboardOptionsRejectsFlociEndpointWithoutMode(t *testing.T) {
	_, err := parseOnboardOptions([]string{"--floci-endpoint", "http://localhost:4566"})
	if err == nil || !strings.Contains(err.Error(), "require --floci") {
		t.Fatalf("onboard endpoint validation error = %v", err)
	}
}

func TestLoadConfigWithEndpointUsesStaticLocalCredentials(t *testing.T) {
	cfg, err := loadConfigWithEndpoint(context.Background(), "us-east-1", "http://localhost:4566")
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(cfg.BaseEndpoint) != "http://localhost:4566" {
		t.Fatalf("base endpoint = %q", aws.ToString(cfg.BaseEndpoint))
	}
	credentials, err := cfg.Credentials.Retrieve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if credentials.AccessKeyID != "test" {
		t.Fatalf("access key = %q", credentials.AccessKeyID)
	}
}
