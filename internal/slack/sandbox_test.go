package slack_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
	"github.com/prometheus/client_golang/prometheus"
)

func TestSandboxClientOnlyAllowsTestWorkspaceAndSelectedDMs(t *testing.T) {
	ctx := context.Background()
	s := slacksim.New(clock.Real{})
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetPeople([]slack.Person{{ID: "U1", Name: "Allowed"}, {ID: "U2", Name: "Other"}, {ID: "U3", Name: "Inactive", Deactivated: true}})
	api := slack.NewWebAPI(s.APIURL(), s.Token, slack.NewMetrics(prometheus.NewRegistry()))
	if _, err := api.Sandbox(ctx, "TOTHER", []string{"U1"}); err == nil {
		t.Fatal("wrong workspace allowed")
	}
	if requests := s.Requests(); len(requests) != 1 || requests[0].Method != "auth.test" {
		t.Fatalf("unexpected requests on workspace mismatch: %+v", requests)
	}
	for _, users := range [][]string{nil, {"U1", "U1"}, {"U1,U2"}, {"U9"}, {"U3"}} {
		if _, err := api.Sandbox(ctx, slacksim.TeamID, users); err == nil {
			t.Errorf("accepted invalid roster %q", users)
		}
	}
	sandbox, err := api.Sandbox(ctx, slacksim.TeamID, []string{"U1"})
	if err != nil {
		t.Fatal(err)
	}
	directory, err := sandbox.ListPeople(ctx)
	if err != nil || len(directory) != 1 || directory[0].ID != "U1" {
		t.Fatalf("directory: %v %v", directory, err)
	}
	for _, r := range s.Requests() {
		if r.Method != "auth.test" && r.Method != "users.list" {
			t.Fatal("preflight attempted a message")
		}
	}
	if _, err := sandbox.OpenDM(ctx, "U2"); err == nil {
		t.Fatal("unlisted recipient allowed")
	}
	if err := sandbox.PostMessage(ctx, "DU2", slack.Message{Text: "test"}); err == nil {
		t.Fatal("unlisted channel allowed")
	}
	channel, err := sandbox.OpenDM(ctx, "U1")
	if err != nil {
		t.Fatal(err)
	}
	if err := sandbox.PostMessage(ctx, channel, slack.Message{Text: "rehearsal"}); err != nil {
		t.Fatal(err)
	}
	if sent := s.Messages(); len(sent) != 1 || sent[0].Recipient != "U1" || sent[0].Text != "[OpenDX QA] rehearsal" {
		t.Fatalf("wrong recipients: %v", sent)
	}

	msg := slack.Message{Text: "Test invitation", Action: &slack.LinkButton{Label: "Take survey", URL: "https://qa.example.org/survey/1"}}
	if err := sandbox.PostMessage(ctx, channel, msg); err != nil {
		t.Fatal(err)
	}
	requests := s.Requests()
	var body struct {
		Text   string
		Blocks []struct {
			Type string
			Text struct{ Text string }
		}
	}
	if err := json.Unmarshal([]byte(requests[len(requests)-1].Body), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.Text, "[OpenDX QA] Test invitation") || len(body.Blocks) == 0 || body.Blocks[0].Type != "section" || body.Blocks[0].Text.Text != "[OpenDX QA] Test invitation" {
		t.Fatal("missing QA label on Slack fallback text or Block Kit section")
	}
	msg.Title = "Your Snapshot is open"
	if err := sandbox.PostMessage(ctx, channel, msg); err != nil {
		t.Fatal(err)
	}
	requests = s.Requests()
	if err := json.Unmarshal([]byte(requests[len(requests)-1].Body), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.Text, "[OpenDX QA] Your Snapshot is open") || len(body.Blocks) == 0 || body.Blocks[0].Type != "header" || body.Blocks[0].Text.Text != "[OpenDX QA] Your Snapshot is open" {
		t.Fatal("missing QA label on Slack fallback text or header")
	}
	s.SetPeople([]slack.Person{{ID: "U1", Deactivated: true}})
	if _, err := sandbox.ListPeople(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sandbox.PostMessage(ctx, channel, msg); err == nil {
		t.Fatal("posted to a deactivated recipient after directory refresh")
	}
	if len(s.Messages()) != 3 {
		t.Fatal("unexpected DM count")
	}
}
