package onboarding

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var ErrCancelled = errors.New("onboarding cancelled")

type wizardState int

const (
	stateAWS wizardState = iota
	stateSlack
	stateChannel
	stateAlerts
	stateConfirm
	stateDone
	stateCancelled
	stateError
)

type awsResolvedMsg struct {
	accountID string
	regions   []string
	regionErr error
	err       error
}

type slackResolvedMsg struct {
	workspace string
	channels  []SlackChannel
	err       error
}

type selectableItem struct {
	value       string
	description string
}

func (i selectableItem) FilterValue() string { return i.value }
func (i selectableItem) Title() string       { return i.value }
func (i selectableItem) Description() string { return i.description }

type model struct {
	ctx   context.Context
	aws   AWSResolver
	slack SlackVerifier

	state       wizardState
	backState   wizardState
	accountID   string
	workspace   string
	channels    []SlackChannel
	channelName string
	result      Result
	errorText   string
	loading     bool
	regionError bool
	alertField  int

	regionList  list.Model
	channelList list.Model
	slackInput  textinput.Model
	customInput textinput.Model
	spinner     spinner.Model
	width       int
	height      int
}

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("62"))
	errorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	mutedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

// Defaults controls the initial alert settings shown by the onboarding wizard.
type Defaults struct {
	Realtime    bool
	InitialScan bool
}

// Run presents the production onboarding wizard with realtime alerts and an initial scan enabled.
func Run(ctx context.Context, aws AWSResolver, slack SlackVerifier) (Result, error) {
	return RunWithDefaults(ctx, aws, slack, Defaults{Realtime: true, InitialScan: true})
}

// RunWithDefaults presents the onboarding wizard with caller-selected initial alert settings.
// It never invokes deployment itself.
func RunWithDefaults(ctx context.Context, aws AWSResolver, slack SlackVerifier, defaults Defaults) (Result, error) {
	finalModel, err := tea.NewProgram(newModelWithDefaults(ctx, aws, slack, defaults)).Run()
	if err != nil {
		return Result{}, err
	}
	wizard, ok := finalModel.(model)
	if !ok {
		return Result{}, errors.New("onboarding terminated with an unexpected model")
	}
	switch wizard.state {
	case stateDone:
		return wizard.result, nil
	case stateCancelled:
		return Result{}, ErrCancelled
	case stateError:
		return Result{}, errors.New(wizard.errorText)
	default:
		return Result{}, ErrCancelled
	}
}

func newModel(ctx context.Context, aws AWSResolver, slack SlackVerifier) model {
	return newModelWithDefaults(ctx, aws, slack, Defaults{Realtime: true, InitialScan: true})
}

func newModelWithDefaults(ctx context.Context, aws AWSResolver, slack SlackVerifier, defaults Defaults) model {
	slackInput := textinput.New()
	slackInput.Prompt = "Bot User OAuth Token: "
	slackInput.Placeholder = "xoxb-…"
	slackInput.EchoMode = textinput.EchoPassword
	slackInput.EchoCharacter = '•'
	slackInput.CharLimit = 512
	slackInput.SetWidth(48)

	customInput := textinput.New()
	customInput.Prompt = "AWS region: "
	customInput.Placeholder = "us-east-1"
	customInput.CharLimit = 64
	customInput.SetWidth(30)

	return model{
		ctx:         ctx,
		aws:         aws,
		slack:       slack,
		state:       stateAWS,
		result:      Result{Schedule: "rate(15 minutes)", Realtime: defaults.Realtime, InitialScan: defaults.InitialScan},
		slackInput:  slackInput,
		customInput: customInput,
		spinner:     spinner.New(),
		width:       80,
		height:      24,
	}
}

func (m model) Init() tea.Cmd {
	m.loading = true
	return tea.Batch(m.spinner.Tick, m.resolveAWS())
}

func (m model) resolveAWS() tea.Cmd {
	return func() tea.Msg {
		accountID, err := m.aws.AccountID(m.ctx)
		if err != nil {
			return awsResolvedMsg{err: fmt.Errorf("AWS credential preflight failed: %w", err)}
		}
		regions, regionErr := m.aws.Regions(m.ctx)
		if regionErr == nil {
			sort.Strings(regions)
		}
		return awsResolvedMsg{accountID: accountID, regions: regions, regionErr: regionErr}
	}
}

