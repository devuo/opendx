package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestClosePolicyUsesFrozenPopulationAndSerializesLastResponse(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	setEligiblePeople(t, h, a, 10)
	scheduleAndOpenForWeeks(t, h, a, "2")
	closePath := snapshotClosePath(t, a)
	waitForDeliveries(t, h, 10)
	for _, p := range seed.People[:8] {
		finishSeededResponse(t, h, p.SlackUserID)
	}
	last := h.Client()
	last.LoginAs(seed.People[9].SlackUserID)
	finish, answers := prepareResponse(t, last)

	// Only eight People still qualify today. Neither that change nor the
	// partial survey can turn eight completed Responses into 90% Participation.
	setEligiblePeople(t, h, a, 8)
	waitForPage(t, a, snapshotSettings, participationValue("Overall", 8, 10))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusConflict {
		t.Fatalf("close at 8 of 10: %d", res.Status)
	}

	// A new eligible Person would make 9/11 too low. The frozen denominator
	// stays at ten. The ninth Response permits manual close without forcing it.
	setEligiblePeople(t, h, a, 11)
	// Deactivation invalidated the browser session. Resume the saved draft
	// with a fresh session so the last POST races the actual close action.
	last.LoginAs(seed.People[9].SlackUserID)
	finishSeededResponse(t, h, seed.People[8].SlackUserID)
	waitForPage(t, a, snapshotSettings, "Open Snapshot", participationValue("Overall", 9, 10), "Participation has reached 90%.")
	start := make(chan struct{})
	var manual, automatic int
	var wg sync.WaitGroup
	wg.Go(func() { <-start; manual = a.PostForm(closePath, nil).Status })
	wg.Go(func() { <-start; automatic = last.PostForm(finish, answers).Status })
	close(start)
	wg.Wait()
	recorded := 9
	switch {
	case manual == http.StatusSeeOther && automatic == http.StatusNotFound:
	case manual == http.StatusConflict && automatic == http.StatusSeeOther:
		recorded++
	default:
		t.Fatalf("expected one winning close, got manual=%d and final Response=%d", manual, automatic)
	}
	waitForPage(t, a, snapshotSettings, "Closed Snapshot")
	waitForPageMetrics(t, h, fmt.Sprintf("opendx_responses_received_total %d", recorded))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusConflict {
		t.Fatalf("second close: %d", res.Status)
	}
	// All active People receive results, including the two without a Team.
	waitForPageMetrics(t, h, `opendx_notifications_sent_total{kind="close"} 13`)
	seen := make(map[string]bool)
	for _, dm := range h.Slack.Outbox() {
		if dm.Action != nil && dm.Action.Label == "View results" {
			if seen[dm.Recipient] {
				t.Fatal("duplicate results Notification")
			}
			seen[dm.Recipient] = true
		}
	}
	if len(seen) != 13 {
		t.Fatalf("results recipients: %d, want 13", len(seen))
	}
}

func TestClosePolicyFirstSaturdayDoesNotMoveTwoWeekDeadline(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	form := url.Values{"frequency": {"deadline_only"}, "delivery_time": {"09:00"}}
	if res := a.PostForm(snapshotSettings+"/reminders", form); res.Status != http.StatusSeeOther {
		t.Fatalf("save reminders: %d", res.Status)
	}
	scheduleAndOpenForWeeks(t, h, a, "2")
	n := countPeopleInTeams()
	waitForDeliveries(t, h, n)
	// Monday of week two, well after Earliest close but before the deadline.
	h.Clock.Set(time.Date(2027, 1, 18, 9, 0, 0, 0, time.UTC))
	waitForPage(t, a, snapshotSettings, "Open Snapshot", "5 working days have passed.", "Deadline: 2027-01-22")
	waitForDeliveries(t, h, n+1)
	if msg := h.Slack.Outbox()[n]; !strings.Contains(msg.Text, "Snapshot progress:") || strings.Contains(msg.Text, "deadline has passed") {
		t.Fatalf("unexpected second Monday Notification: %q", msg.Text)
	}
	h.Clock.Set(time.Date(2027, 1, 22, 9, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, 2*n+1)
	for _, msg := range h.Slack.Outbox()[n+1:] {
		if !strings.Contains(msg.Text, "Please take the developer experience survey today, Friday, January 22.") || strings.Contains(msg.Text, "deadline has passed") {
			t.Fatalf("wrong deadline Notification: %q", msg.Text)
		}
	}
	h.Clock.Set(time.Date(2027, 1, 25, 9, 0, 0, 0, time.UTC))
	waitForPage(t, a, "/dev/slack-outbox", "The deadline has passed. Please close the Snapshot.")
	waitForPage(t, a, snapshotSettings, "Open Snapshot")
}
