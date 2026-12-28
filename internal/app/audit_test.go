package app_test

import (
	"database/sql"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

// auditRow is one row of the audit log page.
type auditRow struct{ when, who, source, action, target, details string }

var auditRowPattern = regexp.MustCompile(`(?s)<tr data-audit-entry>\s*<td[^>]*>(.*?)</td>\s*<td[^>]*>(.*?)</td>\s*<td[^>]*>(.*?)</td>\s*<td[^>]*>(.*?)</td>\s*<td[^>]*>(.*?)</td>\s*<td[^>]*>(.*?)</td>\s*</tr>`)

var tags = regexp.MustCompile(`<[^>]+>`)

func cellText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(s, " "))), " ")
}

// auditLog reads the audit log page as an Admin, newest first.
func auditLog(t *testing.T, c *apptest.Client) []auditRow {
	t.Helper()
	res := c.Get("/admin/audit")
	if res.Status != http.StatusOK {
		t.Fatalf("audit log: %d %s", res.Status, res.Body)
	}
	var rows []auditRow
	for _, m := range auditRowPattern.FindAllStringSubmatch(res.Body, -1) {
		rows = append(rows, auditRow{cellText(m[1]), cellText(m[2]), cellText(m[3]), cellText(m[4]), cellText(m[5]), cellText(m[6])})
	}
	return rows
}

func findAudit(rows []auditRow, action, target string) (auditRow, bool) {
	for _, r := range rows {
		if r.action == action && (target == "" || r.target == target) {
			return r, true
		}
	}
	return auditRow{}, false
}

