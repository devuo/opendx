package app_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
)

func TestScheduleRejectsPastMondayButAllowsToday(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if r := scheduleSnapshot(a, "2026-12-28", "1"); r.Status != http.StatusBadRequest {
		t.Errorf("past Monday: %d", r.Status)
	}
	s := connectMCPAdmin(t, h, activePerson(t, true))
	if res := callTool(t, s, "schedule_snapshot", map[string]any{"send_date": "2026-12-28", "weeks": 1}, nil); !res.IsError || !strings.Contains(toolText(res), "Monday") {
		t.Errorf("past Monday accepted by MCP: %q", toolText(res))
	}
	if r := scheduleSnapshot(a, "2027-01-04", "1"); r.Status != http.StatusSeeOther {
		t.Fatalf("today: %d", r.Status)
	}
	h.Clock.Advance(time.Minute)
	waitForDeliveries(t, h, countPeopleInTeams())
}

func TestQueuedDraftCannotStartAfterItsDeadline(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	closePath := snapshotClosePath(t, a)
	waitForDeliveries(t, h, countPeopleInTeams())
	if r := scheduleSnapshot(a, "2027-01-18", "1"); r.Status != http.StatusSeeOther {
		t.Fatal(r.Status)
	}
	h.Clock.Set(time.Date(2027, 1, 23, 0, 0, 0, 0, time.UTC))
	if r := a.PostForm(closePath, nil); r.Status != http.StatusSeeOther {
		t.Fatal(r.Status)
	}
	h.Clock.Advance(time.Minute)
	waitForPage(t, a, snapshotSettings, "Reschedule required")
}

func TestNudgeRejectsDateAfterCombinedRoleDelivery(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	p := seed.People[0]
	h.Slack.SetPeople([]slack.Person{{ID: p.SlackUserID, Name: p.Name, Email: p.Email, Timezone: "Pacific/Tarawa"}})
	if r := a.PostForm(snapshotSettings+"/reminders", url.Values{"frequency": {"daily"}, "delivery_time": {"09:00"}}); r.Status != http.StatusSeeOther {
		t.Fatal(r.Status)
	}
	scheduleAndOpen(t, h, a)
	n := countPeopleInTeams()
	waitForDeliveries(t, h, n)
	h.Clock.Set(time.Date(2027, 1, 11, 21, 0, 0, 0, time.UTC)) // Tuesday at 09:00 in Tarawa.
	waitForDeliveries(t, h, n+1)
	msg := h.Slack.Outbox()[n]
	if msg.Recipient != p.SlackUserID || msg.Action == nil || !strings.Contains(msg.Text, "Snapshot progress") {
		t.Fatalf("expected a combined reminder, got %+v", msg)
	}
	r := a.PostForm(nudgesPath, url.Values{"day": {"2027-01-12"}, "sender": {p.SlackUserID}, "message": {"Please answer."}})
	if r.Status != http.StatusBadRequest || !strings.Contains(r.Body, "already started") {
		t.Fatalf("partially deliverable Nudge: %d", r.Status)
	}
}

func TestMCPClosedParticipation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		finished int
	}{{"manual", 3}, {"automatic", countPeopleInTeams()}, {"suppressed", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			h := apptest.New(t)
			a := admin(t, h)
			s := connectMCPAdmin(t, h, activePerson(t, true))
			scheduleAndOpen(t, h, a)
			for _, p := range seed.People[:tc.finished] {
				finishSeededResponse(t, h, p.SlackUserID)
			}
			if tc.name != "automatic" {
				h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
				if r := a.PostForm(snapshotClosePath(t, a), nil); r.Status != http.StatusSeeOther {
					t.Fatal(r.Status)
				}
			}
			var rate struct {
				State                  string
				Responses, Respondents *int
				Teams                  []any
			}
			mustCall(t, s, "get_response_rate", nil, &rate)
			if rate.State != "Closed" || len(rate.Teams) != 0 {
				t.Fatal(rate)
			}
			if tc.name == "suppressed" {
				if rate.Responses != nil || rate.Respondents != nil {
					t.Fatal("hidden counts should be unavailable")
				}
			} else if rate.Responses == nil || rate.Respondents == nil || *rate.Responses != tc.finished || *rate.Respondents != countPeopleInTeams() {
				t.Fatalf("expected %d of %d after close", tc.finished, countPeopleInTeams())
			}
		})
	}
}

