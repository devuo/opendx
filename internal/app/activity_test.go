package app_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestRecentActivityListsMassSendsWithoutRecipients(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	sender := activePerson(t, true)
	// Team progress updates make Team leads get role-targeted Notifications.
	reminders := url.Values{"frequency": {"daily"}, "delivery_time": {"09:00"}, "team_frequency": {"daily"}}
	if res := a.PostForm(snapshotSettings+"/reminders", reminders); res.Status != http.StatusSeeOther {
		t.Fatalf("saving reminder settings: %d %s", res.Status, res.Body)
	}
	people := countPeopleInTeams()

	// While Slack refuses every DM, the kickoff stays unattempted and isn't listed.
	h.Slack.SetDMError(errors.New("Slack is unavailable"))
	scheduleAndOpen(t, h, a)
	waitForFailedKickoffDMs(t, h, people)
	if rows := activityRows(t, a); strings.Contains(strings.Join(rows, "\n"), "Kickoff") {
		t.Fatalf("unattempted kickoff listed: %q", rows)
	}

	h.Slack.SetDMError(nil)
	h.Clock.Set(time.Date(2027, 1, 11, 0, 5, 0, 0, time.UTC))
	waitForDeliveries(t, h, people)
	expectActivity(t, a, fmt.Sprintf("Kickoff sent to %d People", people), "2027-01-11T00:05:00Z")

	// Admins and Team leads get their reminder inside their own progress
	// Notification, which is role-targeted and stays out of Recent activity.
	reminded := sendDay(t, h, time.Date(2027, 1, 12, 10, 0, 0, 0, time.UTC), people)
	waitForMetric(t, h, `opendx_notifications_sent_total{kind="admin"}`)
	waitForMetric(t, h, `opendx_notifications_sent_total{kind="team_lead"}`)
	expectActivity(t, a, fmt.Sprintf("Reminder sent to %d People", reminded), "2027-01-12T10:00:00Z")
	expectOnlyRowAt(t, a, "2027-01-12T10:00:00Z")

	nudge := url.Values{"day": {"2027-01-14"}, "sender": {sender.SlackUserID}, "message": {"Please take a moment to respond."}}
	if res := a.PostForm(nudgesPath, nudge); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling Nudge: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 14, 17, 0, 0, 0, time.UTC))
	waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="nudge"} %d`, people))
	expectActivity(t, a, fmt.Sprintf("Nudge sent to %d People, on behalf of %s", people, sender.Name), "2027-01-14T17:00:00Z")

	// After the deadline, Team leads and Admins get their reminder inside an
	// overdue Notification instead.
	reminded = sendDay(t, h, time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC), people)
	waitForMetric(t, h, `opendx_notifications_sent_total{kind="team_overdue"}`)
	expectActivity(t, a, fmt.Sprintf("Reminder sent to %d People", reminded), "2027-01-18T10:00:00Z")
	expectOnlyRowAt(t, a, "2027-01-18T10:00:00Z")

	if res := a.PostForm(snapshotClosePath(t, a), nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close: %d %s", res.Status, res.Body)
	}
	waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="close"} %d`, len(seed.People)))
	expectActivity(t, a, fmt.Sprintf("Close message sent to %d People", len(seed.People)), "2027-01-18T10:00:00Z")
}

func TestRecentActivityShowsEachKickoffDayAtItsLatestAttempt(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	sameDay, nextDay := seed.People[1], seed.People[2]
	unavailable := errors.New("Slack is unavailable")
	h.Slack.SetDMError(unavailable, sameDay.SlackUserID, nextDay.SlackUserID)
	if res := scheduleSnapshot(a, "2027-01-11", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d %s", res.Status, res.Body)
	}
	// Simulate a fall back: 01:05 at the new offset is later than 01:55
	// at the old offset, even though its wall time is earlier.
	beforeFallback := time.FixedZone("EDT", -4*60*60)
	afterFallback := time.FixedZone("EST", -5*60*60)
	h.Clock.Set(time.Date(2027, 1, 11, 1, 55, 0, 0, beforeFallback))
	people := countPeopleInTeams()
	waitForDeliveries(t, h, people-2)
	waitForFailedKickoffDMs(t, h, 2)

	// A retry later the same day joins the day's row, which moves to the
	// latest attempt.
	h.Slack.SetDMError(unavailable, nextDay.SlackUserID)
	h.Clock.Set(time.Date(2027, 1, 11, 1, 5, 0, 0, afterFallback))
	waitForDeliveries(t, h, people-1)
	waitForFailedKickoffDMs(t, h, 3)
	expectActivity(t, a, fmt.Sprintf("Kickoff sent to %d People", people-1), "2027-01-11T06:05:00Z")

	// A retry the next day is a send of its own.
	h.Slack.SetDMError(nil)
	h.Clock.Set(time.Date(2027, 1, 12, 0, 5, 0, 0, time.UTC))
	waitForDeliveries(t, h, people)
	expectActivity(t, a, fmt.Sprintf("Kickoff sent to %d People", people-1), "2027-01-11T06:05:00Z")
	expectActivity(t, a, "Kickoff sent to 1 Person", "2027-01-12T00:05:00Z")
}

