package slack

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWebAPIDirectoryAndDirectMessage(t *testing.T) {
	api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
	api.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "slack.com" || req.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("unexpected Slack request to %s", req.URL)
		}
		var payload string
		switch req.URL.Path {
		case "/api/users.list":
			if req.Method != http.MethodGet || req.URL.Query().Get("limit") != "200" {
				t.Fatalf("unexpected list request: %s %s", req.Method, req.URL)
			}
			switch cursor := req.URL.Query().Get("cursor"); cursor {
			case "":
				payload = `{"ok":true,"members":[{"id":"U1","profile":{"real_name":"Ada","email":"ada@example.com","image_192":"https://example.com/ada.png"},"tz":"Europe/Lisbon"},{"id":"UBOT","is_bot":true}],"response_metadata":{"next_cursor":"next="}}`
			case "next=":
				payload = `{"ok":true,"members":[{"id":"U2","name":"robin","deleted":true}]}`
			default:
				t.Fatalf("unexpected directory cursor %q", cursor)
			}
		case "/api/conversations.open":
			checkJSONBody(t, req, map[string]string{"users": "U1"})
			payload = `{"ok":true,"channel":{"id":"D1"}}`
		case "/api/chat.postMessage":
			checkJSONBody(t, req, map[string]string{
				"channel": "D1", "text": "Snapshot opens Monday",
				"username": "Ada", "icon_url": "https://example.com/ada.png",
			})
			payload = `{"ok":false,"error":"channel_not_found"}`
		default:
			t.Fatalf("unexpected Slack request: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})

	ctx := context.Background()
	directory, err := api.ListPeople(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(directory) != 2 || directory[0] != (Person{
		ID: "U1", Name: "Ada", Email: "ada@example.com",
		AvatarURL: "https://example.com/ada.png", Timezone: "Europe/Lisbon",
	}) || directory[1] != (Person{ID: "U2", Name: "robin", Deactivated: true}) {
		t.Fatalf("unexpected directory: %+v", directory)
	}
	channel, err := api.OpenDM(ctx, "U1")
	if err != nil || channel != "D1" {
		t.Fatalf("open DM = %q, %v", channel, err)
	}
	err = api.PostMessage(ctx, channel, Message{
		Text: "Snapshot opens Monday", SenderName: "Ada", SenderAvatarURL: "https://example.com/ada.png",
	})
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("post message error = %v", err)
	}
}

func checkJSONBody(t *testing.T, req *http.Request, want map[string]string) {
	t.Helper()
	if req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected Slack request: %s %s", req.Method, req.URL)
	}
	defer req.Body.Close()
	var body map[string]string
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body) != len(want) {
		t.Fatalf("request body = %v, want %v", body, want)
	}
	for key, value := range want {
		if body[key] != value {
			t.Errorf("request body %q = %q, want %q", key, body[key], value)
		}
	}
}

func TestWebAPIPostMessageWithLinkButton(t *testing.T) {
	const surveyURL = "https://opendx.example/survey/42"
	api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
	api.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var got struct {
			Channel  string
			Text     string
			Username string
			IconURL  string `json:"icon_url"`
			Blocks   []struct {
				Type     string
				Text     struct{ Type, Text string }
				Elements []struct {
					Type, URL, Style string
					Text             json.RawMessage
				}
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.Channel != "D1" || got.Text != "Hello &lt;@U1&gt;\n*Ready*\nDue Friday\n<"+surveyURL+"|Take survey>" ||
			got.Username != "Ada" || got.IconURL != "https://example.com/ada.png" {
			t.Fatalf("unexpected chat.postMessage payload: %+v", got)
		}
		if len(got.Blocks) != 4 || got.Blocks[0].Type != "header" || got.Blocks[0].Text.Type != "plain_text" || got.Blocks[0].Text.Text != "Hello <@U1>" ||
			got.Blocks[1].Type != "section" || got.Blocks[1].Text.Type != "mrkdwn" ||
			got.Blocks[1].Text.Text != "*Ready*" || got.Blocks[2].Type != "context" || got.Blocks[3].Type != "actions" || len(got.Blocks[3].Elements) != 1 {
			t.Fatalf("unexpected Slack blocks: %+v", got.Blocks)
		}
		button := got.Blocks[3].Elements[0]
		var label struct{ Type, Text string }
		if err := json.Unmarshal(button.Text, &label); err != nil {
			t.Fatal(err)
		}
		if button.Style != "primary" || button.Type != "button" || button.URL != surveyURL || label.Type != "plain_text" || label.Text != "Take survey" {
			t.Fatalf("unexpected Slack button: %+v", button)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"D1","ts":"1.0"}`))}, nil
	})
	err := api.PostMessage(context.Background(), "D1", Message{
		Title: "Hello <@U1>", Context: "Due Friday", Text: "*Ready*", SenderName: "Ada", SenderAvatarURL: "https://example.com/ada.png",
		Action: &LinkButton{Label: "Take survey", URL: surveyURL},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSandboxRequiresBotIdentityBeforeReadingDirectory(t *testing.T) {
	for _, extra := range []string{"", `,"bot_id":" "`, `,"bot_id":"U1"`} {
		api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
		api.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/auth.test" {
				t.Fatalf("unexpected request before bot verification: %s", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"team_id":"T1"` + extra + `}`))}, nil
		})
		if _, err := api.Sandbox(t.Context(), "T1", []string{"U1"}); err == nil {
			t.Error("accepted a token without a valid bot identity")
		}
	}
}

