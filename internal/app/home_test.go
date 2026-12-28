package app_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

func TestHomeShowsAdminsWhatNeedsAttention(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[0].SlackUserID)

	overviewContains(t, c,
		"Schedule the next Snapshot", "People have no Team", "Experience Index", "Recent activity",
		"17 of 18", `href="/admin/audit"`, `href="/settings/snapshot"`, "Signed in as",
		"Experience Index up +8.5 since the comparison Snapshot",
		"Participation down −6 pts since the comparison Snapshot",
		"Badges show the change since", "closed on 25 Dec",
	)
	if other := c.Get("/?layout=topbar"); other.Status != http.StatusOK ||
		!strings.Contains(other.Body, `aria-labelledby="timeline-heading"`) {
		t.Fatal("legacy layout query changed Overview")
	}

}

func TestOverviewLinksToPeopleWithoutATeam(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	const filtered = "/admin/people?team=none"
	body := overviewContains(t, c, `href="/admin/people?team=none"`)
	for _, label := range []string{"Assign Teams", "2 People without a Team"} {
		if !regexp.MustCompile(`<a[^>]*href="` + regexp.QuoteMeta(filtered) + `"[^>]*>\s*` + label + `\s*</a>`).MatchString(body) {
			t.Errorf("Overview missing the %q link", label)
		}
	}
	page := c.Get(filtered)
	if page.Status != http.StatusOK {
		t.Fatalf("filtered People status = %d", page.Status)
	}
	all := c.Get("/admin/people").Body
	for _, p := range seed.People {
		link := `href="/admin/people/` + p.SlackUserID + `"`
		if strings.Contains(page.Body, link) != (p.Team == "") {
			t.Errorf("filtered People visibility for %s (Team %q) is wrong", p.Name, p.Team)
		}
		if !strings.Contains(all, link) {
			t.Errorf("unfiltered People is missing %s", p.Name)
		}
	}
}

func TestHomeHidesAdminSummaryFromOthers(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	home := c.Get("/")
	for _, unwanted := range []string{"Needs attention", "Recent activity", "teambars-heading", ">Manage</p>", `href="/admin/audit"`, "People have no Team"} {
		if strings.Contains(home.Body, unwanted) {
			t.Errorf("non-Admin home shows %q", unwanted)
		}
	}
	if !strings.Contains(home.Body, "Latest results") {
		t.Error("non-Admin home doesn't show the latest results")
	}
}

func TestOverviewRunningAndClosed(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	scheduleAndOpen(t, h, c)
	const earliestClose = "You can close this Snapshot on 16 Jan 2027, after 5 working days"
	body := overviewContains(t, c, "<title>Overview · OpenDX</title>", "Responses are due by 15 Jan", earliestClose, "Open · 0%", "Experience Index", "Under half", "Previous Snapshot Participation", "Participation down −6 pts since the comparison Snapshot")
	if strings.Contains(body, "Close the Snapshot") {
		t.Error("Needs attention shows a close action before the Snapshot is eligible")
	}
	waitForPage(t, c, snapshotSettings, earliestClose)
	h.Clock.Set(time.Date(2027, 1, 18, 12, 0, 0, 0, time.UTC))
	overviewContains(t, c, "The Snapshot of 11 Jan is still open. The deadline passed on 15 Jan.", "You can close this Snapshot now. 5 working days have passed.", `href="/settings/snapshot#close"`)
	if page := c.Get(snapshotSettings + "#close"); !strings.Contains(page.Body, `id="close"`) {
		t.Error("Snapshot settings is missing the close anchor")
	}
	waitForPage(t, c, snapshotSettings, "You can close this Snapshot now. 5 working days have passed.")
	res := c.PostForm(snapshotClosePath(t, c), nil)
	if res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("close redirect = %d %q", res.Status, res.Header.Get("Location"))
	}
	overviewContains(t, c, "closed on 18 Jan", "Schedule the next Snapshot", "Results published")
	if _, ok := findAudit(auditLog(t, c), "Close Snapshot", "Snapshot of 2027-01-11"); !ok {
		t.Error("Audit log is missing the closed Snapshot's send date")
	}
	if res := scheduleSnapshot(c, "2027-01-25", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule next: %d", res.Status)
	}
	overviewContains(t, c, "closed on 18 Jan", "Next Snapshot sends on 25 Jan")
}

func overviewContains(t *testing.T, c *apptest.Client, wants ...string) string {
	t.Helper()
	res := c.Get("/")
	if res.Status != http.StatusOK {
		t.Fatalf("Overview status = %d", res.Status)
	}
	for _, want := range wants {
		if !strings.Contains(res.Body, want) {
			t.Errorf("Overview missing %q", want)
		}
	}
	return res.Body
}

