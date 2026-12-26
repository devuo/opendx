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

func participationValue(name string, finished, total int) string {
	return fmt.Sprintf(`aria-label="%s Participation" aria-valuetext="%d of %d"`, name, finished, total)
}

func TestAdminTracksResponsesByFrozenTeam(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)

	check := func(wants ...string) {
		t.Helper()
		page := a.Get(snapshotSettings)
		if page.Status != http.StatusOK {
			t.Fatalf("Snapshot settings: %d %s", page.Status, page.Body)
		}
		for _, want := range wants {
			if !strings.Contains(page.Body, want) {
				t.Errorf("Snapshot settings missing %q", want)
			}
		}
	}
	check(`role="progressbar"`, "Under half", participationValue("Overall", 0, 18), participationValue("Engineering", 0, 1), participationValue("Platform", 0, 6), participationValue("Product Engineering", 0, 7), participationValue("Design", 0, 4))

	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	finish, answers := prepareResponse(t, c)
	if res := c.PostForm(finish, nil); res.Status != http.StatusBadRequest {
		t.Fatalf("incomplete Response: %d %s", res.Status, res.Body)
	}
	check(participationValue("Overall", 0, 18), participationValue("Platform", 0, 6))

	newTeam := createTeam(t, a, "New Team", "")
	path := "/admin/people/" + seed.People[1].SlackUserID + "/team"
	if res := a.PostForm(path, url.Values{"team_id": {teamID(t, newTeam)}}); res.Status != http.StatusSeeOther {
		t.Fatalf("moving Respondent: %d %s", res.Status, res.Body)
	}
	for i := 0; i < 2; i++ {
		if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
			t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
		}
	}
	check(participationValue("Overall", 1, 18), participationValue("Platform", 1, 6))
	if res := c.Get(snapshotSettings); res.Status != http.StatusForbidden || strings.Contains(res.Body, "1 of 18") {
		t.Fatalf("non-Admin accessing progress: %d %s", res.Status, res.Body)
	}
}

// prepareResponse saves every step before the Last few questions and returns
// the finish form with its answers.
func prepareResponse(t *testing.T, c *apptest.Client) (string, url.Values) {
	t.Helper()
	path := surveyPath(t, c)
	page := c.Get(path)
	answers := url.Values{}
	keys := surveyDriverKeys(page.Body)
	for _, key := range keys {
		answers.Set("driver:"+key, "5")
	}
	if res := c.PostForm(surveyFormAction(t, page), answers); res.Status != http.StatusSeeOther {
		t.Fatalf("saving ratings: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote(keys[0], "Improve this Driver", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("saving Votes: %d %s", res.Status, res.Body)
	}
	skipAllocations(t, c, path)
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("saving Outcomes: %d %s", res.Status, res.Body)
	}
	last := c.Get(path)
	return surveyFormAction(t, last), firstWorkflowAnswers(last.Body)
}

func TestSnapshotCanCloseAtExactlyNinetyPercentParticipation(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	team := createTeam(t, a, "New Team", "")
	id := teamID(t, team)
	for _, person := range seed.People {
		if person.Team == "" {
			path := "/admin/people/" + person.SlackUserID + "/team"
			if res := a.PostForm(path, url.Values{"team_id": {id}}); res.Status != http.StatusSeeOther {
				t.Fatalf("assigning Respondent: %d %s", res.Status, res.Body)
			}
		}
	}
	scheduleAndOpen(t, h, a)
	closePath := snapshotClosePath(t, a)
	for _, person := range seed.People[:17] {
		finishSeededResponse(t, h, person.SlackUserID)
	}
	if res := a.PostForm(closePath, nil); res.Status != http.StatusConflict {
		t.Fatalf("manual close at 17 of 20 Responses: %d %s", res.Status, res.Body)
	}
	finishSeededResponse(t, h, seed.People[17].SlackUserID)
	const availability = "You can close this Snapshot now. Participation has reached 90%."
	waitForPage(t, a, snapshotSettings, "Open Snapshot", participationValue("Overall", 18, 20), availability)
	overviewContains(t, a, availability, "Close the Snapshot")
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("manual close at 18 of 20 Responses: %d %s", res.Status, res.Body)
	}
	waitForPage(t, a, snapshotSettings, "Closed Snapshot")
}

