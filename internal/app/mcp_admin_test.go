package app_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

type mcpTeams struct {
	Teams []struct {
		ID       int      `json:"id"`
		Name     string   `json:"name"`
		Path     string   `json:"path"`
		ParentID int      `json:"parent_id"`
		Lead     string   `json:"lead"`
		Members  []string `json:"members"`
	} `json:"teams"`
}

func (ts mcpTeams) id(t *testing.T, name string) int {
	t.Helper()
	for _, team := range ts.Teams {
		if team.Name == name {
			return team.ID
		}
	}
	t.Fatalf("no Team %q in %+v", name, ts)
	return 0
}

func toolText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, " ")
}

// mustCall calls a tool that must succeed and decodes its result into out.
func mustCall(t *testing.T, s *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	if res := callTool(t, s, name, args, out); res.IsError {
		t.Fatalf("%s %v: %s", name, args, toolText(res))
	}
}

// adminToolCalls has a valid call of every Admin tool.
func adminToolCalls(teamID, nudgeID, snapshotID int) map[string]map[string]any {
	someone := seed.People[3].SlackUserID
	return map[string]map[string]any{
		"list_teams":                  nil,
		"list_people":                 nil,
		"get_snapshot_settings":       nil,
		"get_response_rate":           nil,
		"list_nudges":                 nil,
		"sync_people":                 nil,
		"set_admin":                   {"slack_user_id": someone, "admin": true},
		"create_team":                 {"name": "Sneaky"},
		"rename_team":                 {"team_id": teamID, "name": "Renamed"},
		"move_team":                   {"team_id": teamID},
		"delete_team":                 {"team_id": teamID, "confirm": true},
		"set_team_lead":               {"team_id": teamID, "slack_user_id": someone},
		"assign_team":                 {"slack_user_id": someone, "team_id": teamID},
		"set_attribute":               {"slack_user_id": someone, "key": "Location", "value": "Mars"},
		"add_self_reported_attribute": {"name": "Pets", "prompt": "Do you have pets?", "options": []string{"Yes", "No"}},
		"create_driver":               {"name": "Snacks", "survey_item": "Snacks are good.", "vote_label": "Snacks"},
		"create_workflow": {"name": "Coffee", "survey_item": "How often do you get coffee?", "unit": "times per day",
			"options": []map[string]any{{"label": "Never", "value": 0}, {"label": "Often", "value": 5}}},
		"create_csat_item":       {"name": "Coffee machine"},
		"edit_question":          {"kind": "driver", "key": "documentation", "name": "Docs"},
		"archive_question":       {"kind": "driver", "key": "documentation"},
		"select_drivers":         {"keys": []string{"documentation"}},
		"select_workflows":       {"keys": []string{}},
		"select_csat_items":      {"keys": []string{}},
		"set_csat_audience":      {"key": "ci_cd"},
		"set_organization_name":  {"name": "Evil Corp"},
		"schedule_snapshot":      {"send_date": "2027-02-01", "weeks": 1},
		"set_reminder_settings":  {"frequency": "off", "delivery_time": "09:00", "team_frequency": "off"},
		"set_lifecycle_messages": {"begins": "Hello", "closes": "Bye"},
		"schedule_nudge":         {"day": "2027-01-13", "sender": seed.People[0].SlackUserID, "message": "Please answer"},
		"cancel_nudge":           {"nudge_id": nudgeID},
		"close_snapshot":         {"snapshot_id": snapshotID, "confirm": true},
	}
}

