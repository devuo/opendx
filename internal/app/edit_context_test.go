package app_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestAdminValidationKeepsDraft(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	check := func(res *apptest.Response, want ...string) {
		t.Helper()
		if res.Status != http.StatusBadRequest {
			t.Fatalf("expected validation error, got %d", res.Status)
		}
		for _, snippet := range append(want, `id="app-sidebar"`, `role="alert"`, "autofocus") {
			if !strings.Contains(res.Body, snippet) {
				t.Errorf("validation response missing %q", snippet)
			}
		}
	}
	check(scheduleSnapshot(a, "2027-01-12", "2"), `value="2027-01-12"`, `value="2" selected`)
	scheduleAndOpen(t, h, a)
	form := url.Values{
		"day": {"2027-01-16"}, "sender": {seed.People[0].SlackUserID}, "message": {"Draft text"},
		"override_team": {"2", ""}, "override_key": {"", "Location"}, "override_value": {"", "Berlin"},
		"override_sender":  {seed.People[1].SlackUserID, seed.People[2].SlackUserID},
		"override_message": {"Team message", "Regional message"},
	}
	check(a.PostForm(nudgesPath, form), "future weekday", "Draft text", "Team message", "Regional message", "Berlin")
	form.Set("day", "2027-01-14")
	if res := a.PostForm(nudgesPath, form); res.Status != http.StatusSeeOther {
		t.Fatalf("Nudge failed: %d", res.Status)
	}
	form.Set("message", "Keep this new draft")
	check(a.PostForm(nudgesPath, form), "already scheduled", "Keep this new draft")
}

func TestAdminRemovingOwnRoleReturnsToOverview(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	setRole := func(slackID, flag string) *apptest.Response {
		t.Helper()
		res := a.PostForm("/admin/people/"+slackID+"/admin", url.Values{"admin": {flag}})
		if res.Status != http.StatusSeeOther {
			t.Fatalf("set role: %d", res.Status)
		}
		return res
	}
	setRole(seed.People[1].SlackUserID, "true")
	res := setRole(seed.People[0].SlackUserID, "false")
	page := a.Get(res.Header.Get("Location"))
	if page.Status != http.StatusOK || !strings.Contains(page.Body, "Your Admin access was removed.") || adminNavShown(t, page.Body) {
		t.Errorf("self-removal returned %d without a member confirmation", page.Status)
	}
}

func TestResultDetailsKeepTableSelection(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	const selection = "?compare=1&filter=team%3A2"
	const origin = "?return_compare=1&return_filter=team%3A2"
	for _, kind := range []string{"workflows", "csat"} {
		path := "/results/3/" + kind
		page := c.Get(path + selection)
		m := regexp.MustCompile(`href="(` + path + `/[a-z0-9_]+)\?return_compare=1&amp;return_filter=team%3A2"`).FindStringSubmatch(page.Body)
		if m == nil {
			t.Errorf("%s missing filtered detail link", kind)
			continue
		}
		for _, suffix := range []string{"", "/breakdowns", "/comments"} {
			detail := c.Get(m[1] + suffix + origin)
			for _, want := range []string{"entire organization", path + "?compare=1&amp;filter=team%3A2", m[1] + "/breakdowns?return_compare=1&amp;return_filter=team%3A2"} {
				if !strings.Contains(detail.Body, want) {
					t.Errorf("%s%s missing %s", kind, suffix, want)
				}
			}
		}
	}
}

func TestCommentAudienceNamesTeamAtOpening(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(csatSettings, url.Values{"csat": {"ci_cd"}}); res.Status != http.StatusSeeOther {
		t.Fatal("select CSAT")
	}
	scheduleAndOpen(t, h, a)
	c := h.Client()
	who := seed.People[1]
	c.LoginAs(who.SlackUserID)
	if res := a.PostForm("/admin/people/"+who.SlackUserID+"/team", url.Values{"team_id": {"4"}}); res.Status != http.StatusSeeOther {
		t.Fatal("move Respondent")
	}
	if res := a.PostForm("/admin/teams/2/move", url.Values{"parent_id": {"4"}}); res.Status != http.StatusSeeOther {
		t.Fatal("move Team")
	}
	path := answerUntilCSAT(t, c, nil)
	for _, step := range []string{"votes", "csat"} {
		page := c.Get(path + "?step=" + step)
		for _, want := range []string{"Platform", "when the Snapshot opened", "current members", "current parent Team"} {
			if !strings.Contains(page.Body, want) {
				t.Errorf("%s missing %s", step, want)
			}
		}
	}
}
