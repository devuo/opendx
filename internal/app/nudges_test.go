package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

const nudgesPath = snapshotSettings + "/nudges"

func TestNudgeReachesOnlyRespondentsWithoutAResponse(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	waitForDeliveries(t, h, countPeopleInTeams())

	responded := seed.People[1].SlackUserID
	c := h.Client()
	c.LoginAs(responded)
	finish, answers := prepareResponse(t, c)
	if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("recording Response: %d %s", res.Status, res.Body)
	}

	sender := seed.People[0]
	form := url.Values{"day": {"2027-01-14"}, "sender": {sender.SlackUserID}, "message": {"Please take a moment to respond."}}
	if res := a.PostForm(nudgesPath, form); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling Nudge: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 14, 17, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, 2*countPeopleInTeams()-1)

	want := make(map[string]bool)
	for _, p := range seed.People {
		if p.Team != "" && p.SlackUserID != responded {
			want[p.SlackUserID] = true
		}
	}
	for _, dm := range h.Slack.Outbox()[countPeopleInTeams():] {
		if !want[dm.Recipient] || dm.SenderName != sender.Name || !matchesNudgeText(dm.Recipient, dm.Text, form.Get("message")) ||
			dm.Action == nil || !strings.Contains(dm.Action.URL, "/survey/") {
			t.Errorf("unexpected Nudge: %+v", dm)
		}
		delete(want, dm.Recipient)
	}
	if len(want) != 0 {
		t.Errorf("missing Nudges for %v", want)
	}
}

func TestNudgeOverridesTheSenderAndMessage(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	waitForDeliveries(t, h, countPeopleInTeams())

	defaultSender, teamSender, attributeSender := seed.People[0], seed.People[1], seed.People[14]
	form := url.Values{
		"day": {"2027-01-14"}, "sender": {defaultSender.SlackUserID}, "message": {"Default message"},
		"override_team": {"2", ""}, // Platform is the second seeded Team.
		"override_key":  {"", "Location"}, "override_value": {"", "Berlin"},
		"override_sender":  {teamSender.SlackUserID, attributeSender.SlackUserID},
		"override_message": {"Platform message", "Berlin message"},
	}
	if res := a.PostForm(nudgesPath, form); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling Nudge: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 14, 17, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, 2*countPeopleInTeams())
	people := make(map[string]seed.FakePerson)
	for _, p := range seed.People {
		people[p.SlackUserID] = p
	}
	for _, dm := range h.Slack.Outbox()[countPeopleInTeams():] {
		p := people[dm.Recipient]
		sender, message := defaultSender, "Default message"
		switch {
		case p.Team == "Platform":
			sender, message = teamSender, "Platform message"
		case p.Attributes["Location"] == "Berlin":
			sender, message = attributeSender, "Berlin message"
		}
		if dm.SenderName != sender.Name || !matchesNudgeText(dm.Recipient, dm.Text, message) {
			t.Errorf("Nudge for %s: got %q from %q, want %q from %q", p.Name, dm.Text, dm.SenderName, message, sender.Name)
		}
	}
}

func TestCancelledNudgeLeavesRemindersAndScheduledNudgeReplacesThem(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	count := countPeopleInTeams()
	waitForDeliveries(t, h, count)
	if res := a.PostForm(snapshotSettings+"/reminders", url.Values{"frequency": {"daily"}, "delivery_time": {"09:00"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("saving reminder settings: %d %s", res.Status, res.Body)
	}
	for day, message := range map[string]string{"2027-01-13": "Cancelled message", "2027-01-14": "Scheduled message"} {
		form := url.Values{"day": {day}, "sender": {seed.People[0].SlackUserID}, "message": {message}}
		if res := a.PostForm(nudgesPath, form); res.Status != http.StatusSeeOther {
			t.Fatalf("scheduling Nudge: %d %s", res.Status, res.Body)
		}
	}
	res := a.Get(nudgesPath)
	if res.Status != http.StatusOK || !strings.Contains(res.Body, "Cancelled message") || !strings.Contains(res.Body, "Scheduled message") {
		t.Fatalf("scheduled Nudges missing: %d %s", res.Status, res.Body)
	}
	cancelAction := regexp.MustCompile(`action="(` + nudgesPath + `/[0-9]+/cancel)"`).FindStringSubmatch(res.Body)
	if cancelAction == nil {
		t.Fatal("Cancel Nudge form missing")
	}
	cancelPath := cancelAction[1]
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	if res := c.PostForm(cancelPath, nil); res.Status != http.StatusForbidden {
		t.Fatalf("non-Admin cancellation: got %d, want 403", res.Status)
	}
	if res := a.PostForm(cancelPath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("cancelling Nudge: %d %s", res.Status, res.Body)
	}
	if res := a.Get(nudgesPath); res.Status != http.StatusOK || strings.Contains(res.Body, "Cancelled message") {
		t.Fatalf("cancelled Nudge still listed: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 13, 9, 0, 0, 0, time.UTC))
	waitForPageMetrics(t, h, reminderCountMetric(count-1))
	h.Clock.Set(time.Date(2027, 1, 14, 9, 0, 0, 0, time.UTC))
	waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="nudge"} %d`, count))
	h.Clock.Set(time.Date(2027, 1, 15, 9, 0, 0, 0, time.UTC))
	waitForPageMetrics(t, h, reminderCountMetric(2*(count-1)))
	waitForDeliveries(t, h, 4*count)
	dms := h.Slack.Outbox()
	if len(dms) != 4*count {
		t.Fatalf("got %d DMs, want %d", len(dms), 4*count)
	}
	for i, dm := range dms[count:] {
		if strings.Contains(dm.Text, "Cancelled message") || matchesNudgeText(dm.Recipient, dm.Text, "Scheduled message") != (i >= count && i < 2*count) {
			t.Errorf("unexpected DM at position %d: %+v", i+count, dm)
		}
	}
}

func matchesNudgeText(recipient, text, nudge string) bool {
	if recipient == seed.People[0].SlackUserID {
		return strings.HasPrefix(text, "Snapshot progress: ") && strings.HasSuffix(text, "\n\n"+nudge)
	}
	return text == nudge
}