// sendDay moves the clock to a day with scheduled messages, waits for every
// Team member's DM, and returns how many of them were plain reminders. It
// counts the DMs, since the sent metric is updated after each post.
func sendDay(t *testing.T, h *apptest.Harness, at time.Time, people int) int {
	t.Helper()
	before := len(h.Slack.Outbox())
	h.Clock.Set(at)
	waitForDeliveries(t, h, before+people)
	// A plain reminder is the reminder text alone. Admins and Team leads get
	// it appended to their own Notification instead.
	reminded := 0
	for _, dm := range h.Slack.Outbox()[before:] {
		if dm.Action != nil && dm.Action.Label == "Take survey" && !strings.Contains(dm.Text, "\n\n") {
			reminded++
		}
	}
	if reminded <= 0 || reminded >= people {
		t.Fatalf("%d reminders on %s, want some but fewer than %d", reminded, at.Format(time.DateOnly), people)
	}
	return reminded
}

// expectOnlyRowAt checks that a single Recent activity row happened at at,
// so no role-targeted Notification sent then is listed.
func expectOnlyRowAt(t *testing.T, c *apptest.Client, at string) {
	t.Helper()
	var matches []string
	for _, row := range activityRows(t, c) {
		if strings.Contains(row, `datetime="`+at+`"`) {
			matches = append(matches, row)
		}
	}
	if len(matches) != 1 {
		t.Errorf("%d Recent activity rows at %s, want 1: %q", len(matches), at, matches)
	}
}

// expectActivity checks that the latest Recent activity row says what and
// shows the time it was sent.
func expectActivity(t *testing.T, c *apptest.Client, what, at string) {
	t.Helper()
	// The fake accepts the DM just before the confirmed outcome is persisted.
	waitForPage(t, c, "/", what)
	rows := activityRows(t, c)
	if len(rows) == 0 {
		t.Fatalf("Recent activity is empty, want %q", what)
	}
	for _, row := range rows {
		if !strings.Contains(row, what) {
			continue
		}
		if !strings.Contains(row, `datetime="`+at+`"`) {
			t.Errorf("activity %q at the wrong time: %s", what, row)
		}
		// Reminder and Nudge recipients are the People who haven't
		// answered, so a send never names them. Only its sender is named.
		for _, p := range seed.People {
			if (strings.Contains(row, p.Name) && !strings.Contains(what, p.Name)) || strings.Contains(row, p.SlackUserID) {
				t.Errorf("activity %q names %s: %s", what, p.Name, row)
			}
		}
		return
	}
	t.Errorf("Recent activity missing %q: %q", what, rows)
}

// activityRows returns the raw HTML of each Recent activity row, newest first.
func activityRows(t *testing.T, c *apptest.Client) []string {
	t.Helper()
	body := overviewContains(t, c, `aria-labelledby="activity-heading"`)
	_, section, _ := strings.Cut(body, `aria-labelledby="activity-heading"`)
	section, _, _ = strings.Cut(section, "</section>")
	var rows []string
	for _, row := range strings.Split(section, "<li")[1:] {
		row, _, _ = strings.Cut(row, "</li>")
		rows = append(rows, row)
	}
	return rows
}

func waitForMetric(t *testing.T, h *apptest.Harness, prefix string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(h.GetMetrics().Body, "\n"+prefix+" ") {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("missing metric %q", prefix)
}

func waitForFailedKickoffDMs(t *testing.T, h *apptest.Harness, want int) {
	t.Helper()
	const message = "opening Notification DM failed"
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Count(strings.Join(h.Logs.Lines(), "\n"), message) >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("got %d failed kickoff DMs, want %d", strings.Count(strings.Join(h.Logs.Lines(), "\n"), message), want)
}