func (m model) verifySlack(token string) tea.Cmd {
	return func() tea.Msg {
		workspace, channels, err := m.slack.VerifyAndListChannels(m.ctx, token)
		return slackResolvedMsg{workspace: workspace, channels: channels, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
		if m.regionList.Title != "" {
			m.regionList.SetSize(size.Width-4, max(8, size.Height-10))
		}
		if m.channelList.Title != "" {
			m.channelList.SetSize(size.Width-4, max(8, size.Height-10))
		}
	}
	if m.loading {
		if _, ok := msg.(spinner.TickMsg); ok {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, tea.Batch(cmd)
		}
	}

	switch message := msg.(type) {
	case awsResolvedMsg:
		m.loading = false
		if message.err != nil {
			m.state = stateAWS
			m.errorText = message.err.Error()
			return m, nil
		}
		m.accountID = message.accountID
		m.errorText = ""
		m.regionError = message.regionErr != nil || len(message.regions) == 0
		if m.regionError {
			if message.regionErr != nil {
				m.errorText = fmt.Sprintf("Could not list AWS regions: %v. Enter a region manually.", message.regionErr)
			} else {
				m.errorText = "AWS returned no regions. Enter a region manually."
			}
			return m, m.customInput.Focus()
		}
		m.regionList = newSelectableList(message.regions, "Choose an AWS region", m.width, m.height)
		return m, nil
	case slackResolvedMsg:
		m.loading = false
		if message.err != nil {
			m.state = stateSlack
			m.errorText = message.err.Error()
			return m, m.slackInput.Focus()
		}
		sort.Slice(message.channels, func(i, j int) bool {
			left, right := strings.ToLower(message.channels[i].Name), strings.ToLower(message.channels[j].Name)
			if left == right {
				return message.channels[i].ID < message.channels[j].ID
			}
			return left < right
		})
		m.workspace, m.channels, m.errorText = message.workspace, message.channels, ""
		m.channelList = newChannelList(m.channels, m.width, m.height)
		m.state = stateChannel
		return m, nil
	case tea.KeyPressMsg:
		key := keyName(message)
		if key == "ctrl+c" || (key == "q" && (m.state != stateSlack || m.slackInput.Value() == "")) {
			m.state = stateCancelled
			return m, tea.Quit
		}
	}

	switch m.state {
	case stateAWS:
		return m.updateAWS(msg)
	case stateSlack:
		return m.updateSlack(msg)
	case stateChannel:
		return m.updateChannel(msg)
	case stateAlerts:
		return m.updateAlerts(msg)
	case stateConfirm:
		return m.updateConfirm(msg)
	case stateError:
		if key, ok := msg.(tea.KeyPressMsg); ok && (keyName(key) == "enter" || keyName(key) == "esc") {
			m.state = m.backState
		}
	}
	return m, nil
}

func (m model) updateAWS(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch keyName(key) {
		case "esc":
			m.state = stateCancelled
			return m, tea.Quit
		case "backspace":
			if !m.regionError || m.customInput.Value() == "" {
				m.state = stateCancelled
				return m, tea.Quit
			}
		case "enter":
			if m.loading {
				return m, nil
			}
			if m.accountID == "" {
				m.loading, m.errorText = true, ""
				return m, tea.Batch(m.spinner.Tick, m.resolveAWS())
			}
			if m.regionError {
				region := strings.TrimSpace(m.customInput.Value())
				if region == "" {
					m.errorText = "Enter an AWS region before continuing."
					return m, nil
				}
				m.result.Region = region
				m.state = stateSlack
				return m, m.slackInput.Focus()
			}
			if item, ok := m.regionList.SelectedItem().(selectableItem); ok {
				m.result.Region = item.value
				m.state = stateSlack
				return m, m.slackInput.Focus()
			}
		}
	}
	if m.loading || m.accountID == "" {
		return m, nil
	}
	if m.regionError {
		var cmd tea.Cmd
		m.customInput, cmd = m.customInput.Update(msg)
		return m, cmd
	}
	var cmd tea.Cmd
	m.regionList, cmd = m.regionList.Update(msg)
	return m, cmd
}

