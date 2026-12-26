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

// admin returns a client signed in as the seeded dev Admin.
func admin(t *testing.T, h *apptest.Harness) *apptest.Client {
	t.Helper()
	c := h.Client()
	c.LoginAs(activePerson(t, true).SlackUserID)
	return c
}

var teamURL = regexp.MustCompile(`^/admin/teams/(\d+)$`)

// createTeam creates a Team through the UI and returns its page path.
func createTeam(t *testing.T, c *apptest.Client, name, parentPath string) string {
	t.Helper()
	form := url.Values{"name": {name}}
	if parentPath != "" {
		form.Set("parent_id", teamID(t, parentPath))
	}
	res := c.PostForm("/admin/teams", form)
	if res.Status != http.StatusSeeOther {
		t.Fatalf("create Team %q: status %d: %s", name, res.Status, res.Body)
	}
	loc := res.Header.Get("Location")
	if !teamURL.MatchString(loc) {
		t.Fatalf("create Team %q redirected to %q, want a Team page", name, loc)
	}
	return loc
}

func teamID(t *testing.T, path string) string {
	t.Helper()
	m := teamURL.FindStringSubmatch(path)
	if m == nil {
		t.Fatalf("%q is not a Team page", path)
	}
	return m[1]
}

// teamPath returns the "Root / Child / Team" path shown on a Team page.
var pathRe = regexp.MustCompile(`(?s)<p[^>]*data-team-path[^>]*>(.*?)</p>`)

func teamPathOf(t *testing.T, c *apptest.Client, path string) string {
	t.Helper()
	res := c.Get(path)
	if res.Status != http.StatusOK {
		t.Fatalf("GET %s: status %d", path, res.Status)
	}
	m := pathRe.FindStringSubmatch(res.Body)
	if m == nil {
		t.Fatalf("Team page %s shows no path:\n%s", path, res.Body)
	}
	return strings.Join(strings.Fields(stripTags(m[1])), " ")
}

var membersRe = regexp.MustCompile(`(?s)<ul[^>]*data-members[^>]*>(.*?)</ul>`)

// membersOf returns the member list shown on a Team page.
func membersOf(t *testing.T, c *apptest.Client, path string) string {
	t.Helper()
	m := membersRe.FindStringSubmatch(c.Get(path).Body)
	if m == nil {
		return ""
	}
	return stripTags(m[1])
}

// leadOf returns the Team lead shown on a Team page.
var leadRe = regexp.MustCompile(`(?s)data-team-lead[^>]*>(.*?)</`)

func leadOf(t *testing.T, c *apptest.Client, path string) string {
	t.Helper()
	m := leadRe.FindStringSubmatch(c.Get(path).Body)
	if m == nil {
		t.Fatalf("Team page %s shows no Team lead line", path)
	}
	return strings.TrimSpace(m[1])
}

var tagRe = regexp.MustCompile(`<[^>]+>`)

func stripTags(s string) string { return tagRe.ReplaceAllString(s, "") }