// Exercise restart through a persisted Draft and a real loopback Slack Web API.
func TestRestartRefreshesDirectoryBeforeOpening(t *testing.T) {
	for _, scenario := range []string{"missing token", "deactivation", "omitted", "expired", "empty directory", "current"} {
		t.Run(scenario, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "opendx.db")
			t.Run("prepare", func(t *testing.T) {
				h := apptest.New(t, apptest.WithDatabase(path))
				c := admin(t, h)
				setEligiblePeople(t, h, c, 3)
				if r := scheduleSnapshot(c, "2027-01-11", "1"); r.Status != http.StatusSeeOther {
					t.Fatal(r.Status)
				}
			})
			start := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
			if scenario == "expired" {
				start = start.AddDate(0, 0, 5)
			}
			clk := clock.NewFake(start)
			f := slacksim.New(clk)
			if err := f.Start("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var directory []slack.Person
			for i, p := range seed.People[:3] {
				directory = append(directory, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email, Deactivated: i == 2 && scenario == "deactivation"})
			}
			if scenario == "omitted" {
				directory = directory[:2]
			}
			if scenario != "empty directory" {
				f.SetPeople(directory)
			}
			passes := make(chan time.Time, 4)
			deps := app.Deps{
				Clock: clk, SlackIssuer: f.URL, SlackAPIURL: f.APIURL(), LogOutput: io.Discard,
				SchedulerPass: func(at time.Time) { passes <- at },
			}
			cfg := app.Config{
				Addr: "localhost:8080", DatabasePath: path, BaseURL: "https://survey.example.org",
				SessionSecret: strings.Repeat("x", 32), SlackClientID: f.ClientID, SlackClientSecret: f.ClientSecret,
			}
			if scenario == "missing token" {
				if a, err := app.New(context.Background(), cfg, deps); err == nil {
					a.Close()
					t.Fatal("missing production token accepted")
				}
			}
			cfg.SlackBotToken = f.Token
			a, err := app.New(context.Background(), cfg, deps)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			checkPass := func(wantAge string) {
				t.Helper()
				select {
				case <-passes:
				case <-time.After(5 * time.Second):
					t.Fatal("scheduler timeout")
				}
				rec := httptest.NewRecorder()
				a.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
				if !strings.Contains(rec.Body.String(), "\nopendx_directory_sync_age_seconds "+wantAge+"\n") {
					t.Fatalf("want directory age %s seconds", wantAge)
				}
			}
			if scenario == "empty directory" {
				checkPass("+Inf")
				if len(f.Messages()) != 0 {
					t.Fatal("empty Slack directory was treated as fresh")
				}
				f.SetPeople(directory)
				clk.Advance(time.Minute)
			}
			checkPass("0")
			clk.Advance(time.Minute)
			checkPass("60")
			msgs := f.Messages()
			if scenario == "expired" || scenario == "deactivation" || scenario == "omitted" {
				if len(msgs) != 0 {
					t.Fatalf("unexpected invitations: %d", len(msgs))
				}
				return
			}
			got := map[string]bool{}
			for _, msg := range msgs {
				got[msg.Recipient] = true
			}
			if len(msgs) != 3 || len(got) != 3 {
				t.Fatalf("expected one invitation per eligible Person, got %v", msgs)
			}
		})
	}
}

func TestFailedDirectoryRefreshDefersKickoffUntilNextSuccessfulPass(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	if r := scheduleSnapshot(c, "2027-01-11", "1"); r.Status != http.StatusSeeOther {
		t.Fatal(r.Status)
	}
	h.Slack.SetListError(io.ErrUnexpectedEOF)
	h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
	waitForPageMetrics(t, h, `opendx_slack_api_errors_total{method="users.list"} 1`)
	h.Clock.Advance(time.Minute)
	waitForPageMetrics(t, h, `opendx_slack_api_errors_total{method="users.list"} 2`)
	if len(h.Slack.Outbox()) != 0 || strings.Contains(c.Get(snapshotSettings).Body, "Open Snapshot") {
		t.Fatal("stale roster caused kickoff")
	}
	h.Slack.SetListError(nil)
	h.Clock.Advance(time.Minute)
	waitForDeliveries(t, h, countPeopleInTeams())
}
