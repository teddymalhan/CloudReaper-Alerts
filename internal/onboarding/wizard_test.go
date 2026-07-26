package onboarding

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type fakeAWS struct {
	account string
	regions []string
	err     error
}

func (f fakeAWS) AccountID(context.Context) (string, error) { return f.account, f.err }
func (f fakeAWS) Regions(context.Context) ([]string, error) { return f.regions, nil }

type fakeSlack struct {
	workspace string
	channels  []SlackChannel
	err       error
	calls     int
	token     string
}

func (f *fakeSlack) VerifyAndListChannels(_ context.Context, token string) (string, []SlackChannel, error) {
	f.calls++
	f.token = token
	return f.workspace, f.channels, f.err
}

func updateModel(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	next, ok := updated.(model)
	if !ok {
		t.Fatalf("updated model type = %T", updated)
	}
	return next, cmd
}

func enterKey() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyEnter} }
func escKey() tea.KeyPressMsg   { return tea.KeyPressMsg{Code: tea.KeyEscape} }

func TestInvalidSlackTokenCannotAdvance(t *testing.T) {
	m := newModel(context.Background(), fakeAWS{}, &fakeSlack{})
	m.state = stateSlack
	m.slackInput.SetValue("not-a-bot-token")

	m, _ = updateModel(t, m, enterKey())
	if m.state != stateSlack || !strings.Contains(m.errorText, "xoxb-") {
		t.Fatalf("state = %v, error = %q", m.state, m.errorText)
	}
}

func TestSlackVerificationBuildsSortedChannelSelector(t *testing.T) {
	slack := &fakeSlack{
		workspace: "Example",
		channels: []SlackChannel{
			{ID: "C3", Name: "Zulu"},
			{ID: "C1", Name: "alpha"},
			{ID: "C2", Name: "Bravo", IsPrivate: true},
		},
	}
	m := newModel(context.Background(), fakeAWS{}, slack)
	m.state = stateSlack
	m.slackInput.SetValue("xoxb-secret")

	var cmd tea.Cmd
	m, cmd = updateModel(t, m, enterKey())
	if m.state != stateSlack || !m.loading || cmd == nil {
		t.Fatalf("verification did not start: state=%v loading=%t", m.state, m.loading)
	}
	commandMsg := cmd()
	batch, ok := commandMsg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("verification command message = %T, want tea.BatchMsg", commandMsg)
	}
	for _, next := range batch {
		message := next()
		if _, ok := message.(slackResolvedMsg); ok {
			m, _ = updateModel(t, m, message)
		}
	}
	if m.state != stateChannel || slack.calls != 1 || slack.token != "xoxb-secret" {
		t.Fatalf("state=%v calls=%d token=%q", m.state, slack.calls, slack.token)
	}
	want := []string{"alpha", "Bravo", "Zulu"}
	if len(m.channels) != len(want) {
		t.Fatalf("channels = %#v", m.channels)
	}
	for i, channel := range m.channels {
		if channel.Name != want[i] {
			t.Fatalf("channels[%d] = %q, want %q", i, channel.Name, want[i])
		}
	}
}

func TestNoJoinedChannelsReturnsToSlackSetupWithRefreshGuidance(t *testing.T) {
	m := newModel(context.Background(), fakeAWS{}, &fakeSlack{})
	m.state = stateSlack
	m.slackInput.SetValue("xoxb-secret")

	m, _ = updateModel(t, m, slackResolvedMsg{err: ErrNoJoinedChannels})
	if m.state != stateSlack {
		t.Fatalf("state = %v, want Slack setup", m.state)
	}
	view := m.View().Content
	if !strings.Contains(view, "Invite the bot") || !strings.Contains(view, "refresh") {
		t.Fatalf("missing invite-and-refresh guidance: %q", view)
	}
}

func TestBackAndCancelNeverProduceDeployableState(t *testing.T) {
	m := newModel(context.Background(), fakeAWS{}, &fakeSlack{})
	m.state = stateConfirm
	m, _ = updateModel(t, m, escKey())
	if m.state != stateAlerts {
		t.Fatalf("back from confirmation state = %v", m.state)
	}
	m.state = stateAWS
	m, _ = updateModel(t, m, escKey())
	if m.state != stateCancelled || m.state == stateDone {
		t.Fatalf("cancel state = %v", m.state)
	}
}

func TestConfirmationReturnsSelectedOptions(t *testing.T) {
	m := newModel(context.Background(), fakeAWS{}, &fakeSlack{})
	m.state = stateConfirm
	m.accountID = "123456789012"
	m.channelName = "orphan-alerts"
	m.result = Result{
		Region:         "eu-west-1",
		SlackChannelID: "C0123",
		Schedule:       "rate(1 hour)",
		Realtime:       false,
		InitialScan:    false,
	}
	m.slackInput.SetValue("xoxb-secret")

	m, _ = updateModel(t, m, enterKey())
	if m.state != stateDone {
		t.Fatalf("state = %v", m.state)
	}
	want := Result{Region: "eu-west-1", SlackBotToken: "xoxb-secret", SlackChannelID: "C0123", Schedule: "rate(1 hour)"}
	if m.result != want {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
}

func TestTokenNeverRenders(t *testing.T) {
	const token = "xoxb-super-secret"
	m := newModel(context.Background(), fakeAWS{}, &fakeSlack{})
	m.state = stateSlack
	m.slackInput.SetValue(token)
	if strings.Contains(m.View().Content, token) {
		t.Fatal("Slack setup view exposed the bot token")
	}
	m.state = stateConfirm
	m.result.Region = "us-east-1"
	m.channelName = "alerts"
	if strings.Contains(m.View().Content, token) {
		t.Fatal("confirmation view exposed the bot token")
	}
}

func TestAWSPreflightErrorDoesNotAdvance(t *testing.T) {
	m := newModel(context.Background(), fakeAWS{err: errors.New("expired credentials")}, &fakeSlack{})
	m, _ = updateModel(t, m, m.resolveAWS()())
	if m.state != stateAWS || m.accountID != "" || !strings.Contains(m.errorText, "credential preflight") {
		t.Fatalf("state=%v account=%q error=%q", m.state, m.accountID, m.errorText)
	}
}

func TestInitialWindowResizeDoesNotRequireAList(t *testing.T) {
	m := newModel(context.Background(), fakeAWS{}, &fakeSlack{})
	m.loading = true
	m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if m.width != 120 || m.height != 40 {
		t.Fatalf("size = %dx%d", m.width, m.height)
	}
}

func TestNewModelWithDefaultsUsesLocalAlertSettings(t *testing.T) {
	m := newModelWithDefaults(context.Background(), fakeAWS{}, &fakeSlack{}, Defaults{Realtime: false, InitialScan: true})
	if m.result.Realtime || !m.result.InitialScan {
		t.Fatalf("unexpected defaults: %+v", m.result)
	}
}