func (m model) updateSlack(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch keyName(key) {
		case "esc":
			m.state = stateAWS
			return m, nil
		case "backspace":
			if m.slackInput.Value() == "" {
				m.state = stateAWS
				return m, nil
			}
		case "enter":
			if m.loading {
				return m, nil
			}
			token := m.slackInput.Value()
			if !strings.HasPrefix(token, "xoxb-") {
				m.errorText = "Enter a Bot User OAuth Token beginning xoxb-."
				return m, nil
			}
			m.errorText, m.loading = "", true
			return m, tea.Batch(m.spinner.Tick, m.verifySlack(token))
		}
	}
	var cmd tea.Cmd
	m.slackInput, cmd = m.slackInput.Update(msg)
	return m, cmd
}

func (m model) updateChannel(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch keyName(key) {
		case "esc":
			m.state = stateSlack
			return m, m.slackInput.Focus()
		case "backspace":
			if !m.channelList.SettingFilter() {
				m.state = stateSlack
				return m, m.slackInput.Focus()
			}
		case "enter":
			if item, ok := m.channelList.SelectedItem().(channelItem); ok {
				m.result.SlackChannelID = item.channel.ID
				m.channelName = item.channel.Name
				m.state = stateAlerts
				return m, nil
			}
		}
	}
	var cmd tea.Cmd
	m.channelList, cmd = m.channelList.Update(msg)
	return m, cmd
}

func (m model) updateAlerts(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch keyName(key) {
		case "esc", "backspace":
			m.state = stateChannel
			return m, nil
		case "up", "k":
			m.alertField = max(0, m.alertField-1)
		case "down", "j":
			m.alertField = min(3, m.alertField+1)
		case "left", "h", "right", "l":
			if m.alertField == 0 {
				m.result.Schedule = nextSchedule(m.result.Schedule, keyName(key) == "right" || keyName(key) == "l")
			}
		case "space":
			if m.alertField == 1 {
				m.result.Realtime = !m.result.Realtime
			}
			if m.alertField == 2 {
				m.result.InitialScan = !m.result.InitialScan
			}
		case "enter":
			if m.alertField == 3 {
				m.state = stateConfirm
			} else {
				m.alertField++
			}
		}
	}
	return m, nil
}

func (m model) updateConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch keyName(key) {
		case "esc", "backspace":
			m.state = stateAlerts
		case "enter":
			m.result.SlackBotToken = m.slackInput.Value()
			m.state = stateDone
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m model) View() tea.View {
	var content string
	switch m.state {
	case stateAWS:
		content = m.viewAWS()
	case stateSlack:
		content = m.viewSlack()
	case stateChannel:
		content = m.viewChannel()
	case stateAlerts:
		content = m.viewAlerts()
	case stateConfirm:
		content = m.viewConfirm()
	case stateError:
		content = errorStyle.Render(m.errorText) + "\n\nPress Enter or Esc to return."
	case stateCancelled:
		content = "Onboarding cancelled."
	case stateDone:
		content = "Starting deployment…"
	}
	view := tea.NewView(content)
	view.AltScreen = m.state != stateDone && m.state != stateCancelled
	return view
}

func (m model) viewAWS() string {
	if m.loading {
		return titleStyle.Render("CloudReaper onboarding") + "\n\n" + m.spinner.View() + " Verifying AWS credentials…"
	}
	if m.accountID == "" {
		return titleStyle.Render("AWS credentials") + "\n\n" + errorStyle.Render(m.errorText) + "\n\nRepair credentials, then press Enter to retry. Ctrl+C/q cancels."
	}
	body := fmt.Sprintf("%s\n\nAWS account: %s\n\n", titleStyle.Render("AWS credentials"), m.accountID)
	if m.regionError {
		if m.errorText != "" {
			body += errorStyle.Render(m.errorText) + "\n\n"
		}
		body += m.customInput.View() + "\n\nEnter continues. Esc cancels."
		return body
	}
	return body + m.regionList.View() + "\n\nEnter continues. Esc/Backspace returns. Ctrl+C/q cancels."
}

