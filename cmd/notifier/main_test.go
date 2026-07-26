package main

import "testing"

func TestParseCredentialsAcceptsBotCredentials(t *testing.T) {
	creds, err := parseCredentials(`{"SLACK_BOT_TOKEN":"xoxb-token","SLACK_CHANNEL_ID":"C0123"}`)
	if err != nil {
		t.Fatal(err)
	}
	if creds.SlackBotToken != "xoxb-token" || creds.SlackChannelID != "C0123" {
		t.Fatalf("unexpected credentials: %+v", creds)
	}
}

func TestParseCredentialsRejectsWebhookSecret(t *testing.T) {
	_, err := parseCredentials(`{"SLACK_WEBHOOK_URL":"https://hooks.slack.com/services/example"}`)
	if err == nil {
		t.Fatal("parseCredentials accepted webhook-only credentials")
	}
}
