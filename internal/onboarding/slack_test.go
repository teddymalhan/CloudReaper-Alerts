package onboarding

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSlackVerifierListsSortedJoinedChannelsAcrossPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth.test":
			if got := r.Header.Get("Authorization"); got != "Bearer xoxb-secret" {
				t.Fatalf("authorization = %q", got)
			}
			_, _ = w.Write([]byte(`{"ok":true,"team":"Example Workspace"}`))
		case "/conversations.list":
			if r.URL.Query().Get("types") != "public_channel,private_channel" || r.URL.Query().Get("exclude_archived") != "true" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			if r.URL.Query().Get("cursor") == "page-2" {
				_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C2","name":"alpha","is_member":true},{"id":"C3","name":"Closed","is_member":true,"is_private":true}],"response_metadata":{"next_cursor":""}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"channels":[{"id":"C1","name":"Zulu","is_member":true},{"id":"C4","name":"not-joined","is_member":false}],"response_metadata":{"next_cursor":"page-2"}}`))
		default:
			t.Fatalf("unexpected endpoint: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	workspace, channels, err := NewSlackVerifier(server.Client(), server.URL).VerifyAndListChannels(context.Background(), "xoxb-secret")
	if err != nil {
		t.Fatal(err)
	}
	if workspace != "Example Workspace" {
		t.Fatalf("workspace = %q", workspace)
	}
	want := []SlackChannel{{ID: "C2", Name: "alpha"}, {ID: "C3", Name: "Closed", IsPrivate: true}, {ID: "C1", Name: "Zulu"}}
	if len(channels) != len(want) {
		t.Fatalf("channels = %#v, want %#v", channels, want)
	}
	for i := range want {
		if channels[i] != want[i] {
			t.Fatalf("channels[%d] = %#v, want %#v", i, channels[i], want[i])
		}
	}
}

func TestSlackVerifierReportsActionableErrorsWithoutToken(t *testing.T) {
	for _, response := range []string{
		`{"ok":false,"error":"invalid_auth"}`,
		`{"ok":false,"error":"missing_scope","needed":"groups:read"}`,
	} {
		t.Run(response, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(response, "missing_scope") && r.URL.Path == "/auth.test" {
					_, _ = w.Write([]byte(`{"ok":true,"team":"Example"}`))
					return
				}
				_, _ = w.Write([]byte(response))
			}))
			defer server.Close()

			_, _, err := NewSlackVerifier(server.Client(), server.URL).VerifyAndListChannels(context.Background(), "xoxb-secret")
			if err == nil || !strings.Contains(err.Error(), "Slack") {
				t.Fatalf("error = %v, want actionable Slack error", err)
			}
			if strings.Contains(err.Error(), "xoxb-secret") {
				t.Fatalf("error leaks token: %v", err)
			}
		})
	}
}

func TestSlackVerifierReturnsNoChannelsCondition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth.test" {
			_, _ = w.Write([]byte(`{"ok":true,"team":"Example"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"channels":[],"response_metadata":{"next_cursor":""}}`))
	}))
	defer server.Close()

	_, _, err := NewSlackVerifier(server.Client(), server.URL).VerifyAndListChannels(context.Background(), "xoxb-secret")
	if !errors.Is(err, ErrNoJoinedChannels) {
		t.Fatalf("error = %v, want ErrNoJoinedChannels", err)
	}
}
