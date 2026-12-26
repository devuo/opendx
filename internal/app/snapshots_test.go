package app_test

import (
	"net/http"
	"net/url"
	"regexp"

	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
)

const snapshotSettings = "/settings/snapshot"

func scheduleSnapshot(c *apptest.Client, date, weeks string) *apptest.Response {
	return c.PostForm(snapshotSettings+"/schedule", url.Values{"send_date": {date}, "weeks": {weeks}})
}

func TestSnapshotScheduling(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	for _, tc := range []struct{ date, weeks string }{
		{"2027-01-12", "1"}, {"2027-01-11", "3"}, {"invalid", "2"},
	} {
		if res := scheduleSnapshot(c, tc.date, tc.weeks); res.Status != http.StatusBadRequest {
			t.Fatalf("schedule %v: got %d, want 400", tc, res.Status)
		}
	}
	for _, tc := range []struct{ weeks, deadline string }{
		{"1", "2027-01-15"}, {"2", "2027-01-22"},
	} {
		if res := scheduleSnapshot(c, "2027-01-11", tc.weeks); res.Status != http.StatusSeeOther {
			t.Fatalf("schedule: %d %s", res.Status, res.Body)
		}
		body := c.Get(snapshotSettings).Body
		for _, want := range []string{"Draft", "7 days remaining", tc.deadline} {
			if !strings.Contains(body, want) {
				t.Errorf("Snapshot settings missing %q", want)
			}
		}
	}
}

var populationList = regexp.MustCompile(`(?s)<ul[^>]*data-snapshot-population[^>]*>(.*?)</ul>`)

func TestSnapshotPopulationIncludesOnlyActivePeopleInTeams(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	workspace := make([]slack.Person, 0, len(seed.People))
	for i, p := range seed.People {
		workspace = append(workspace, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email, Deactivated: i == 1})
	}
	if res := scheduleSnapshot(c, "2027-01-11", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d %s", res.Status, res.Body)
	}
	h.Slack.SetPeople(workspace)
	if res := c.PostForm("/admin/people/sync", url.Values{}); res.Status != http.StatusSeeOther {
		t.Fatalf("sync: %d %s", res.Status, res.Body)
	}
	match := populationList.FindStringSubmatch(c.Get(snapshotSettings).Body)
	if match == nil {
		t.Fatal("Snapshot population list missing")
	}
	for i, p := range seed.People {
		if got, want := strings.Contains(match[1], p.Name), i != 1 && p.Team != ""; got != want {
			t.Errorf("population contains %s: got %t, want %t", p.Name, got, want)
		}
	}
}

func TestSnapshotOpensOnSendDateAndFreezesQuestionsAndPopulation(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	for path, values := range map[string]url.Values{
		"/settings/organization":      {"organization_name": {"Original Company"}},
		snapshotSettings + "/drivers": {"driver": {"documentation"}},
	} {
		if res := c.PostForm(path, values); res.Status != http.StatusSeeOther {
			t.Fatalf("POST %s: %d %s", path, res.Status, res.Body)
		}
	}
	if res := scheduleSnapshot(c, "2027-01-11", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 10, 23, 59, 0, 0, time.UTC))
	if body := c.Get(snapshotSettings).Body; strings.Contains(body, "Open Snapshot") {
		t.Fatal("Snapshot opened before the send date")
	}
	h.Clock.Advance(time.Minute)
	waitForPage(t, c, snapshotSettings, "Open Snapshot")
	checkCopy := func() {
		t.Helper()
		body := c.Get(snapshotSettings).Body
		_, frozen, ok := strings.Cut(body, "Open Snapshot")
		frozen, _, _ = strings.Cut(frozen, "</section>")
		for _, want := range []string{"At Original Company, when I need", "Very often", "Ben Okafor · Platform"} {
			if !ok || !strings.Contains(frozen, want) {
				t.Errorf("Open Snapshot missing %q", want)
			}
		}
		for _, unwanted := range []string{"Ben Okafor · New Team", "Updated Company", "Faster feedback on code changes"} {
			if strings.Contains(frozen, unwanted) {
				t.Errorf("Open Snapshot contains %q", unwanted)
			}
		}
	}
	checkCopy()

	newTeam := createTeam(t, c, "New Team", "")
	for path, values := range map[string]url.Values{
		"/admin/people/" + seed.People[1].SlackUserID + "/team": {"team_id": {teamID(t, newTeam)}},
		"/settings/organization":                                {"organization_name": {"Updated Company"}},
		snapshotSettings + "/drivers":                           {"driver": {"feedback_loop"}},
	} {
		if res := c.PostForm(path, values); res.Status != http.StatusSeeOther {
			t.Fatalf("POST %s: %d %s", path, res.Status, res.Body)
		}
	}
	checkCopy()
}