func TestMCPWriteToolsAreRefusedForNonAdmins(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	team := createTeam(t, a, "Payments", "")
	teamID, _ := strconv.Atoi(strings.TrimPrefix(team, "/admin/teams/"))
	scheduleAndOpen(t, h, a)
	closePath := snapshotClosePath(t, a)
	snapshotID, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close"))
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	before := len(auditLog(t, a))

	s := connectMCP(t, h, activePerson(t, false))
	tools, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := adminToolCalls(teamID, 1, snapshotID)
	var listed []string
	for _, tool := range tools.Tools {
		listed = append(listed, tool.Name)
		_, isAdmin := calls[tool.Name]
		if readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint; !readOnly && !isAdmin {
			t.Errorf("tool %s changes something but has no Admin check in this test", tool.Name)
		}
		if isAdmin && !strings.Contains(tool.Description, "Admins only") {
			t.Errorf("tool %s doesn't say it is for Admins only", tool.Name)
		}
		if strings.Contains(strings.ToLower(tool.Name), "slack_message") || strings.Contains(strings.ToLower(tool.Name), "send_message") {
			t.Errorf("tool %s sends free-form Slack messages", tool.Name)
		}
	}
	for name, args := range calls {
		if !slices.Contains(listed, name) {
			t.Errorf("tool %s isn't listed", name)
			continue
		}
		res := callTool(t, s, name, args, nil)
		if !res.IsError || !strings.Contains(toolText(res), "only Admins") {
			t.Errorf("%s for a non-Admin: error %v, %q", name, res.IsError, toolText(res))
		}
	}

	if page := a.Get("/admin/teams").Body; strings.Contains(page, "Sneaky") || !strings.Contains(page, "Payments") {
		t.Error("a non-Admin's MCP calls changed the Teams")
	}
	if page := a.Get(snapshotSettings).Body; !strings.Contains(page, "Open Snapshot") || strings.Contains(page, "Evil Corp") {
		t.Error("a non-Admin's MCP calls changed the Snapshot settings")
	}
	if after := len(auditLog(t, a)); after != before {
		t.Errorf("refused calls added %d audit entries", after-before)
	}
}

func TestMCPDestructiveToolsNeedConfirm(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	mustCall(t, s, "create_team", map[string]any{"name": "Short-lived"}, nil)
	var teams mcpTeams
	mustCall(t, s, "list_teams", nil, &teams)
	id := teams.id(t, "Short-lived")

	for _, args := range []map[string]any{{"team_id": id}, {"team_id": id, "confirm": false}} {
		res := callTool(t, s, "delete_team", args, nil)
		if !res.IsError || !strings.Contains(toolText(res), "confirm: true") {
			t.Errorf("delete_team %v: error %v, %q", args, res.IsError, toolText(res))
		}
	}
	if !strings.Contains(a.Get("/admin/teams").Body, "Short-lived") {
		t.Fatal("delete_team without confirm deleted the Team")
	}
	mustCall(t, s, "delete_team", map[string]any{"team_id": id, "confirm": true}, nil)
	if strings.Contains(a.Get("/admin/teams").Body, "Short-lived") {
		t.Error("delete_team with confirm: true didn't delete the Team")
	}

	scheduleAndOpenForWeeks(t, h, a, "2")
	var status struct {
		SnapshotID int    `json:"snapshot_id"`
		State      string `json:"state"`
		CanClose   bool   `json:"can_close"`
	}
	mustCall(t, s, "get_response_rate", nil, &status)
	if status.State != "Open" || status.CanClose {
		t.Fatalf("get_response_rate = %+v, want an Open Snapshot that can't close yet", status)
	}
	args := map[string]any{"snapshot_id": status.SnapshotID, "confirm": true}
	h.Clock.Set(time.Date(2027, 1, 15, 23, 59, 59, 0, time.UTC))
	if res := callTool(t, s, "close_snapshot", args, nil); !res.IsError || !strings.Contains(toolText(res), "5 working days") {
		t.Fatalf("close_snapshot before earliest close: error %v, %q", res.IsError, toolText(res))
	}
	h.Clock.Advance(time.Second)
	mustCall(t, s, "get_response_rate", nil, &status)
	if !status.CanClose {
		t.Fatal("get_response_rate reports that the Snapshot cannot close after 5 working days")
	}
	for _, args := range []map[string]any{{"snapshot_id": status.SnapshotID}, {"snapshot_id": status.SnapshotID, "confirm": false}} {
		res := callTool(t, s, "close_snapshot", args, nil)
		if !res.IsError || !strings.Contains(toolText(res), "confirm: true") {
			t.Errorf("close_snapshot %v: error %v, %q", args, res.IsError, toolText(res))
		}
	}
	if !strings.Contains(a.Get(snapshotSettings).Body, "Open Snapshot") {
		t.Fatal("close_snapshot without confirm closed the Snapshot")
	}
	mustCall(t, s, "close_snapshot", args, nil)
	var listed mcpSnapshots
	mustCall(t, s, "list_snapshots", nil, &listed)
	if len(listed.Snapshots) == 0 || listed.Snapshots[0].ID != status.SnapshotID {
		t.Errorf("closed Snapshot %d isn't published: %+v", status.SnapshotID, listed)
	}
	overviewContains(t, a, "closed on 16 Jan", `datetime="2027-01-16T00:00:00Z"`)
	// The close Notification goes out, as when closing in the web app.
	waitForPage(t, a, "/dev/slack-outbox", "results")
}

