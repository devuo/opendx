package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

const csvImport = "/admin/teams/import"
const csvExport = "/admin/teams/export"

func findTeam(t *testing.T, c *apptest.Client, name string) string {
	t.Helper()
	links := regexp.MustCompile(`href="(/admin/teams/\d+)"[^>]*>` + regexp.QuoteMeta(name) + `</a>`).FindStringSubmatch(c.Get("/admin/teams").Body)
	if links == nil {
		t.Fatalf("no link for Team %q", name)
	}
	return links[1]
}

func TestImportTeamCSV(t *testing.T) {
	c := admin(t, apptest.New(t))
	p := seed.People[0]
	res := c.UploadCSV(csvImport, fmt.Sprintf("email,team,parent_team,is_lead,Location\n%s,Runtime,Product,true,Lisbon\n,Product,Portfolio,false,\n", strings.ToUpper(p.Email)))
	if res.Status != http.StatusOK {
		t.Fatalf("upload: %d %s", res.Status, res.Body)
	}
	path := findTeam(t, c, "Runtime")
	if got := teamPathOf(t, c, path); got != "Portfolio / Product / Runtime" {
		t.Errorf("Team path = %q", got)
	}
	if got := leadOf(t, c, path); got != p.Name {
		t.Errorf("Team lead = %q", got)
	}
	if got := membersOf(t, c, path); !strings.Contains(got, p.Name) {
		t.Errorf("Team members = %q", got)
	}
	if got := c.Get("/admin/people/" + p.SlackUserID).Body; !strings.Contains(got, "<dd>Lisbon</dd>") {
		t.Error("missing imported Location")
	}
}

func TestImportTeamCSVReportsSkippedRows(t *testing.T) {
	c := admin(t, apptest.New(t))
	p := seed.People[1]
	res := c.UploadCSV(csvImport, fmt.Sprintf("email,team,parent_team,is_lead\nmissing@example.com,Unknown,Root,true\n%s,Invalid,,maybe\nwrong,width\n,Loop,Loop,false\n%s,Applied,,false\n", p.Email, p.Email))
	if res.Status != http.StatusOK {
		t.Fatalf("upload: %d %s", res.Status, res.Body)
	}
	for _, want := range []string{"Line 2:", "missing@example.com", "Line 3:", "Line 4:", "Line 5:", "1 CSV rows applied."} {
		if !strings.Contains(res.Body, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	if got := membersOf(t, c, findTeam(t, c, "Applied")); !strings.Contains(got, p.Name) {
		t.Errorf("Team members = %q", got)
	}
	tree := c.Get("/admin/teams").Body
	for _, invalid := range []string{"Unknown", "Invalid", "Loop", "Root"} {
		if strings.Contains(tree, ">"+invalid+"</a>") {
			t.Errorf("invalid row created Team %q", invalid)
		}
	}
}

func TestTeamCSVRoundTrip(t *testing.T) {
	c := admin(t, apptest.New(t))
	p := seed.People[0]
	parent := createTeam(t, c, "Empty, Parent", "")
	child := createTeam(t, c, "Empty Child", parent)
	c.PostForm(child+"/lead", url.Values{"slack_user_id": {p.SlackUserID}})
	c.PostForm("/admin/people/"+p.SlackUserID+"/attributes", url.Values{"key": {"email"}, "value": {"HR value"}})

	before := c.Get(csvExport)
	if before.Status != http.StatusOK || !strings.HasPrefix(before.Header.Get("Content-Type"), "text/csv") || !strings.Contains(before.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v %s", before.Status, before.Header, before.Body)
	}
	for _, want := range []string{"email,team,parent_team,is_lead", `"Empty, Parent"`, "Empty Child", "HR value"} {
		if !strings.Contains(before.Body, want) {
			t.Errorf("export missing %q", want)
		}
	}
	res := c.UploadCSV(csvImport, before.Body)
	if res.Status != http.StatusOK || strings.Contains(res.Body, "Rows skipped") {
		t.Fatalf("re-import: %d %s", res.Status, res.Body)
	}
	after := c.Get(csvExport)
	if after.Body != before.Body {
		t.Fatalf("CSV changed after re-import:\nbefore:\n%s\nafter:\n%s", before.Body, after.Body)
	}
	if got := leadOf(t, c, child); got != p.Name {
		t.Errorf("Team lead = %q", got)
	}
	if got := membersOf(t, c, child); got != "" {
		t.Errorf("empty Team gained members: %q", got)
	}
	if got := teamPathOf(t, c, child); got != "Empty, Parent / Empty Child" {
		t.Errorf("Team path = %q", got)
	}
}

func TestTeamCSVRoutesRequireAdmin(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	for _, signedIn := range []bool{false, true} {
		if signedIn {
			c.LoginAs(activePerson(t, false).SlackUserID)
		}
		for _, res := range []*apptest.Response{c.Get(csvExport), c.UploadCSV(csvImport, "email,team,parent_team,is_lead\n,Forbidden,,false\n")} {
			if res.Status != http.StatusForbidden {
				t.Errorf("signed in = %t: got status %d, want 403", signedIn, res.Status)
			}
		}
	}
	tree := admin(t, h).Get("/admin/teams").Body
	for _, want := range []string{`action="/admin/teams/import"`, `enctype="multipart/form-data"`, `name="csv"`, `href="/admin/teams/export"`} {
		if !strings.Contains(tree, want) {
			t.Errorf("Admin Teams page missing %s", want)
		}
	}
	if strings.Contains(tree, ">Forbidden</a>") {
		t.Error("denied upload created a Team")
	}
}

func TestImportTeamCSVReparentsExistingTeams(t *testing.T) {
	c := admin(t, apptest.New(t))
	a := createTeam(t, c, "Old Root", "")
	b := createTeam(t, c, "New Root", a)
	res := c.UploadCSV(csvImport, "email,team,parent_team,is_lead\n,Old Root,New Root,false\n,New Root,,false\n")
	if res.Status != http.StatusOK || strings.Contains(res.Body, "Rows skipped") {
		t.Fatalf("reparent: %d %s", res.Status, res.Body)
	}
	if got := teamPathOf(t, c, b); got != "New Root" {
		t.Errorf("new root path = %q", got)
	}
	if got := teamPathOf(t, c, a); got != "New Root / Old Root" {
		t.Errorf("old root path = %q", got)
	}
}