func (m model) viewSlack() string {
	body := titleStyle.Render("Slack setup") + "\n\n" + strings.Join([]string{
		"1. Create an app at https://api.slack.com/apps.",
		"2. Under OAuth & Permissions, add bot scopes chat:write, channels:read, and groups:read.",
		"3. Install it to the workspace.",
		"4. Paste its Bot User OAuth Token beginning xoxb-.",
		"5. Invite the bot to the destination channel before refreshing the picker.",
	}, "\n") + "\n\n" + m.slackInput.View()
	if m.loading {
		body += "\n\n" + m.spinner.View() + " Verifying Slack access…"
	} else if m.errorText != "" {
		body += "\n\n" + errorStyle.Render(m.errorText) + "\nPress Enter to retry after correcting access or inviting the bot."
	}
	return body + "\n\nEnter verifies and refreshes channels. Esc/empty Backspace returns. Ctrl+C/q cancels."
}

func (m model) viewChannel() string {
	return fmt.Sprintf("%s\n\nWorkspace: %s\nSelect a channel the bot has joined.\n\n%s\n\nEnter continues. Esc/Backspace returns. Ctrl+C/q cancels.", titleStyle.Render("Choose Slack channel"), m.workspace, m.channelList.View())
}

func (m model) viewAlerts() string {
	schedules := []string{"rate(15 minutes)", "rate(1 hour)", "rate(1 day)"}
	lines := []string{
		fmt.Sprintf("Scan schedule: %s", cycleLabel(schedules, m.result.Schedule)),
		fmt.Sprintf("Enable realtime: %t", m.result.Realtime),
		fmt.Sprintf("Run initial scan: %t", m.result.InitialScan),
		"Continue",
	}
	for i := range lines {
		if i == m.alertField {
			lines[i] = "> " + lines[i]
		} else {
			lines[i] = "  " + lines[i]
		}
	}
	return titleStyle.Render("Alert options") + "\n\n" + strings.Join(lines, "\n") + "\n\nUp/down selects. Left/right changes schedule. Space toggles. Enter continues. Esc/Backspace returns. Ctrl+C/q cancels."
}

func (m model) viewConfirm() string {
	return fmt.Sprintf("%s\n\nAWS account: %s\nRegion: %s\nSlack channel: #%s\nScan schedule: %s\nRealtime alerts: %t\nInitial scan: %t\n\nPress Enter to deploy. Esc/Backspace returns. Ctrl+C/q cancels.", titleStyle.Render("Confirm deployment"), m.accountID, m.result.Region, m.channelName, m.result.Schedule, m.result.Realtime, m.result.InitialScan)
}

func newSelectableList(regions []string, title string, width, height int) list.Model {
	items := make([]list.Item, 0, len(regions))
	for _, region := range regions {
		items = append(items, selectableItem{value: region})
	}
	return configuredList(items, title, width, height)
}

type channelItem struct{ channel SlackChannel }

func (i channelItem) FilterValue() string { return i.channel.Name }
func (i channelItem) Title() string       { return "#" + i.channel.Name }
func (i channelItem) Description() string {
	if i.channel.IsPrivate {
		return "Private channel"
	}
	return "Public channel"
}

func newChannelList(channels []SlackChannel, width, height int) list.Model {
	items := make([]list.Item, 0, len(channels))
	for _, channel := range channels {
		items = append(items, channelItem{channel: channel})
	}
	return configuredList(items, "Choose a Slack channel", width, height)
}

func configuredList(items []list.Item, title string, width, height int) list.Model {
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = true
	result := list.New(items, delegate, max(40, width-4), max(8, height-10))
	result.Title = title
	result.SetShowStatusBar(false)
	return result
}

func nextSchedule(current string, forward bool) string {
	schedules := []string{"rate(15 minutes)", "rate(1 hour)", "rate(1 day)"}
	index := 0
	for i, schedule := range schedules {
		if schedule == current {
			index = i
			break
		}
	}
	if forward {
		return schedules[(index+1)%len(schedules)]
	}
	return schedules[(index+len(schedules)-1)%len(schedules)]
}

func cycleLabel(values []string, current string) string {
	return "< " + current + " >"
}

func keyName(key tea.KeyPressMsg) string {
	switch key.Key().Code {
	case tea.KeyEnter, tea.KeyKpEnter:
		return "enter"
	case tea.KeyEscape:
		return "esc"
	case tea.KeyBackspace:
		return "backspace"
	case tea.KeyUp:
		return "up"
	case tea.KeyDown:
		return "down"
	case tea.KeyLeft:
		return "left"
	case tea.KeyRight:
		return "right"
	case tea.KeySpace:
		return "space"
	}
	return key.String()
}
