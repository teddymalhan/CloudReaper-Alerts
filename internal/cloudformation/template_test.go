package cloudformation

import (
	"os"
	"strings"
	"testing"
)

func TestSlackSecretUsesBotCredentialsInBothTemplates(t *testing.T) {
	checkedIn, err := os.ReadFile("../../cloudformation/cloudreaper-alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if Template != string(checkedIn) {
		t.Fatal("embedded and checked-in CloudFormation templates differ")
	}
	for _, value := range []string{Template, string(checkedIn)} {
		if strings.Contains(value, "SlackWebhookUrl") {
			t.Fatal("template still defines SlackWebhookUrl")
		}
		if !strings.Contains(value, `{"SLACK_BOT_TOKEN":"${SlackBotToken}","SLACK_CHANNEL_ID":"${SlackChannelId}"}`) {
			t.Fatal("template does not persist Slack bot credentials")
		}
		if strings.Count(value, "AWS_ENDPOINT_URL: !Ref AWSEndpointURL") != 3 {
			t.Fatal("template does not route every Lambda through the optional local endpoint")
		}
	}
}