func TestAdminCreatesNestsRenamesAndMovesTeams(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)

	eng := createTeam(t, c, "Core", "")
	infra := createTeam(t, c, "Infra", eng)
	data := createTeam(t, c, "Data", "")

	if got := teamPathOf(t, c, infra); got != "Core / Infra" {
		t.Fatalf("nested Team path = %q, want %q", got, "Core / Infra")
	}

	tree := c.Get("/admin/teams")
	if tree.Status != http.StatusOK {
		t.Fatalf("GET /admin/teams: status %d", tree.Status)
	}
	for _, name := range []string{"Core", "Infra", "Data"} {
		if !strings.Contains(tree.Body, ">"+name+"<") {
			t.Errorf("Team tree doesn't show %q", name)
		}
	}

	// Rename.
	if res := c.PostForm(eng+"/rename", url.Values{"name": {"Core Engineering"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("rename: status %d: %s", res.Status, res.Body)
	}
	if got := teamPathOf(t, c, infra); got != "Core Engineering / Infra" {
		t.Fatalf("after rename, path = %q", got)
	}

	// Move under another Team.
	if res := c.PostForm(infra+"/move", url.Values{"parent_id": {teamID(t, data)}}); res.Status != http.StatusSeeOther {
		t.Fatalf("move: status %d: %s", res.Status, res.Body)
	}
	if got := teamPathOf(t, c, infra); got != "Data / Infra" {
		t.Fatalf("after move, path = %q", got)
	}

	// Move to the top level.
	if res := c.PostForm(infra+"/move", url.Values{"parent_id": {""}}); res.Status != http.StatusSeeOther {
		t.Fatalf("move to top: status %d: %s", res.Status, res.Body)
	}
	if got := teamPathOf(t, c, infra); got != "Infra" {
		t.Fatalf("after move to top level, path = %q", got)
	}
}

func TestTeamNamesMustBeUniqueAndNotEmpty(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	createTeam(t, c, "Core", "")
	other := createTeam(t, c, "Data", "")

	if res := c.PostForm("/admin/teams", url.Values{"name": {"Core"}}); res.Status != http.StatusConflict {
		t.Errorf("duplicate name: status %d, want 409", res.Status)
	}
	if res := c.PostForm("/admin/teams", url.Values{"name": {"   "}}); res.Status != http.StatusBadRequest {
		t.Errorf("blank name: status %d, want 400", res.Status)
	}
	if res := c.PostForm(other+"/rename", url.Values{"name": {"Core"}}); res.Status != http.StatusConflict {
		t.Errorf("rename to a taken name: status %d, want 409", res.Status)
	}
}

func TestMovingATeamUnderItselfOrADescendantIsRefused(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	a := createTeam(t, c, "A", "")
	b := createTeam(t, c, "B", a)
	cc := createTeam(t, c, "C", b)

	for _, target := range []string{a, b, cc} {
		res := c.PostForm(a+"/move", url.Values{"parent_id": {teamID(t, target)}})
		if res.Status != http.StatusConflict {
			t.Errorf("move A under %s: status %d, want 409", target, res.Status)
		}
		if !strings.Contains(res.Body, "can&#39;t be moved under itself or one of its sub-Teams") {
			t.Errorf("move A under %s: refusal doesn't explain why:\n%s", target, res.Body)
		}
	}
	if got := teamPathOf(t, c, cc); got != "A / B / C" {
		t.Fatalf("tree changed after refused moves: path = %q", got)
	}
}

func TestDeletingANonEmptyTeamIsRefused(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	parent := createTeam(t, c, "Parent", "")
	child := createTeam(t, c, "Child", parent)

	// A Team with a sub-Team can't be deleted.
	if res := c.PostForm(parent+"/delete", nil); res.Status != http.StatusConflict {
		t.Fatalf("delete Team with sub-Team: status %d, want 409", res.Status)
	}

	// A Team with a member can't be deleted.
	who := seed.People[19]
	if res := c.PostForm("/admin/people/"+who.SlackUserID+"/team", url.Values{"team_id": {teamID(t, child)}}); res.Status != http.StatusSeeOther {
		t.Fatalf("assign: status %d: %s", res.Status, res.Body)
	}
	if res := c.PostForm(child+"/delete", nil); res.Status != http.StatusConflict {
		t.Fatalf("delete Team with a member: status %d, want 409", res.Status)
	}
	if res := c.Get(child); res.Status != http.StatusOK {
		t.Fatalf("refused delete removed the Team: status %d", res.Status)
	}

	// Once empty, it can be deleted, and then its parent too.
	c.PostForm("/admin/people/"+who.SlackUserID+"/team", url.Values{"team_id": {""}})
	if res := c.PostForm(child+"/delete", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("delete empty Team: status %d: %s", res.Status, res.Body)
	}
	if res := c.Get(child); res.Status != http.StatusNotFound {
		t.Fatalf("deleted Team page: status %d, want 404", res.Status)
	}
	if res := c.PostForm(parent+"/delete", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("delete now-empty parent: status %d: %s", res.Status, res.Body)
	}
}

func TestAdminSetsAndClearsTeamLead(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	team := createTeam(t, c, "Core", "")
	lead := seed.People[18]

	if res := c.PostForm(team+"/lead", url.Values{"slack_user_id": {lead.SlackUserID}}); res.Status != http.StatusSeeOther {
		t.Fatalf("set lead: status %d: %s", res.Status, res.Body)
	}
	if got := leadOf(t, c, team); got != lead.Name {
		t.Fatalf("Team lead = %q, want %q", got, lead.Name)
	}

	// An unknown Person can't be the Team lead.
	if res := c.PostForm(team+"/lead", url.Values{"slack_user_id": {"UNKNOWN"}}); res.Status != http.StatusBadRequest {
		t.Fatalf("unknown lead: status %d, want 400", res.Status)
	}

	if res := c.PostForm(team+"/lead", url.Values{"slack_user_id": {""}}); res.Status != http.StatusSeeOther {
		t.Fatalf("clear lead: status %d: %s", res.Status, res.Body)
	}
	if got := leadOf(t, c, team); got != "No Team lead" {
		t.Fatalf("Team lead = %q after clearing, want none", got)
	}
}

func TestAdminAssignsPersonToTeam(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	core := createTeam(t, c, "Core", "")
	data := createTeam(t, c, "Data", "")
	who := seed.People[19]
	personPage := "/admin/people/" + who.SlackUserID

	if res := c.PostForm(personPage+"/team", url.Values{"team_id": {teamID(t, core)}}); res.Status != http.StatusSeeOther {
		t.Fatalf("assign: status %d: %s", res.Status, res.Body)
	}
	if !strings.Contains(membersOf(t, c, core), who.Name) {
		t.Fatalf("Core doesn't list %s as a member", who.Name)
	}

	// A Person belongs to one Team: assigning again moves them.
	c.PostForm(personPage+"/team", url.Values{"team_id": {teamID(t, data)}})
	if strings.Contains(membersOf(t, c, core), who.Name) {
		t.Fatalf("%s is still in Core after moving to Data", who.Name)
	}
	if !strings.Contains(membersOf(t, c, data), who.Name) {
		t.Fatalf("Data doesn't list %s", who.Name)
	}
	people := c.Get("/admin/people")
	if !regexp.MustCompile(regexp.QuoteMeta(who.Name) + `(?s:.*?)Data`).MatchString(people.Body) {
		t.Fatalf("People list doesn't show %s in Data:\n%s", who.Name, people.Body)
	}

	if res := c.PostForm(personPage+"/team", url.Values{"team_id": {"999999"}}); res.Status != http.StatusBadRequest {
		t.Fatalf("assign to unknown Team: status %d, want 400", res.Status)
	}
	if res := c.PostForm("/admin/people/UNKNOWN/team", url.Values{"team_id": {teamID(t, data)}}); res.Status != http.StatusNotFound {
		t.Fatalf("assign unknown Person: status %d, want 404", res.Status)
	}
}

func TestAdminSetsHRAttributes(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	who := seed.People[19]
	personPage := "/admin/people/" + who.SlackUserID

	attr := func(key, value string) *apptest.Response {
		t.Helper()
		return c.PostForm(personPage+"/attributes", url.Values{"key": {key}, "value": {value}})
	}
	hasAttr := func(key, value string) bool {
		t.Helper()
		re := regexp.MustCompile(`data-attribute="` + regexp.QuoteMeta(key) + `"[^>]*>(?s:.*?)` + regexp.QuoteMeta(value) + `<`)
		return re.MatchString(c.Get(personPage).Body)
	}

	if res := attr("Level", "Senior"); res.Status != http.StatusSeeOther {
		t.Fatalf("set Level: status %d: %s", res.Status, res.Body)
	}
	attr("Location", "Lisbon")
	if !hasAttr("Level", "Senior") || !hasAttr("Location", "Lisbon") {
		t.Fatalf("Person page doesn't show the HR Attributes:\n%s", c.Get(personPage).Body)
	}

	// Setting a key again replaces its value.
	attr("Level", "Staff")
	if !hasAttr("Level", "Staff") || hasAttr("Level", "Senior") {
		t.Fatalf("Level wasn't replaced:\n%s", c.Get(personPage).Body)
	}

	// An empty value removes the Attribute.
	attr("Location", "")
	if strings.Contains(c.Get(personPage).Body, `data-attribute="Location"`) {
		t.Fatalf("Location still shown after clearing it")
	}

	if res := attr("  ", "x"); res.Status != http.StatusBadRequest {
		t.Fatalf("blank key: status %d, want 400", res.Status)
	}
}

func TestNonAdminsCantChangeTeams(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	team := createTeam(t, adm, "Core", "")
	other := createTeam(t, adm, "Data", "")

	c := h.Client()
	who := activePerson(t, false)
	c.LoginAs(who.SlackUserID)

	if home := c.Get("/"); adminNavShown(t, home.Body) || strings.Contains(home.Body, `href="/admin/teams"`) {
		t.Errorf("the navigation links non-Admins to Team management")
	}
	if home := adm.Get("/"); !navHas(t, home.Body, "/admin/teams") || !navHas(t, home.Body, "/admin/people") {
		t.Errorf("the navigation doesn't link Admins to Teams and People")
	}

	pp := "/admin/people/" + who.SlackUserID
	requests := []struct {
		method, path string
		form         url.Values
	}{
		{"GET", "/admin/teams", nil},
		{"GET", team, nil},
		{"GET", "/admin/people", nil},
		{"GET", pp, nil},
		{"POST", "/admin/teams", url.Values{"name": {"Sneaky"}}},
		{"POST", team + "/rename", url.Values{"name": {"Renamed"}}},
		{"POST", team + "/move", url.Values{"parent_id": {teamID(t, other)}}},
		{"POST", team + "/lead", url.Values{"slack_user_id": {who.SlackUserID}}},
		{"POST", other + "/delete", nil},
		{"POST", pp + "/team", url.Values{"team_id": {teamID(t, team)}}},
		{"POST", pp + "/attributes", url.Values{"key": {"Level"}, "value": {"Principal"}}},
	}
	signedOut := h.Client()
	for _, r := range requests {
		var res, anon *apptest.Response
		if r.method == "GET" {
			res, anon = c.Get(r.path), signedOut.Get(r.path)
		} else {
			res, anon = c.PostForm(r.path, r.form), signedOut.PostForm(r.path, r.form)
		}
		if res.Status != http.StatusForbidden {
			t.Errorf("non-Admin %s %s: status %d, want 403", r.method, r.path, res.Status)
		}
		if anon.Status != http.StatusForbidden {
			t.Errorf("signed-out %s %s: status %d, want 403", r.method, r.path, anon.Status)
		}
	}

	// Nothing changed.
	if got := teamPathOf(t, adm, team); got != "Core" {
		t.Errorf("Team path = %q after non-Admin requests, want Core", got)
	}
	if leadOf(t, adm, team) != "No Team lead" || strings.Contains(membersOf(t, adm, team), who.Name) {
		t.Errorf("non-Admin changed the Team lead or membership")
	}
	if res := adm.Get(other); res.Status != http.StatusOK {
		t.Errorf("non-Admin deleted a Team")
	}
	if strings.Contains(adm.Get("/admin/teams").Body, "Sneaky") {
		t.Errorf("non-Admin created a Team")
	}
	if strings.Contains(adm.Get(pp).Body, "Principal") {
		t.Errorf("non-Admin set an HR Attribute")
	}
}

func TestSeedBuildsATeamTree(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	tree := c.Get("/admin/teams").Body
	for _, team := range seed.Teams {
		if !strings.Contains(tree, ">"+team.Name+"<") {
			t.Errorf("seeded Team %q not in the tree", team.Name)
		}
	}
}

func TestTeamPagesShowLiveParticipationInTheTree(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	scheduleAndOpen(t, h, c)

	respondent := h.Client()
	respondent.LoginAs(seed.People[1].SlackUserID)
	finish, answers := prepareResponse(t, respondent)
	if res := respondent.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("finish survey: %d", res.Status)
	}

	overview := c.Get("/").Body
	teamLink := func(name string) string {
		t.Helper()
		row := overviewTeamRow(t, overview, name)
		match := regexp.MustCompile(`href="(/admin/teams/\d+)"[^>]*>` + name + `</a>`).FindStringSubmatch(row)
		if match == nil {
			t.Fatalf("Overview does not link to %s", name)
		}
		return match[1]
	}
	engineering, platform := teamLink("Engineering"), teamLink("Platform")
	for _, path := range []string{"/admin/teams", engineering} {
		res := c.Get(path)
		if res.Status != http.StatusOK {
			t.Fatalf("GET %s: %d", path, res.Status)
		}
		found := false
		for _, row := range strings.Split(res.Body, "</li>") {
			if strings.Contains(row, `href="`+platform+`"`) && strings.Contains(row, ">Platform</a>") {
				found = true
				for _, want := range []string{"└", "Ben Okafor", "6 People", "16%", "1/6", "Under half"} {
					if !strings.Contains(row, want) {
						t.Errorf("%s: Platform row is missing %q", path, want)
					}
				}
				break
			}
		}
		if !found {
			t.Errorf("%s: no Platform row links to %s", path, platform)
		}
		if !strings.Contains(res.Body, "1/14") {
			t.Errorf("%s: Engineering is missing Participation rolled up from its sub-Teams", path)
		}
	}
	if body := c.Get(platform).Body; !strings.Contains(body, "1/6") || !strings.Contains(body, "6 People") {
		t.Error("Platform's own page is missing its People count or Participation")
	}

	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := c.PostForm(snapshotClosePath(t, c), nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d", res.Status)
	}
	for _, path := range []string{"/admin/teams", engineering, platform} {
		res := c.Get(path)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, ">Hidden<") ||
			strings.Contains(res.Body, `aria-label="Platform Participation"`) {
			t.Errorf("%s: closed Snapshot should hide Participation with fewer than three Responses", path)
		}
	}
}
