package app_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

// Leave the two active People without a Team in the workspace so counting
// everyone in Slack would incorrectly satisfy the Minimum group size.
func setEligiblePeople(t *testing.T, h *apptest.Harness, c *apptest.Client, count int) {
	t.Helper()
	var directory []slack.Person
	for i, p := range seed.People {
		directory = append(directory, slack.Person{
			ID: p.SlackUserID, Name: p.Name, Email: p.Email, Deactivated: p.Team != "" && i >= count,
		})
	}
	h.Slack.SetPeople(directory)
	if res := c.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("sync: %d %s", res.Status, res.Body)
	}
}

func TestSnapshotEligibility(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	setEligiblePeople(t, h, c, 2)
	if res := scheduleSnapshot(c, "2027-01-11", "1"); res.Status != http.StatusBadRequest || !strings.Contains(res.Body, "at least 3 active People with a Team") {
		t.Fatalf("schedule with two eligible People: %d %s", res.Status, res.Body)
	}
	setEligiblePeople(t, h, c, 3)
	// Engineering has one direct member and two in Platform. Only the
	// sub-Team should be flagged, along with the two empty Teams.
	body := c.Get(snapshotSettings).Body
	for _, want := range []string{"3 eligible", "2 active without a Team", "Platform · 2 eligible", "Design · 0 eligible"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing eligibility information %q", want)
		}
	}
	if strings.Count(body, "data-small-team") != 3 {
		t.Error("expected three Teams below the Minimum group size")
	}
	scheduleAndOpen(t, h, c)
	waitForPage(t, c, snapshotSettings, `aria-valuetext="0 of 3"`)
	waitForDeliveries(t, h, 3)
}

func TestSnapshotRequiresReschedulingAfterPopulationDrops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opendx.db")
	t.Run("pause at send date", func(t *testing.T) {
		h := apptest.New(t, apptest.WithDatabase(path))
		c := admin(t, h)
		if res := scheduleSnapshot(c, "2027-01-11", "1"); res.Status != http.StatusSeeOther {
			t.Fatalf("schedule: %d %s", res.Status, res.Body)
		}
		setEligiblePeople(t, h, c, 2)
		h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
		waitForPage(t, c, snapshotSettings, "Reschedule required")
		waitForPage(t, c, "/", "Reschedule required", "Paused", "Review schedule")
		if len(h.Slack.Outbox()) != 0 {
			t.Fatal("kickoff sent for paused Draft")
		}
	})
	t.Run("restoring population does not resume a paused Draft", func(t *testing.T) {
		h := apptest.New(t, apptest.WithDatabase(path))
		c := admin(t, h)
		setEligiblePeople(t, h, c, 3)
		h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 12, 0, time.UTC))
		waitForPageMetrics(t, h, "opendx_scheduler_lag_seconds 12")
		// The next tick only starts after the previous opening check finished.
		h.Clock.Advance(time.Minute + time.Second)
		waitForPageMetrics(t, h, "opendx_scheduler_lag_seconds 13")
		waitForPage(t, c, snapshotSettings, "Reschedule required")
		waitForPage(t, c, "/", "Reschedule required", "Paused", "Review schedule")
		if len(h.Slack.Outbox()) != 0 {
			t.Fatal("restoring population triggered kickoff")
		}
		if res := scheduleSnapshot(c, "2027-01-18", "1"); res.Status != http.StatusSeeOther {
			t.Fatalf("reschedule: %d %s", res.Status, res.Body)
		}
		h.Clock.Set(time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC))
		waitForPage(t, c, snapshotSettings, "Open Snapshot", "Send date: 2027-01-18", `aria-valuetext="0 of 3"`)
		waitForDeliveries(t, h, 3)
	})
}
