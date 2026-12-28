package app_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestTeamLeadNotificationCombinesSnapshotProgressAndSurveyReminder(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	lead := seed.People[2]
	team := createTeam(t, a, "Core", "")
	if res := a.PostForm(team+"/lead", url.Values{"slack_user_id": {lead.SlackUserID}}); res.Status != http.StatusSeeOther {
		t.Fatal(res.Body)
	}
	if res := a.PostForm("/admin/people/"+lead.SlackUserID+"/team", url.Values{"team_id": {teamID(t, team)}}); res.Status != http.StatusSeeOther {
		t.Fatal(res.Body)
	}
	form := url.Values{"frequency": {"daily"}, "delivery_time": {"09:00"}, "team_frequency": {"daily"}, "pre_snapshot_enabled": {"on"}, "pre_snapshot_message": {"Check your Team before kickoff."}}
	if res := a.PostForm(snapshotSettings+"/reminders", form); res.Status != http.StatusSeeOther {
		t.Fatal(res.Body)
	}
	waitForPage(t, a, snapshotSettings, "Check your Team before kickoff.")
	if res := scheduleSnapshot(a, "2027-01-18", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 11, 10, 0, 0, 0, time.UTC))
	beforeKickoff := len(seed.Teams) + 1
	waitForDeliveries(t, h, beforeKickoff)
	foundPreSnapshot := false
	for _, msg := range h.Slack.Outbox() {
		if msg.Recipient == lead.SlackUserID && msg.Text == form.Get("pre_snapshot_message") && msg.Action == nil {
			foundPreSnapshot = true
		}
	}
	if !foundPreSnapshot {
		t.Fatal("missing configured pre-Snapshot message")
	}
	h.Clock.Set(time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC))
	beforeProgress := beforeKickoff + countPeopleInTeams()
	waitForDeliveries(t, h, beforeProgress)
	h.Clock.Set(time.Date(2027, 1, 19, 10, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, beforeProgress+countPeopleInTeams())

	matches := 0
	for _, msg := range h.Slack.Outbox()[beforeProgress:] {
		if msg.Recipient != lead.SlackUserID {
			continue
		}
		matches++
		if !strings.Contains(msg.Text, "Core: 0 of 1 Respondent") || !strings.Contains(msg.Text, "Please take the developer experience survey by Friday, January 22.") || msg.Action == nil {
			t.Fatalf("unexpected Team lead Notification: %+v", msg)
		}
	}
	if matches != 1 {
		t.Fatalf("Team lead received %d messages", matches)
	}
	nudge := url.Values{"day": {"2027-01-25"}, "sender": {lead.SlackUserID}, "message": {"Please answer before results are published."}}
	if res := a.PostForm(nudgesPath, nudge); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling overdue Nudge: %d %s", res.Status, res.Body)
	}
	beforeOverdue := len(h.Slack.Outbox())
	h.Clock.Set(time.Date(2027, 1, 25, 10, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, beforeOverdue+countPeopleInTeams())
	matches = 0
	for _, msg := range h.Slack.Outbox()[beforeOverdue:] {
		if msg.Recipient != lead.SlackUserID {
			continue
		}
		matches++
		if !strings.HasPrefix(msg.Text, "The deadline has passed. 1 of 1 Respondent has yet to answer.") ||
			strings.Contains(msg.Text, lead.Name) || strings.Contains(msg.Text, "Core") || strings.Contains(msg.Text, "still take the developer experience survey") ||
			!strings.HasSuffix(msg.Text, nudge.Get("message")) || msg.SenderName != lead.Name || msg.Action == nil {
			t.Fatalf("unexpected overdue alert: %+v", msg)
		}
	}
	if matches != 1 {
		t.Fatalf("Team lead received %d overdue messages", matches)
	}

	afterOverdue := len(h.Slack.Outbox())
	h.Clock.Set(time.Date(2027, 1, 26, 10, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, afterOverdue+countPeopleInTeams())
	for _, msg := range h.Slack.Outbox()[afterOverdue:] {
		if msg.Recipient == lead.SlackUserID && strings.Contains(msg.Text, "The deadline has passed") {
			t.Fatalf("Team lead received a repeated overdue alert: %+v", msg)
		}
	}
}

func TestScheduledNotificationsCoverOpenAndDraftSnapshots(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	openID := strings.Split(snapshotClosePath(t, a), "/")[3]
	kickoffs := countPeopleInTeams()
	waitForDeliveries(t, h, kickoffs)

	form := url.Values{
		"frequency": {"daily"}, "delivery_time": {"09:00"}, "team_frequency": {"daily"},
		"pre_snapshot_enabled": {"on"}, "pre_snapshot_message": {"Check your Team for the next Snapshot."},
	}
	if res := a.PostForm(snapshotSettings+"/reminders", form); res.Status != http.StatusSeeOther {
		t.Fatalf("saving delivery settings: %d %s", res.Status, res.Body)
	}
	if res := scheduleSnapshot(a, "2027-01-25", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling the next Snapshot: %d %s", res.Status, res.Body)
	}
	lead := seed.People[1]
	nudge := url.Values{"day": {"2027-01-18"}, "sender": {lead.SlackUserID}, "message": {"Please finish the current Snapshot."}}
	if res := a.PostForm(nudgesPath, nudge); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling Nudge: %d %s", res.Status, res.Body)
	}

	h.Clock.Set(time.Date(2027, 1, 12, 10, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, 2*kickoffs)
	waitForPageMetrics(t, h, `opendx_notifications_sent_total{kind="team_lead"} 3`)

	h.Clock.Set(time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC))
	waitForPageMetrics(t, h, "opendx_notifications_sent_total{kind=\"nudge\"} "+strconv.Itoa(kickoffs))
	dms := h.Slack.Outbox()[2*kickoffs:]
	if len(dms) != kickoffs {
		t.Fatalf("got %d DMs on the shared delivery day, want %d", len(dms), kickoffs)
	}
	for _, dm := range dms {
		if dm.Recipient != lead.SlackUserID {
			continue
		}
		for _, want := range []string{"6 of 6 Respondents have yet to answer", form.Get("pre_snapshot_message"), nudge.Get("message")} {
			if !strings.Contains(dm.Text, want) {
				t.Errorf("combined DM lacks %q: %+v", want, dm)
			}
		}
		if dm.Action == nil || dm.Action.URL != h.URL+"/survey/"+openID || dm.SenderName != lead.Name {
			t.Errorf("combined DM lost its Nudge sender or survey link: %+v", dm)
		}
		return
	}
	t.Fatal("Team lead received no combined DM")
}