func TestMCPCanCloseSnapshotEarlyAtHighParticipation(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	scheduleAndOpen(t, h, a)
	for _, person := range seed.People[:16] {
		finishSeededResponse(t, h, person.SlackUserID)
	}
	var status struct {
		SnapshotID int  `json:"snapshot_id"`
		CanClose   bool `json:"can_close"`
	}
	mustCall(t, s, "get_response_rate", nil, &status)
	if status.CanClose {
		t.Fatal("get_response_rate allowed closing at 16 of 18 Responses")
	}
	args := map[string]any{"snapshot_id": status.SnapshotID, "confirm": true}
	if res := callTool(t, s, "close_snapshot", args, nil); !res.IsError || !strings.Contains(toolText(res), "90%") {
		t.Fatalf("close_snapshot at 16 of 18 Responses: error %v, %q", res.IsError, toolText(res))
	}
	finishSeededResponse(t, h, seed.People[16].SlackUserID)
	mustCall(t, s, "get_response_rate", nil, &status)
	if !status.CanClose {
		t.Fatal("get_response_rate refused closing at 17 of 18 Responses")
	}
	mustCall(t, s, "close_snapshot", args, nil)
	waitForPage(t, a, snapshotSettings, "Closed Snapshot")
}

func TestMCPChangesAppearInTheAuditLog(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	who := activePerson(t, true)
	s := connectMCPAdmin(t, h, who)

	mustCall(t, s, "create_team", map[string]any{"name": "Infra"}, nil)
	mustCall(t, s, "create_team", map[string]any{"name": "Payments"}, nil)
	var teams mcpTeams
	mustCall(t, s, "list_teams", nil, &teams)
	platform, payments := teams.id(t, "Infra"), teams.id(t, "Payments")
	mustCall(t, s, "move_team", map[string]any{"team_id": payments, "parent_team_id": platform}, nil)
	if res := callTool(t, s, "delete_team", map[string]any{"team_id": payments}, nil); !res.IsError {
		t.Fatal("delete_team without confirm succeeded")
	}
	if res := callTool(t, s, "rename_team", map[string]any{"team_id": payments, "name": " "}, nil); !res.IsError {
		t.Fatal("rename_team to a blank name succeeded")
	}
	// Reads aren't changes.
	mustCall(t, s, "list_people", nil, nil)
	mustCall(t, s, "get_snapshot_settings", nil, nil)
	// A web change is logged alongside, with its own source.
	if res := a.PostForm(teamURLPath(platform)+"/rename", map[string][]string{"name": {"Infra Core"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("rename in the web app: %d", res.Status)
	}

	rows := auditLog(t, a)
	if len(rows) != 4 {
		t.Fatalf("audit log = %+v, want 4 changes", rows)
	}
	wantWho := fmt.Sprintf("%s (%s)", who.Name, who.SlackUserID)
	wantDay := h.Clock.Now().UTC().Format("2006-01-02")
	for i, want := range []struct{ source, action, target, details string }{
		{"Web", "Rename Team", "Infra Core", "name=Infra Core"},
		{"via MCP", "Move Team", "Payments", fmt.Sprintf(`"parent_team_id":%d`, platform)},
		{"via MCP", "Create Team", "Payments", `"name":"Payments"`},
		{"via MCP", "Create Team", "Infra", `"name":"Infra"`},
	} {
		got := rows[i]
		if got.source != want.source || got.action != want.action || got.target != want.target || got.who != wantWho ||
			!strings.HasPrefix(got.when, wantDay) || !strings.Contains(got.details, want.details) {
			t.Errorf("entry %d = %+v, want %+v by %s on %s", i, got, want, wantWho, wantDay)
		}
	}
}

func teamURLPath(id int) string { return "/admin/teams/" + strconv.Itoa(id) }

func TestMCPAdminToolsManageTheOrganization(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	someone := seed.People[3]

	// "Move Payments under Infra."
	mustCall(t, s, "create_team", map[string]any{"name": "Infra"}, nil)
	var teams mcpTeams
	mustCall(t, s, "list_teams", nil, &teams)
	platform := teams.id(t, "Infra")
	mustCall(t, s, "create_team", map[string]any{"name": "Payments"}, nil)
	mustCall(t, s, "list_teams", nil, &teams)
	payments := teams.id(t, "Payments")
	mustCall(t, s, "move_team", map[string]any{"team_id": payments, "parent_team_id": platform}, nil)
	mustCall(t, s, "rename_team", map[string]any{"team_id": payments, "name": "Payments Core"}, nil)
	mustCall(t, s, "assign_team", map[string]any{"slack_user_id": someone.SlackUserID, "team_id": payments}, nil)
	mustCall(t, s, "set_team_lead", map[string]any{"team_id": payments, "slack_user_id": someone.SlackUserID}, nil)
	mustCall(t, s, "set_attribute", map[string]any{"slack_user_id": someone.SlackUserID, "key": "Location", "value": "Porto"}, nil)
	mustCall(t, s, "set_admin", map[string]any{"slack_user_id": someone.SlackUserID, "admin": true}, nil)

	mustCall(t, s, "list_teams", nil, &teams)
	for _, team := range teams.Teams {
		if team.ID == payments && (team.Path != "Infra / Payments Core" || team.ParentID != platform || team.Lead != someone.SlackUserID ||
			!slices.Contains(team.Members, someone.SlackUserID)) {
			t.Errorf("Payments = %+v", team)
		}
	}
	page := a.Get(teamURLPath(payments)).Body
	if !strings.Contains(page, "Payments Core") || !strings.Contains(page, "Infra") || !strings.Contains(page, someone.Name) {
		t.Errorf("the web Team page doesn't show the MCP changes")
	}
	person := a.Get("/admin/people/" + someone.SlackUserID).Body
	if !strings.Contains(person, "Porto") {
		t.Error("the web Person page doesn't show the HR Attribute")
	}
	var everyone struct {
		People []struct {
			SlackUserID string            `json:"slack_user_id"`
			Admin       bool              `json:"admin"`
			Team        string            `json:"team"`
			Attributes  map[string]string `json:"attributes"`
		} `json:"people"`
	}
	mustCall(t, s, "list_people", nil, &everyone)
	i := slices.IndexFunc(everyone.People, func(p struct {
		SlackUserID string            `json:"slack_user_id"`
		Admin       bool              `json:"admin"`
		Team        string            `json:"team"`
		Attributes  map[string]string `json:"attributes"`
	}) bool {
		return p.SlackUserID == someone.SlackUserID
	})
	if i < 0 || !everyone.People[i].Admin || everyone.People[i].Team != "Infra / Payments Core" || everyone.People[i].Attributes["Location"] != "Porto" {
		t.Errorf("list_people entry = %+v", everyone.People[max(i, 0)])
	}
	if res := callTool(t, s, "delete_team", map[string]any{"team_id": platform, "confirm": true}, nil); !res.IsError || !strings.Contains(toolText(res), "only empty Teams") {
		t.Errorf("delete_team of a Team with sub-Teams: %q", toolText(res))
	}
	mustCall(t, s, "sync_people", nil, nil)

	// The Question library and the next Snapshot's selection.
	mustCall(t, s, "create_driver", map[string]any{"name": "Snacks", "survey_item": "Snacks keep me going.", "vote_label": "Better snacks"}, nil)
	mustCall(t, s, "edit_question", map[string]any{"kind": "driver", "key": "documentation", "name": "Docs and guides"}, nil)
	mustCall(t, s, "select_drivers", map[string]any{"keys": []string{"documentation", "focus_time"}}, nil)
	mustCall(t, s, "select_workflows", map[string]any{"keys": []string{}}, nil)
	mustCall(t, s, "create_csat_item", map[string]any{"name": "Coffee machine", "description": "The office coffee machine"}, nil)
	mustCall(t, s, "set_organization_name", map[string]any{"name": "Acme"}, nil)
	mustCall(t, s, "schedule_snapshot", map[string]any{"send_date": "2027-01-11", "weeks": 2}, nil)
	mustCall(t, s, "set_reminder_settings", map[string]any{"frequency": "daily", "delivery_time": "10:00", "team_frequency": "every_other_day"}, nil)
	mustCall(t, s, "set_lifecycle_messages", map[string]any{"begins": "Our Snapshot begins", "closes": "Our Snapshot closed"}, nil)
	if res := callTool(t, s, "schedule_snapshot", map[string]any{"send_date": "2027-01-12", "weeks": 1}, nil); !res.IsError {
		t.Error("schedule_snapshot accepted a Tuesday")
	}
	var settings struct {
		OrganizationName string `json:"organization_name"`
		Draft            *struct {
			SendDate string `json:"send_date"`
			Weeks    int    `json:"weeks"`
		} `json:"draft"`
		Drivers []struct {
			Key      string `json:"key"`
			Name     string `json:"name"`
			Selected bool   `json:"selected"`
		} `json:"drivers"`
		CSATItems []struct {
			Name string `json:"name"`
		} `json:"csat_items"`
		AudienceOptions struct {
			Teams []struct {
				Value string `json:"value"`
				Label string `json:"label"`
			} `json:"teams"`
		} `json:"audience_options"`
		Reminders struct {
			Frequency string `json:"frequency"`
		} `json:"reminders"`
		Messages struct {
			Begins string `json:"begins"`
		} `json:"lifecycle_messages"`
	}
	mustCall(t, s, "get_snapshot_settings", nil, &settings)
	var selected []string
	for _, d := range settings.Drivers {
		if d.Selected {
			selected = append(selected, d.Name)
		}
	}
	slices.Sort(selected)
	if settings.OrganizationName != "Acme" || settings.Draft == nil || settings.Draft.SendDate != "2027-01-11" || settings.Draft.Weeks != 2 ||
		!slices.Equal(selected, []string{"Docs and guides", "Focus time"}) || settings.Reminders.Frequency != "daily" ||
		settings.Messages.Begins != "Our Snapshot begins" || !slices.ContainsFunc(settings.CSATItems, func(c struct {
		Name string `json:"name"`
	}) bool {
		return c.Name == "Coffee machine"
	}) {
		t.Errorf("get_snapshot_settings = %+v", settings)
	}
	web := a.Get(snapshotSettings).Body
	if got := checkedDrivers(web); !slices.Equal(slices.Sorted(slices.Values(got)), []string{"documentation", "focus_time"}) {
		t.Errorf("web Driver selection = %v", got)
	}
	if !strings.Contains(web, "Acme") || !strings.Contains(web, "Coffee machine") || !strings.Contains(web, "Docs and guides") {
		t.Error("the web settings page doesn't show the MCP changes")
	}
	if len(settings.AudienceOptions.Teams) == 0 {
		t.Fatal("no Audience Team options")
	}
	mustCall(t, s, "set_csat_audience", map[string]any{"key": "ci_cd", "teams": []string{settings.AudienceOptions.Teams[0].Value}}, nil)
	if res := callTool(t, s, "set_csat_audience", map[string]any{"key": "ci_cd", "teams": []string{"nope"}}, nil); !res.IsError {
		t.Error("set_csat_audience accepted an unknown Team")
	}

	// Run the Snapshot: response rate, Nudges and close.
	h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
	waitForPage(t, a, snapshotSettings, "Open Snapshot")
	mustCall(t, s, "schedule_nudge", map[string]any{"day": "2027-01-13", "sender": seed.People[0].SlackUserID, "message": "Two minutes, please"}, nil)
	var nudges struct {
		Open   bool `json:"open"`
		Nudges []struct {
			ID      int    `json:"id"`
			Day     string `json:"day"`
			Message string `json:"message"`
		} `json:"nudges"`
	}
	mustCall(t, s, "list_nudges", nil, &nudges)
	if !nudges.Open || len(nudges.Nudges) != 1 || nudges.Nudges[0].Day != "2027-01-13" {
		t.Fatalf("list_nudges = %+v", nudges)
	}
	if !strings.Contains(a.Get("/settings/snapshot/nudges").Body, "Two minutes, please") {
		t.Error("the web Nudges page doesn't show the MCP Nudge")
	}
	mustCall(t, s, "cancel_nudge", map[string]any{"nudge_id": nudges.Nudges[0].ID}, nil)
	if res := callTool(t, s, "cancel_nudge", map[string]any{"nudge_id": nudges.Nudges[0].ID}, nil); !res.IsError {
		t.Error("cancel_nudge cancelled the same Nudge twice")
	}
	mustCall(t, s, "list_nudges", nil, &nudges)
	if len(nudges.Nudges) != 0 {
		t.Errorf("Nudges after cancel = %+v", nudges)
	}

	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	path := surveyPath(t, c)
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), map[string][]string{"driver:documentation": {"4"}, "driver:focus_time": {"4"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}
	var rate struct {
		Responses   int `json:"responses"`
		Respondents int `json:"respondents"`
		Teams       []struct {
			Team        string `json:"team"`
			Responses   int    `json:"responses"`
			Respondents int    `json:"respondents"`
		} `json:"teams"`
	}
	mustCall(t, s, "get_response_rate", nil, &rate)
	if rate.Respondents == 0 || len(rate.Teams) == 0 {
		t.Fatalf("get_response_rate = %+v", rate)
	}
	web = a.Get(snapshotSettings).Body
	if !regexp.MustCompile(fmt.Sprintf(`\b%d\D+%d\b`, rate.Responses, rate.Respondents)).MatchString(cellText(web)) {
		t.Errorf("response rate %d of %d isn't on the web settings page", rate.Responses, rate.Respondents)
	}
	for _, team := range rate.Teams {
		if !strings.Contains(web, team.Team) {
			t.Errorf("Team %s isn't in the web response rates", team.Team)
		}
	}

	// Archiving takes a question out of the library.
	mustCall(t, s, "archive_question", map[string]any{"kind": "driver", "key": "focus_time"}, nil)
	mustCall(t, s, "get_snapshot_settings", nil, &settings)
	if slices.ContainsFunc(settings.Drivers, func(d struct {
		Key      string `json:"key"`
		Name     string `json:"name"`
		Selected bool   `json:"selected"`
	}) bool {
		return d.Key == "focus_time"
	}) {
		t.Error("an archived Driver is still in the library")
	}
}

func TestMCPReadGrantDoesNotGainAdminAccess(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	for _, isAdmin := range []bool{false, true} {
		p := activePerson(t, isAdmin)
		token, err := h.MCPAccessToken(slackIdentity(p))
		if err != nil {
			t.Fatal(err)
		}
		s, err := h.ConnectMCPWith(&mcp.StreamableClientTransport{
			Endpoint:   h.MCPURL(),
			HTTPClient: oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})),
		})
		if err != nil {
			t.Fatal(err)
		}
		if !isAdmin {
			res := a.PostForm("/admin/people/"+p.SlackUserID+"/admin", url.Values{"admin": {"true"}})
			if res.Status != http.StatusSeeOther {
				t.Fatalf("promote Person: %d", res.Status)
			}
		}
		mustCall(t, s, "list_snapshots", nil, nil)
		for _, name := range []string{"list_people", "create_team"} {
			var args map[string]any
			if name == "create_team" {
				args = map[string]any{"name": "Unapproved"}
			}
			if res := callTool(t, s, name, args, nil); !res.IsError {
				t.Errorf("read grant could call %s after Admin access was available", name)
			}
		}
	}
}

