package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const defaultSlackAPIBaseURL = "https://slack.com/api"

type slackVerifier struct {
	client  *http.Client
	baseURL string
}

// NewSlackVerifier returns a Slack Web API adapter. The client and base URL are configurable for
// tests; nil and an empty URL use http.DefaultClient and Slack's production API.
func NewSlackVerifier(client *http.Client, baseURL string) SlackVerifier {
	if client == nil {
		client = http.DefaultClient
	}
	if baseURL == "" {
		baseURL = defaultSlackAPIBaseURL
	}
	return slackVerifier{client: client, baseURL: strings.TrimRight(baseURL, "/")}
}

type slackAPIError struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
	Needed string `json:"needed"`
}

type authTestResponse struct {
	slackAPIError
	Team string `json:"team"`
}

type conversationsListResponse struct {
	slackAPIError
	Channels []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		IsPrivate  bool   `json:"is_private"`
		IsMember   bool   `json:"is_member"`
		IsArchived bool   `json:"is_archived"`
	} `json:"channels"`
	ResponseMetadata struct {
		NextCursor string `json:"next_cursor"`
	} `json:"response_metadata"`
}

func (s slackVerifier) VerifyAndListChannels(ctx context.Context, token string) (string, []SlackChannel, error) {
	var auth authTestResponse
	if err := s.request(ctx, token, "auth.test", nil, &auth); err != nil {
		return "", nil, err
	}
	if err := slackError("auth.test", auth.slackAPIError); err != nil {
		return "", nil, err
	}

	channels := make([]SlackChannel, 0)
	cursor := ""
	for {
		query := url.Values{
			"types":            {"public_channel,private_channel"},
			"exclude_archived": {"true"},
			"limit":            {"200"},
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var listed conversationsListResponse
		if err := s.request(ctx, token, "conversations.list", query, &listed); err != nil {
			return "", nil, err
		}
		if err := slackError("conversations.list", listed.slackAPIError); err != nil {
			return "", nil, err
		}
		for _, channel := range listed.Channels {
			if channel.IsMember && !channel.IsArchived {
				channels = append(channels, SlackChannel{ID: channel.ID, Name: channel.Name, IsPrivate: channel.IsPrivate})
			}
		}
		cursor = listed.ResponseMetadata.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(channels) == 0 {
		return "", nil, ErrNoJoinedChannels
	}
	sort.Slice(channels, func(i, j int) bool {
		left, right := strings.ToLower(channels[i].Name), strings.ToLower(channels[j].Name)
		if left == right {
			return channels[i].ID < channels[j].ID
		}
		return left < right
	})
	return auth.Team, channels, nil
}

func (s slackVerifier) request(ctx context.Context, token, method string, query url.Values, destination any) error {
	endpoint := s.baseURL + "/" + method
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build Slack %s request: %w", method, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("request Slack %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Slack %s returned HTTP %s", method, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(destination); err != nil {
		return fmt.Errorf("decode Slack %s response: %w", method, err)
	}
	return nil
}

func slackError(method string, response slackAPIError) error {
	if response.OK {
		return nil
	}
	message := response.Error
	if message == "" {
		message = "unknown_error"
	}
	if response.Needed != "" {
		return fmt.Errorf("Slack %s failed: %s (required scope: %s)", method, message, response.Needed)
	}
	return fmt.Errorf("Slack %s failed: %s", method, message)
}
