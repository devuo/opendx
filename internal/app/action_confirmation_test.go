package app_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestAdminActionsConfirmOnTheSamePage(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)

	check := func(res *apptest.Response, path, message string) {
		t.Helper()
		location := res.Header.Get("Location")
		next, err := url.Parse(location)
		if res.Status != http.StatusSeeOther || err != nil || next.Path != path {
			t.Fatalf("want redirect to %s, got %d %q", path, res.Status, location)
		}
		page := c.Get(location)
		if page.Status != http.StatusOK || !strings.Contains(page.Body, `role="status">`+message) {
			t.Errorf("%s is missing the confirmation %q", location, message)
		}
	}

	check(scheduleSnapshot(c, "2027-01-11", "1"), snapshotSettings, "Snapshot scheduled.")
	h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
	waitForPage(t, c, snapshotSettings, "Open Snapshot")

	nudge := c.PostForm(nudgesPath, url.Values{
		"day": {"2027-01-14"}, "sender": {seed.People[0].SlackUserID}, "message": {"Please take a moment to respond."},
	})
	check(nudge, nudgesPath, "Nudge scheduled.")
	cancel := regexp.MustCompile(`action="(/settings/snapshot/nudges/[0-9]+/cancel)"`).FindStringSubmatch(c.Get(nudgesPath).Body)
	if cancel == nil {
		t.Fatal("scheduled Nudge has no cancel form")
	}
	check(c.PostForm(cancel[1], nil), nudgesPath, "Nudge cancelled.")
	if _, ok := findAudit(auditLog(t, c), "Cancel Nudge", "Nudge for 2027-01-14"); !ok {
		t.Error("Audit log is missing the cancelled Nudge's date")
	}

	team := createTeam(t, c, "Confirmation Team", "")
	person := "/admin/people/" + seed.People[1].SlackUserID
	check(c.PostForm(person+"/team", url.Values{"team_id": {teamID(t, team)}}), person, "Team assignment saved.")
}