func connectMCPAdmin(t *testing.T, h *apptest.Harness, p seed.FakePerson) *mcp.ClientSession {
	t.Helper()
	s, err := h.ConnectMCPAdmin(slackIdentity(p))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMCPSnapshotEligibility(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	setEligiblePeople(t, h, c, 2)
	var settings struct {
		Eligibility struct {
			Eligible    int  `json:"eligible"`
			WithoutTeam int  `json:"without_team"`
			CanSchedule bool `json:"can_schedule"`
			SmallTeams  []struct {
				Name string `json:"name"`
			} `json:"small_teams"`
		} `json:"eligibility"`
		Draft *struct {
			RescheduleRequired bool `json:"reschedule_required"`
		} `json:"draft"`
	}
	mustCall(t, s, "get_snapshot_settings", nil, &settings)
	e := settings.Eligibility
	if e.Eligible != 2 || e.WithoutTeam != 2 || e.CanSchedule || len(e.SmallTeams) == 0 || settings.Draft != nil {
		t.Fatalf("unexpected settings: %+v", settings)
	}
	args := map[string]any{"send_date": "2027-01-11", "weeks": 1}
	if res := callTool(t, s, "schedule_snapshot", args, nil); !res.IsError || !strings.Contains(toolText(res), "at least 3") {
		t.Fatalf("expected a population error: %s", toolText(res))
	}
	setEligiblePeople(t, h, c, 3)
	mustCall(t, s, "schedule_snapshot", args, nil)
	setEligiblePeople(t, h, c, 2)
	h.Clock.Set(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
	waitForPage(t, c, snapshotSettings, "Reschedule required")
	mustCall(t, s, "get_snapshot_settings", nil, &settings)
	if settings.Draft == nil || !settings.Draft.RescheduleRequired {
		t.Fatal("MCP did not report the paused Draft")
	}
}

func TestSnapshotWithNoEligiblePeople(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	s := connectMCPAdmin(t, h, activePerson(t, true))
	setEligiblePeople(t, h, c, 1)
	mustCall(t, s, "assign_team", map[string]any{"slack_user_id": seed.People[0].SlackUserID}, nil)
	if !strings.Contains(c.Get(snapshotSettings).Body, "0 eligible</strong>") {
		t.Fatal("expected no eligible People")
	}
	if res := scheduleSnapshot(c, "2027-01-11", "1"); res.Status != http.StatusBadRequest {
		t.Fatalf("schedule with no eligible People: %d", res.Status)
	}
}