func TestSandboxRejectsNonDMChannel(t *testing.T) {
	api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
	api.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload string
		switch r.URL.Path {
		case "/api/auth.test":
			payload = `{"ok":true,"team_id":"T1","bot_id":"B1"}`
		case "/api/users.list":
			payload = `{"ok":true,"members":[{"id":"U1"}]}`
		case "/api/conversations.open":
			payload = `{"ok":true,"channel":{"id":"C1"}}`
		default:
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	client, err := api.Sandbox(t.Context(), "T1", []string{"U1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenDM(t.Context(), "U1"); err == nil {
		t.Fatal("accepted a non-DM channel")
	}
	if err := client.PostMessage(t.Context(), "C1", Message{Text: "test"}); err == nil {
		t.Fatal("sent to a non-DM channel")
	}
}

func TestWebAPIPostRequiresChannelAndTimestamp(t *testing.T) {
	for _, response := range []string{
		`{"ok":true}`, `{"ok":true,"channel":"D1"}`,
		`{"ok":true,"channel":"D1","ts":" "}`, `{"ok":true,"channel":"D2","ts":"1.0"}`,
	} {
		api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
		api.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		})
		err := api.PostMessage(t.Context(), "D1", Message{Text: "test"})
		if err == nil || errors.Is(err, ErrRejected) || errors.Is(err, ErrRateLimited) {
			t.Errorf("want uncertain outcome for %s, got %v", response, err)
		}
	}
}

func TestWebAPILongCombinedMessage(t *testing.T) {
	api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
	text := strings.Repeat("á", 3000) + "\n\n" + strings.Repeat("語", 3000)
	api.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Blocks []struct {
				Type string
				Text struct{ Text string }
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		var parts []string
		for _, b := range body.Blocks {
			if b.Type == "section" {
				if n := len([]rune(b.Text.Text)); n == 0 || n > 3000 {
					t.Errorf("section has %d characters", n)
				}
				parts = append(parts, b.Text.Text)
			}
		}
		if strings.Join(parts, "") != text || body.Blocks[len(body.Blocks)-1].Type != "actions" {
			t.Fatal("missing content or action")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"D1","ts":"1.0"}`))}, nil
	})
	if err := api.PostMessage(t.Context(), "D1", Message{Text: text, Action: &LinkButton{Label: "Take survey", URL: "https://opendx.example/survey/1"}}); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxRequiresAcceptedInvitations(t *testing.T) {
	api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
	members := `{"ok":true,"members":[{"id":"U1"},{"id":"U2","is_invited_user":true}]}`
	api.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/api/auth.test":
			body = `{"ok":true,"team_id":"T1","bot_id":"B1"}`
		case "/api/users.list":
			body = members
		default:
			t.Fatalf("unexpected call during preflight: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ids := []string{"U1", "U2"}
	if _, err := api.Sandbox(t.Context(), "T1", ids); err == nil {
		t.Fatal("pending invitation counted as active")
	}
	members = `{"ok":true,"members":[{"id":"U1"},{"id":"U2"}]}`
	if _, err := api.Sandbox(t.Context(), "T1", ids); err != nil {
		t.Fatalf("accepted invitation rejected: %v", err)
	}
}

func TestDirectoryRejectsIncompleteRoster(t *testing.T) {
	for _, last := range []string{
		`{"ok":false,"error":"temporary_failure"}`,
		`{"ok":true,"members":[{"id":"U2"}],"has_more":true}`,
		`{"ok":true,"members":[{"id":"U1"}]}`,
	} {
		api := NewWebAPI(DefaultAPIURL, "test-token", NewMetrics(prometheus.NewRegistry()))
		api.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			payload := last
			if req.URL.Query().Get("cursor") == "" {
				payload = `{"ok":true,"members":[{"id":"U1"}],"response_metadata":{"next_cursor":"page2"}}`
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
		})
		if got, err := api.ListPeople(t.Context()); err == nil || len(got) != 0 {
			t.Errorf("accepted partial or inconsistent directory: %s", last)
		}
	}
}