func finishSeededResponse(t *testing.T, h *apptest.Harness, slackID string) {
	t.Helper()
	c := h.Client()
	c.LoginAs(slackID)
	finish, answers := prepareResponse(t, c)
	if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
	}
}

func TestLastResponseClosesSnapshotBeforeDeadline(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)

	var last *apptest.Client
	var finish string
	var answers url.Values
	for _, person := range seed.People {
		if person.Team == "" {
			continue
		}
		if last != nil {
			if res := last.PostForm(finish, answers); res.Status != http.StatusSeeOther {
				t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
			}
		}
		last = h.Client()
		last.LoginAs(person.SlackUserID)
		finish, answers = prepareResponse(t, last)
	}

	closePath := snapshotClosePath(t, a)
	waitForPage(t, a, snapshotSettings, "Open Snapshot", participationValue("Overall", 17, 18))
	h.Clock.Set(time.Date(2027, 1, 13, 13, 30, 0, 0, time.UTC))
	for i := 0; i < 2; i++ {
		res := last.PostForm(finish, answers)
		if res.Status != http.StatusSeeOther {
			t.Fatalf("finishing final survey or retrying: %d %s", res.Status, res.Body)
		}
		done := last.Get(res.Header.Get("Location"))
		if done.Status != http.StatusOK || !strings.Contains(done.Body, "Your Response was recorded") {
			t.Fatalf("final Respondent's confirmation: %d %s", done.Status, done.Body)
		}
	}
	overviewContains(t, a, "closed on 13 Jan", `datetime="2027-01-13T13:30:00Z"`)
	page := a.Get(snapshotSettings)
	if page.Status != http.StatusOK || !strings.Contains(page.Body, "Closed Snapshot") || strings.Contains(page.Body, "Response progress") {
		t.Fatalf("expected closed Snapshot with no progress section (status %d)", page.Status)
	}
	if res := last.Get("/survey"); res.Status != http.StatusNotFound {
		t.Fatalf("closed Snapshot still available as active survey: %d %s", res.Status, res.Body)
	}
	waitForDeliveries(t, h, countPeopleInTeams()+len(seed.People))
	snapshotID := strings.Split(closePath, "/")[3]
	recipients := make(map[string]int)
	for _, delivery := range h.Slack.Outbox() {
		if delivery.Action != nil && delivery.Action.Label == "View results" {
			if delivery.Action.URL != h.URL+"/results/"+snapshotID {
				t.Errorf("unexpected results link for %s: %s", delivery.Recipient, delivery.Action.URL)
			}
			recipients[delivery.Recipient]++
		}
	}
	for _, person := range seed.People {
		if got := recipients[person.SlackUserID]; got != 1 {
			t.Errorf("%s received %d close Notifications, want 1", person.Name, got)
		}
	}
}

func TestResponsesReceivedMetricCountsOnlyNewResponses(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	check := func(want string) {
		t.Helper()
		res := h.GetMetrics()
		if res.Status != http.StatusOK || !strings.Contains(res.Body, "\nopendx_responses_received_total "+want+"\n") {
			t.Errorf("expected Responses received counter of %s at /metrics (status %d)", want, res.Status)
		}
	}
	finish, answers := prepareResponse(t, c)
	if res := c.PostForm(finish, nil); res.Status != http.StatusBadRequest {
		t.Fatalf("incomplete Response: %d %s", res.Status, res.Body)
	}
	check("0")

	for i := 0; i < 2; i++ {
		if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
			t.Fatalf("finishing survey or retrying: %d %s", res.Status, res.Body)
		}
		check("1")
	}
}