func TestWebChangesAppearInTheAuditLog(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	who := activePerson(t, true)

	team := createTeam(t, a, "Payments", "")
	if res := a.PostForm(team+"/rename", url.Values{"name": {"Payments Core"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("rename Team: %d %s", res.Status, res.Body)
	}
	// A refused change isn't a change.
	if res := a.PostForm(team+"/rename", url.Values{"name": {""}}); res.Status < 400 {
		t.Fatalf("empty Team name accepted: %d", res.Status)
	}
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	if res := scheduleSnapshot(a, "2027-01-11", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule: %d %s", res.Status, res.Body)
	}
	target := seed.People[2].SlackUserID
	if res := a.PostForm("/admin/people/"+target+"/admin", url.Values{"admin": {"true"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("set Admin: %d %s", res.Status, res.Body)
	}

	rows := auditLog(t, a)
	wantDay := h.Clock.Now().UTC().Format("2006-01-02")
	for _, want := range []struct{ action, target, details string }{
		{"Create Team", "", "name=Payments"},
		{"Rename Team", "Payments Core", "name=Payments Core"},
		{"Select Drivers", "", "driver=documentation, focus_time"},
		{"Schedule Snapshot", "", "send_date=2027-01-11"},
		{"Set Admin flag", seed.People[2].Name, "admin=true"},
	} {
		got, ok := findAudit(rows, want.action, want.target)
		if !ok {
			t.Errorf("no %q entry for %q in the audit log: %+v", want.action, want.target, rows)
			continue
		}
		if got.who != fmt.Sprintf("%s (%s)", who.Name, who.SlackUserID) || got.source != "Web" ||
			!strings.HasPrefix(got.when, wantDay) || !strings.Contains(got.details, want.details) {
			t.Errorf("%s entry = %+v, want %s by %s from Web with %q", want.action, got, wantDay, who.Name, want.details)
		}
	}
	renames := 0
	for _, r := range rows {
		if r.action == "Rename Team" {
			renames++
		}
	}
	if renames != 1 {
		t.Errorf("audit log has %d Rename Team entries, want 1 (the refused rename isn't a change)", renames)
	}
	if rows[0].action != "Set Admin flag" {
		t.Errorf("newest entry = %+v, want the Admin flag change first", rows[0])
	}

	// Reading pages isn't a change.
	before := len(rows)
	a.Get("/admin/teams")
	a.Get(snapshotSettings)
	if after := len(auditLog(t, a)); after != before {
		t.Errorf("reading pages added %d audit entries", after-before)
	}
}

func TestOverviewAndAuditLogNameTargets(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	team := createTeam(t, a, "Audit Target Team", "")
	h.Clock.Advance(time.Minute)
	if res := a.PostForm(team+"/delete", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("delete Team: %d %s", res.Status, res.Body)
	}
	h.Clock.Advance(time.Minute)
	person := seed.People[1]
	mustCall(t, s, "assign_team", map[string]any{"slack_user_id": person.SlackUserID}, nil)

	activity := cellText(overviewContains(t, a, "Recent activity"))
	for _, want := range []string{
		"Delete Team Audit Target Team · " + seed.People[0].Name,
		"Assign Team " + person.Name + " · " + seed.People[0].Name + " via MCP",
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("Recent activity is missing %q", want)
		}
	}
	rows := auditLog(t, a)
	if _, ok := findAudit(rows, "Delete Team", "Audit Target Team"); !ok {
		t.Errorf("Audit log is missing the deleted Team's name: %+v", rows)
	}
	if row, ok := findAudit(rows, "Assign Team", person.Name); !ok || row.source != "via MCP" {
		t.Errorf("Audit log is missing the Person's name and MCP source: %+v", rows)
	}
}

func TestAuditLogNamesArchivedQuestions(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	mustCall(t, s, "archive_question", map[string]any{"kind": "driver", "key": "documentation"}, nil)
	if row, ok := findAudit(auditLog(t, a), "Archive question", "Documentation"); !ok || row.source != "via MCP" {
		t.Errorf("Audit log is missing the archived Driver's name and MCP source: %+v", row)
	}
}

func TestAuditLogResolvesNamesForExistingEntries(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	team := createTeam(t, a, "Existing Team", "")
	db, err := sql.Open("sqlite", h.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// An entry recorded before target names were stored has only its reference.
	who := seed.People[0]
	if _, err := db.Exec(`INSERT INTO audit_entries
		(at, actor_slack_user_id, actor_name, source, action, target)
		VALUES (?, ?, ?, 'web', 'Move Team', ?)`,
		h.Clock.Now(), who.SlackUserID, who.Name, "Team "+teamID(t, team)); err != nil {
		t.Fatal(err)
	}
	if _, ok := findAudit(auditLog(t, a), "Move Team", "Existing Team"); !ok {
		t.Error("Audit log did not resolve the Team's name for an existing entry")
	}
}

func TestOnlyAdminsCanViewTheAuditLog(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(activePerson(t, false).SlackUserID)
	if res := c.Get("/admin/audit"); res.Status != http.StatusForbidden {
		t.Errorf("non-Admin audit log: %d, want 403", res.Status)
	}
	if res := h.Client().Get("/admin/audit"); res.Status != http.StatusForbidden {
		t.Errorf("signed-out audit log: %d, want 403", res.Status)
	}
	if res := admin(t, h).Get("/admin/teams"); !strings.Contains(res.Body, `href="/admin/audit"`) {
		t.Error("the Admin pages don't link to the audit log")
	}
}

func TestAuditFailureRollsBackAdminChanges(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	database, err := sql.Open("sqlite", h.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`CREATE TRIGGER reject_audit BEFORE INSERT ON audit_entries BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if res := a.PostForm("/admin/teams", url.Values{"name": {"Web without audit"}}); res.Status != http.StatusInternalServerError {
		t.Errorf("web change returned %d, want 500", res.Status)
	}
	team := "MCP without audit"
	if res := callTool(t, s, "create_team", map[string]any{"name": team}, nil); !res.IsError {
		t.Error("MCP reported success without an audit entry")
	}
	page := a.Get("/admin/teams").Body
	if strings.Contains(page, team) || strings.Contains(page, "Web without audit") {
		t.Error("an unaudited Team was created")
	}

	// Set Admin uses a transaction inside the People service.
	person := seed.People[2].SlackUserID
	if res := a.PostForm("/admin/people/"+person+"/admin", url.Values{"admin": {"true"}}); res.Status != http.StatusInternalServerError {
		t.Errorf("Admin flag change returned %d, want 500", res.Status)
	}
	b := h.Client()
	b.LoginAs(person)
	if res := b.Get("/admin/audit"); res.Status != http.StatusForbidden {
		t.Errorf("unaudited Admin flag change took effect, got %d", res.Status)
	}
}

func TestAuditLogCanReachOlderEntries(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	team := createTeam(t, a, "Audit History", "")
	for i := range 500 {
		res := a.PostForm(team+"/rename", url.Values{"name": {"Audit History " + strconv.Itoa(i)}})
		if res.Status != http.StatusSeeOther {
			t.Fatalf("rename %d returned %d", i, res.Status)
		}
	}
	page := a.Get("/admin/audit").Body
	link := regexp.MustCompile(`href="(/admin/audit\?before=[0-9]+)"`).FindStringSubmatch(page)
	if len(link) != 2 {
		t.Fatal("audit log has no link to older entries")
	}
	older := a.Get(link[1]).Body
	if !strings.Contains(older, "Create Team") || strings.Contains(page, "Create Team") {
		t.Error("the oldest change must appear only on the older page")
	}
}

func TestAuditLogDescribesAppliedTeamImportAndSlackSync(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	p := seed.People[1]
	csv := fmt.Sprintf("email,team,parent_team,is_lead,Location\n%s,Runtime,Product,true,Lisbon\nmissing@example.com,Rejected,,false,London\n", p.Email)
	if res := a.UploadCSV(csvImport, csv); res.Status != http.StatusOK {
		t.Fatalf("CSV import: %d %s", res.Status, res.Body)
	}
	entry, ok := findAudit(auditLog(t, a), "Import Team CSV", "")
	if !ok {
		t.Fatal("no CSV import audit entry")
	}
	for _, want := range []string{
		`Created Team "Runtime"`, `Team "Runtime" parent="Product"`, `Team "Runtime" lead=` + p.SlackUserID,
		"Person " + p.SlackUserID + ` Team="Runtime"`, `Attribute "Location" changed`,
	} {
		if !strings.Contains(entry.details, want) {
			t.Errorf("CSV audit entry missing %q in %q", want, entry.details)
		}
	}
	if strings.Contains(entry.details, "Lisbon") || strings.Contains(entry.details, "Rejected") || strings.Contains(entry.details, "London") {
		t.Errorf("CSV audit entry retained an Attribute value or skipped row: %q", entry.details)
	}

	s := connectMCPAdmin(t, h, activePerson(t, true))
	newPerson := slack.Person{ID: "UAUDIT", Name: "Robin Silva", Email: "robin@example.com"}
	h.Slack.SetPeople([]slack.Person{newPerson})
	if res := a.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("web sync: %d %s", res.Status, res.Body)
	}
	newPerson.Name = "Robin Santos"
	h.Slack.SetPeople([]slack.Person{newPerson})
	mustCall(t, s, "sync_people", nil, nil)
	wantBySource := map[string]string{
		"Web":     "Created Person UAUDIT",
		"via MCP": `Updated Person UAUDIT: name changed`,
	}
	for _, entry := range auditLog(t, a) {
		if entry.action != "Sync People from Slack" {
			continue
		}
		want := wantBySource[entry.source]
		if strings.Contains(entry.details, "Robin") || want == "" || !strings.Contains(entry.details, want) {
			t.Errorf("unexpected Slack sync audit entry: %+v", entry)
		}
		delete(wantBySource, entry.source)
	}
	if len(wantBySource) > 0 {
		t.Errorf("missing Slack sync audit entries: %v", wantBySource)
	}
}

func TestAuditMinimizesAdministrativeInputs(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	m := connectMCPAdmin(t, h, activePerson(t, true))
	id := seed.People[1].SlackUserID
	if res := c.PostForm("/admin/people/"+id+"/attributes", url.Values{"key": {"Office"}, "value": {"private-web"}, "other": {"private-extra"}}); res.Status != http.StatusSeeOther {
		t.Fatal(res.Status)
	}
	mustCall(t, m, "set_attribute", map[string]any{"slack_user_id": id, "key": "Office", "value": "private-mcp"}, nil)
	if res := c.PostForm("/settings/snapshot/messages", url.Values{"begins": {"private-kickoff"}, "closes": {"private-close"}}); res.Status != http.StatusSeeOther {
		t.Fatal(res.Status)
	}
	mustCall(t, m, "set_lifecycle_messages", map[string]any{"begins": "private-mcp-kickoff", "closes": "private-mcp-close"}, nil)
	rows := auditLog(t, c)
	if len(rows) != 4 {
		t.Fatalf("expected four changes, got %d", len(rows))
	}
	for _, row := range rows {
		if strings.Contains(row.details, "private-") || strings.Contains(row.target, "private-") {
			t.Errorf("sensitive content retained for %s", row.action)
		}
		if row.action == "Set Attribute" && !strings.Contains(row.details, "Office") {
			t.Errorf("missing Attribute key for %s", row.source)
		}
	}
}
