package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestScheduledNotificationRechecksAfterOpenDM(t *testing.T) {
	for _, change := range []string{"role removed", "recipient deactivated", "sender deactivated", "next local day", "settings changed", "closed"} {
		t.Run(change, func(t *testing.T) {
			h := apptest.New(t)
			a := admin(t, h)
			post := func(path string, values url.Values) {
				t.Helper()
				if res := a.PostForm(path, values); res.Status != http.StatusSeeOther {
					t.Fatalf("%s: %d %s", path, res.Status, res.Body)
				}
			}
			const pre = "Review the next Snapshot."
			const nudge = "Please answer this Snapshot."
			post(snapshotSettings+"/reminders", url.Values{"frequency": {"daily"}, "delivery_time": {"09:00"}, "team_frequency": {"daily"}, "pre_snapshot_enabled": {"on"}, "pre_snapshot_message": {pre}})
			scheduleAndOpen(t, h, a)
			waitForDeliveries(t, h, countPeopleInTeams())
			waitForPageMetrics(t, h, "opendx_scheduler_pass_age_seconds 0")
			start := len(h.Slack.Outbox())
			if res := scheduleSnapshot(a, "2027-01-25", "1"); res.Status != http.StatusSeeOther {
				t.Fatal(res.Status)
			}
			sender := seed.People[5]
			lead := seed.People[1]
			post(nudgesPath, url.Values{"day": {"2027-01-18"}, "sender": {sender.SlackUserID}, "message": {nudge}})
			opened, resume := h.Slack.PauseNextOpenDM()
			t.Cleanup(resume)
			h.Clock.Set(time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC))
			select {
			case <-opened:
			case <-time.After(5 * time.Second):
				t.Fatal("scheduler did not reach Slack")
			}
			switch change {
			case "role removed":
				post("/admin/teams/2/lead", url.Values{"slack_user_id": {""}})
			case "recipient deactivated":
				deactivateInSlack(t, h, lead)
			case "sender deactivated":
				deactivateInSlack(t, h, sender)
			case "next local day":
				h.Clock.Advance(24 * time.Hour)
			case "settings changed":
				post(snapshotSettings+"/reminders", url.Values{"frequency": {"off"}, "team_frequency": {"off"}, "delivery_time": {"09:00"}})
			case "closed":
				post(snapshotClosePath(t, a), nil)
			}
			resume()
			waitForPageMetrics(t, h, "opendx_scheduler_pass_age_seconds 0")
			msgs := h.Slack.Outbox()[start:]
			for _, m := range msgs {
				stale := false
				switch change {
				case "role removed":
					stale = m.Recipient == lead.SlackUserID && (strings.Contains(m.Text, pre) || strings.Contains(m.Text, "Respondents"))
				case "recipient deactivated":
					stale = m.Recipient == lead.SlackUserID
				case "sender deactivated":
					stale = m.SenderName == sender.Name || strings.Contains(m.Text, nudge)
				case "next local day":
					stale = strings.Contains(m.Text, nudge) || strings.Contains(m.Text, pre)
				case "settings changed":
					stale = strings.Contains(m.Text, pre)
				case "closed":
					stale = strings.Contains(m.Text, nudge) || (m.Action != nil && m.Action.Label == "Take survey")
				}
				if stale {
					t.Fatalf("obsolete message after %s: %+v", change, m)
				}
			}
			if change == "closed" {
				waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="close"} %d`, len(seed.People)))
				// Only the Team leads still have a pre-Snapshot DM due.
				expected := countPeopleInTeams() + len(seed.People) + len(seed.Teams)
				waitForPageMetrics(t, h, fmt.Sprintf(`opendx_slack_api_calls_total{method="conversations.open"} %d`, expected))
			}
			if change == "closed" || change == "sender deactivated" {
				found := false
				for _, m := range msgs {
					found = found || strings.Contains(m.Text, pre)
				}
				if !found {
					t.Fatal("a stale Nudge suppressed the valid Draft notification")
				}
			}
		})
	}
}