func TestTwoWeekSnapshotCanCloseAfterFirstFriday(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	scheduleAndOpenForWeeks(t, h, c, "2")
	waitForPage(t, c, snapshotSettings, "Deadline: 2027-01-22")

	closePath := snapshotClosePath(t, c)
	h.Clock.Set(time.Date(2027, 1, 15, 23, 59, 59, 0, time.UTC))
	if res := c.PostForm(closePath, url.Values{}); res.Status != http.StatusConflict {
		t.Fatalf("close before five working days: %d %s", res.Status, res.Body)
	}
	h.Clock.Advance(time.Second)
	if res := c.PostForm(closePath, url.Values{}); res.Status != http.StatusSeeOther {
		t.Fatalf("close after five working days: %d %s", res.Status, res.Body)
	}
	waitForPage(t, c, snapshotSettings, "Closed Snapshot")
}

func scheduleAndOpen(t *testing.T, h *apptest.Harness, c *apptest.Client) {
	t.Helper()
	scheduleAndOpenForWeeks(t, h, c, "1")
}

func scheduleAndOpenForWeeks(t *testing.T, h *apptest.Harness, c *apptest.Client, weeks string) {
	t.Helper()
	if res := scheduleSnapshot(c, "2027-01-11", weeks); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
	waitForPage(t, c, snapshotSettings, "Open Snapshot")
}

var closeAction = regexp.MustCompile(`action="(/settings/snapshot/[0-9]+/close)"`)

func snapshotClosePath(t *testing.T, c *apptest.Client) string {
	t.Helper()
	match := closeAction.FindStringSubmatch(c.Get(snapshotSettings).Body)
	if match == nil {
		t.Fatal("Open Snapshot has no close form")
	}
	return match[1]
}

func TestSecondSnapshotWaitsForOpenSnapshotToClose(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	scheduleAndOpen(t, h, c)
	firstClosePath := snapshotClosePath(t, c)
	if res := scheduleSnapshot(c, "2027-01-18", "2"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule second Snapshot: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC))
	waitForPage(t, c, snapshotSettings, "Draft · 0 days remaining", "2027-01-29", "Open Snapshot", firstClosePath)

	if res := c.PostForm(firstClosePath, url.Values{}); res.Status != http.StatusSeeOther {
		t.Fatalf("close first Snapshot: %d %s", res.Status, res.Body)
	}
	h.Clock.Advance(time.Minute)
	waitForPage(t, c, snapshotSettings, "Open Snapshot", "Send date: 2027-01-18")
	if secondClosePath := snapshotClosePath(t, c); secondClosePath == firstClosePath {
		t.Fatal("second Snapshot reused first Snapshot's close action")
	}
	if res := c.PostForm(firstClosePath, url.Values{}); res.Status != http.StatusConflict {
		t.Fatalf("retrying the first close: %d %s", res.Status, res.Body)
	}
}

func TestSnapshotManagementRequiresAdmin(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(activePerson(t, false).SlackUserID)
	for path, res := range map[string]*apptest.Response{
		"settings": c.Get(snapshotSettings),
		"schedule": scheduleSnapshot(c, "2027-01-11", "1"),
		"close":    c.PostForm(snapshotSettings+"/1/close", url.Values{}),
	} {
		if res.Status != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", path, res.Status)
		}
	}
}
