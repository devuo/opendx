package app_test

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/seed"
)

func TestResultsPrivacyAppliesPerDriverAcrossChannels(t *testing.T) {
	h := apptest.New(t)
	// Three Respondents in Platform rated both Drivers. The NA rating changes
	// Driver between Snapshots, so neither score change can be released.
	history := func(day time.Time, docs, focus int) workflowSnapshot {
		return workflowSnapshot{
			sendDate:  day,
			questions: []schema.SnapshotQuestion{documentationDriver, focusDriver},
			responses: []workflowResponse{
				{person: 1, ratings: ratings(5)}, {person: 2, ratings: ratings(5)},
				{person: 3, ratings: map[string]int{"documentation": docs, "focus_time": focus}},
				{person: 14, ratings: ratings(5)},
			},
		}
	}
	first := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	ids := publishWorkflowHistory(t, h, []workflowSnapshot{history(first, 5, 0), history(first.AddDate(0, 0, 28), 0, 5)})
	c := admin(t, h)
	m := connectMCP(t, h, seed.People[0])
	filter := "team:" + platformTeamID(t, c, ids[1])
	// Moving a Respondent after publication cannot change their recorded Team.
	if res := c.PostForm("/admin/people/"+seed.People[3].SlackUserID+"/team", url.Values{"team_id": {""}}); res.Status != http.StatusSeeOther {
		t.Fatalf("move: %d %s", res.Status, res.Body)
	}
	base := "/results/" + ids[1] + "?filter=" + filter
	page := c.Get(base)
	rows := webTableRows(page.Body)
	if !slices.Contains(rows["Documentation"], "Hidden") || !slices.Contains(rows["Focus time"], "33.3%") {
		t.Fatalf("web scores: %v", rows)
	}
	csv := getCSV(t, c, base+"&format=csv")
	if len(csv) != 3 {
		t.Fatalf("unexpected CSV rows: %v", csv)
	}
	for _, row := range csv[1:] {
		want := []string{"Hidden", "Hidden", "Hidden"}
		if row[0] == "Focus time" {
			want = []string{"33.3", "3", "Hidden"}
		}
		if len(row) < 4 || !slices.Equal(row[1:4], want) {
			t.Errorf("CSV: %v, want %v", row, want)
		}
	}
	var out struct {
		Drivers []struct {
			Key       string     `json:"key"`
			Score     *float64   `json:"score"`
			Responses *int       `json:"responses"`
			Change    *mcpChange `json:"change"`
		} `json:"drivers"`
	}
	mustCall(t, m, "get_driver_results", map[string]any{"filter": filter}, &out)
	if len(out.Drivers) != 2 {
		t.Fatalf("got %d Drivers", len(out.Drivers))
	}
	for _, d := range out.Drivers {
		if d.Change == nil || d.Change.Delta != nil {
			t.Errorf("%s change should be hidden", d.Key)
		}
		if d.Key == "documentation" && (d.Score != nil || d.Responses != nil) {
			t.Error("MCP released score or sample size for two applicable ratings")
		}
		if d.Key == "focus_time" && (d.Responses == nil || *d.Responses != 3 || webPercent(d.Score) != "33.3%") {
			t.Error("MCP lost the recorded Team")
		}
	}
}

func TestResultsPrivacyRechecksCommentAudience(t *testing.T) {
	h, ids := driverDetailFixture(t)
	c := admin(t, h)
	m := connectMCPAdmin(t, h, seed.People[0])
	var teams mcpTeams
	mustCall(t, m, "list_teams", nil, &teams)
	base := "/results/" + ids[2]
	const text = "Product docs are thin"
	// Same Admin sessions throughout. A Team filter cannot narrow named Comments.
	check := func(want bool) {
		t.Helper()
		page := c.Get(base + "/drivers/documentation/comments")
		if strings.Contains(page.Body, text) != want || !strings.Contains(page.Body, "Search is slow") {
			t.Errorf("web: want Limited visibility %t and a Global Comment", want)
		}
		var out mcpComments
		mustCall(t, m, "get_comments", map[string]any{"key": "documentation"}, &out)
		count := 2
		if want {
			count++
		}
		if len(out.Comments) != count || slices.ContainsFunc(out.Comments, func(v mcpComment) bool { return v.Text == text }) != want {
			t.Errorf("MCP: unexpected Comments %v", out.Comments)
		}
		rows := getCSV(t, c, base+"?format=csv&filter=team:"+strconv.Itoa(teams.id(t, "Platform")))
		idx := slices.IndexFunc(rows, func(row []string) bool { return row[0] == "Documentation" })
		if idx < 0 || len(rows[idx]) < 6 || rows[idx][5] != strconv.Itoa(count) {
			t.Errorf("wrong visible count in CSV: %v", rows)
		}
		for _, row := range rows {
			if strings.Contains(strings.Join(row, ","), text) {
				t.Error("CSV includes Comment text")
			}
		}
	}
	check(true) // Engineering is Product Engineering's direct parent.
	// The author's current Team is irrelevant. The viewer's Team is live.
	move := func(index int, team string) {
		t.Helper()
		if res := c.PostForm("/admin/people/"+seed.People[index].SlackUserID+"/team", url.Values{"team_id": {strconv.Itoa(teams.id(t, team))}}); res.Status != http.StatusSeeOther {
			t.Fatalf("move: %d %s", res.Status, res.Body)
		}
	}
	move(7, "Design")
	check(true)
	move(0, "Design")
	check(false)
	// Make Design the new parent. Membership of the author at opening
	// stays fixed, while the parent relationship follows the current tree.
	if res := c.PostForm(teamURLPath(teams.id(t, "Product Engineering"))+"/move", url.Values{"parent_id": {strconv.Itoa(teams.id(t, "Design"))}}); res.Status != http.StatusSeeOther {
		t.Fatalf("move Team: %d %s", res.Status, res.Body)
	}
	check(true)
	move(0, "Product Engineering")
	check(true)
}

func TestResultsPrivacyBeforeClose(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	scheduleAndOpen(t, h, c)
	id := strings.TrimSuffix(strings.TrimPrefix(snapshotClosePath(t, c), snapshotSettings+"/"), "/close")
	for _, suffix := range []string{"", "?format=csv", "/drivers/documentation/comments"} {
		if res := c.Get("/results/" + id + suffix); res.Status != http.StatusNotFound {
			t.Errorf("Open Snapshot %s: got %d, want 404", suffix, res.Status)
		}
	}
	m := connectMCPAdmin(t, h, seed.People[0])
	snapshotID, err := strconv.Atoi(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_driver_results", "get_comments"} {
		if result := callTool(t, m, tool, map[string]any{"snapshot_id": snapshotID}, nil); !result.IsError {
			t.Errorf("%s returned an Open Snapshot", tool)
		}
	}
}