func TestOverviewBeforeFirstSnapshot(t *testing.T) {
	h := apptest.New(t, apptest.WithoutSeed(), withBootstrapAdmin("founder@example.com"))
	c := h.Client()
	if r := c.SignInWithSlack(apptest.SlackIdentity{UserID: "UFOUNDER1", TeamID: "T0000001", Name: "Fran Founder", Email: "founder@example.com", EmailVerified: true}); r.Status != http.StatusSeeOther {
		t.Fatalf("sign-in: %d %s", r.Status, r.Body)
	}
	overviewContains(t, c, "No Snapshot has been sent yet.", "Schedule the first Snapshot", `href="/settings/snapshot#schedule"`)
	if page := c.Get(snapshotSettings + "#schedule"); !strings.Contains(page.Body, `id="schedule"`) {
		t.Error("Snapshot settings is missing the schedule anchor")
	}
	if r := scheduleSnapshot(c, "2027-01-11", "1"); r.Status != http.StatusBadRequest {
		t.Fatalf("scheduled without any Team: %d", r.Status)
	}
	h.Slack.SetPeople([]slack.Person{
		{ID: "USECOND", Name: "Second", Email: "second@example.com"},
		{ID: "UTHIRD", Name: "Third", Email: "third@example.com"},
	})
	if r := c.PostForm("/admin/people/sync", nil); r.Status != http.StatusSeeOther {
		t.Fatalf("sync: %d", r.Status)
	}
	team := teamID(t, createTeam(t, c, "Engineering", ""))
	for _, id := range []string{"UFOUNDER1", "USECOND", "UTHIRD"} {
		if r := c.PostForm("/admin/people/"+id+"/team", url.Values{"team_id": {team}}); r.Status != http.StatusSeeOther {
			t.Fatalf("assign %s: %d", id, r.Status)
		}
	}
	if r := scheduleSnapshot(c, "2027-01-11", "1"); r.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d", r.Status)
	}
	body := overviewContains(t, c, "No Snapshot has been sent yet.", "First Snapshot sends on 11 Jan")
	if strings.Contains(body, "Experience Index") && strings.Contains(body, "Change since") {
		t.Error("Draft only shows results")
	}
}

func TestOverviewKeepsParticipationWhenTeamIsRenamed(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	path := createTeam(t, c, "First Name", "")
	if r := c.PostForm("/admin/people/"+seed.People[1].SlackUserID+"/team", url.Values{"team_id": {teamID(t, path)}}); r.Status != http.StatusSeeOther {
		t.Fatalf("assign: %d", r.Status)
	}
	scheduleAndOpen(t, h, c)
	if r := c.PostForm(path+"/rename", url.Values{"name": {"Second Name"}}); r.Status != http.StatusSeeOther {
		t.Fatalf("rename: %d", r.Status)
	}
	row := overviewTeamRow(t, overviewContains(t, c, "Second Name"), "Second Name")
	if !strings.Contains(row, "0/1") {
		t.Errorf("renamed Team lost live Participation: %s", stripTags(row))
	}
}

func TestOverviewSurvivesAuditQueryFailure(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	db, err := sql.Open("sqlite", h.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Break just the audit card's data source after signing in.
	if _, err := db.Exec("ALTER TABLE audit_entries RENAME TO unavailable_audit_entries"); err != nil {
		t.Fatal(err)
	}
	overviewContains(t, c, "Recent activity", "Recent activity could not be loaded", "17 of 18", "Needs attention", "teambars-heading")
}

func overviewTeamRow(t *testing.T, body, name string) string {
	t.Helper()
	section := strings.Index(body, `aria-labelledby="teambars-heading"`)
	if section >= 0 {
		for _, row := range strings.Split(body[section:], "</li>") {
			if strings.Contains(row, ">"+name+"</a>") {
				_, row, _ = strings.Cut(row, "<li ")
				return row
			}
		}
	}
	t.Fatalf("no Overview row for %s", name)
	return ""
}

func TestOverviewSuppressesSmallTeamResultsAndChanges(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	path := createTeam(t, c, "Search", "")
	assign := func(i int) {
		t.Helper()
		if r := c.PostForm("/admin/people/"+seed.People[i].SlackUserID+"/team", url.Values{"team_id": {teamID(t, path)}}); r.Status != http.StatusSeeOther {
			t.Fatalf("assign Person: %d", r.Status)
		}
	}
	respond := func(i int) {
		t.Helper()
		respondent := h.Client()
		respondent.LoginAs(seed.People[i].SlackUserID)
		finish, answers := prepareResponse(t, respondent)
		if r := respondent.PostForm(finish, answers); r.Status != http.StatusSeeOther {
			t.Fatalf("finish survey: %d", r.Status)
		}
	}
	closeOn := func(day int) {
		t.Helper()
		h.Clock.Set(time.Date(2027, 1, day, 12, 0, 0, 0, time.UTC))
		if r := c.PostForm(snapshotClosePath(t, c), nil); r.Status != http.StatusSeeOther {
			t.Fatalf("close: %d", r.Status)
		}
	}
	assign(1)
	assign(2)
	scheduleAndOpen(t, h, c)
	respond(1)
	respond(2)
	closeOn(16)
	row := overviewTeamRow(t, overviewContains(t, c, "Search"), "Search")
	if !strings.Contains(row, "Hidden") || strings.Contains(row, "since the comparison Snapshot") {
		t.Errorf("two Responses should give neither a score nor Change: %s", stripTags(row))
	}

	assign(3)
	if r := scheduleSnapshot(c, "2027-01-18", "1"); r.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d", r.Status)
	}
	h.Clock.Set(time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC))
	waitForPage(t, c, snapshotSettings, "Open Snapshot")
	for _, i := range []int{1, 2, 3} {
		respond(i)
	}
	closeOn(23)
	row = overviewTeamRow(t, overviewContains(t, c, "Search"), "Search")
	if !strings.Contains(row, "3/3") || !strings.Contains(row, `title="Experience Index"`) || strings.Contains(row, "since the comparison Snapshot") {
		t.Errorf("three Responses should give current results without Change from the small prior Snapshot: %s", stripTags(row))
	}
}
