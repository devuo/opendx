package app_test

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/seed"
)

// workflowResponse is one Response in a published Snapshot, by seed.People index.
type workflowResponse struct {
	person    int
	ratings   map[string]int
	workflows map[string]float64
	votes     map[string]schema.DriverVote
}

type workflowSnapshot struct {
	sendDate  time.Time
	questions []schema.SnapshotQuestion
	responses []workflowResponse
}

func floatPtr(v float64) *float64 { return &v }

var (
	ciWait = schema.SnapshotQuestion{
		Kind: "workflow", Key: "ci_wait", Name: "Waiting on CI",
		SurveyItem: "How many hours a week do you wait for CI?", Unit: "hours/week",
		Options: []schema.AnswerOption{
			{Label: "Less than 1 hour", Value: 0.5}, {Label: "1 to 2 hours", Value: 1.5},
			{Label: "2 to 4 hours", Value: 3}, {Label: "4 to 8 hours", Value: 6},
		},
		OptimalMax: floatPtr(2), LowerIsBetter: true, TimeLoss: true,
	}
	deployFrequency = schema.SnapshotQuestion{
		Kind: "workflow", Key: "deploy_frequency", Name: "Deploy frequency",
		SurveyItem: "How often do you deploy?", Unit: "times/month",
		Options: []schema.AnswerOption{
			{Label: "Daily", Value: 40}, {Label: "Weekly", Value: 20}, {Label: "Every few days", Value: 10},
			{Label: "Monthly", Value: 3}, {Label: "Rarely", Value: 0.5},
		},
		OptimalMin: floatPtr(10),
	}
	flakyReruns = schema.SnapshotQuestion{
		Kind: "workflow", Key: "flaky_reruns", Name: "Flaky reruns",
		SurveyItem: "How often do you rerun flaky tests?", Unit: "times/week",
		Options:    []schema.AnswerOption{{Label: "Never", Value: 0}, {Label: "Often", Value: 4}},
		OptimalMax: floatPtr(2), LowerIsBetter: true,
	}
	documentationDriver = schema.SnapshotQuestion{
		Kind: "driver", Key: "documentation", Name: "Documentation",
		SurveyItem: "Documentation helps me.", WorkflowKeys: []string{"ci_wait"},
	}
	focusDriver = schema.SnapshotQuestion{
		Kind: "driver", Key: "focus_time", Name: "Focus time", SurveyItem: "I can focus.",
	}
)

// publishWorkflowHistory replaces the seeded history with closed Snapshots, oldest first.
func publishWorkflowHistory(t *testing.T, h *apptest.Harness, snapshots []workflowSnapshot) []string {
	t.Helper()
	ctx := context.Background()
	client, _, err := db.Open(ctx, h.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Response.Delete().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Respondent.Delete().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Snapshot.Delete().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range snapshots {
		row, err := client.Snapshot.Create().SetState("Closed").SetWeeks(1).SetSendDate(s.sendDate).SetQuestions(s.questions).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, strconv.Itoa(row.ID))
		for _, r := range s.responses {
			p, err := client.Person.Query().Where(person.SlackUserID(seed.People[r.person].SlackUserID)).WithTeam().Only(ctx)
			if err != nil {
				t.Fatal(err)
			}
			respondent, err := client.Respondent.Create().SetSnapshot(row).SetPerson(p).SetPersonName(p.Name).
				SetTeamID(p.Edges.Team.ID).SetTeamName(p.Edges.Team.Name).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			create := client.Response.Create().SetRespondent(respondent).SetDriverRatings(r.ratings).SetDriverVotes(r.votes)
			if r.workflows != nil {
				create.SetWorkflowAnswers(r.workflows)
			}
			if err := create.Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ids
}

// workflowResultsFixture publishes three Snapshots. The oldest froze ci_wait
// before Workflows were asked, so it has no Workflow answers. The latest has:
//
//	ci_wait: Platform 1.5, 1.5, 3; Product Engineering 6, 3, 6
//	deploy_frequency: 40, 20, 10, 3, 0.5
//	flaky_reruns: 0, 0 (too few to show)
func workflowResultsFixture(t *testing.T) (*apptest.Harness, []string) {
	h := apptest.New(t)
	docs := func(r int) map[string]int { return map[string]int{"documentation": r, "focus_time": 3} }
	ids := publishWorkflowHistory(t, h, []workflowSnapshot{
		{
			sendDate:  time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC),
			questions: []schema.SnapshotQuestion{documentationDriver, ciWait},
			responses: []workflowResponse{
				{person: 1, ratings: docs(4)}, {person: 2, ratings: docs(4)}, {person: 3, ratings: docs(4)},
			},
		},
		{
			sendDate:  time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC),
			questions: []schema.SnapshotQuestion{documentationDriver, ciWait},
			responses: []workflowResponse{
				{person: 1, ratings: docs(4), workflows: map[string]float64{"ci_wait": 3}},
				{person: 2, ratings: docs(4), workflows: map[string]float64{"ci_wait": 3}},
				{person: 3, ratings: docs(4), workflows: map[string]float64{"ci_wait": 6}},
				{person: 7, ratings: docs(4), workflows: map[string]float64{"ci_wait": 6}},
			},
		},
		{
			sendDate:  time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
			questions: []schema.SnapshotQuestion{documentationDriver, focusDriver, ciWait, deployFrequency, flakyReruns},
			responses: []workflowResponse{
				{person: 1, ratings: docs(5), workflows: map[string]float64{"ci_wait": 1.5, "deploy_frequency": 40, "flaky_reruns": 0},
					votes: map[string]schema.DriverVote{"documentation": global("CI is slow to find docs for")}},
				{person: 2, ratings: docs(4), workflows: map[string]float64{"ci_wait": 1.5, "deploy_frequency": 20, "flaky_reruns": 0}},
				{person: 3, ratings: docs(4), workflows: map[string]float64{"ci_wait": 3, "deploy_frequency": 10}},
				{person: 7, ratings: docs(2), workflows: map[string]float64{"ci_wait": 6, "deploy_frequency": 3},
					votes: map[string]schema.DriverVote{"documentation": {Comment: "Builds break without docs", Visibility: schema.CommentLimited}}},
				{person: 8, ratings: docs(1), workflows: map[string]float64{"ci_wait": 3, "deploy_frequency": 0.5},
					votes: map[string]schema.DriverVote{"focus_time": global("Too many meetings")}},
				{person: 9, ratings: docs(3), workflows: map[string]float64{"ci_wait": 6}},
			},
		},
	})
	return h, ids
}

var (
	workflowTableRows = regexp.MustCompile(`(?s)<tr data-workflow="([^"]+)">(.*?)</tr>`)
	workflowCells     = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
)

// workflowTable returns the text of each Workflow row's cells, by key.
func workflowTable(t *testing.T, body string) map[string][]string {
	t.Helper()
	rows := map[string][]string{}
	for _, m := range workflowTableRows.FindAllStringSubmatch(body, -1) {
		var cells []string
		for _, c := range workflowCells.FindAllStringSubmatch(m[2], -1) {
			cells = append(cells, resultCellText(c[1]))
		}
		rows[m[1]] = cells
	}
	return rows
}

func TestWorkflowsTableMatchesTheFormulas(t *testing.T) {
	h, ids := workflowResultsFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)

	drivers := c.Get("/results/" + ids[2])
	if !strings.Contains(drivers.Body, `href="/results/`+ids[2]+`/workflows?compare=`+ids[1]+`"`) {
		t.Fatalf("results tabs have no Workflows tab: %s", drivers.Body)
	}
	res := c.Get("/results/" + ids[2] + "/workflows")
	if res.Status != http.StatusOK {
		t.Fatalf("Workflows tab: %d %s", res.Status, res.Body)
	}
	if !strings.Contains(res.Body, `href="/results/`+ids[2]+`/workflows?compare=`+ids[1]+`" aria-current="page"`) {
		t.Error("Workflows tab is not marked current")
	}
	rows := workflowTable(t, res.Body)
	// Columns: average, change, Optimal range, % in target, annualized cost, responses.
	want := map[string][]string{
		// (1.5+1.5+3+6+3+6)/6 = 3.5; 2 of 6 at most 2; 3.5 × 48 = 168; 3.5 − 4.5 = −1.
		"ci_wait": {"3.5 hours/week", "↓ −1.0 hours/week", "2 hours/week or less Lower is better", "33.3%", "168 hours/year", "6"},
		// (40+20+10+3+0.5)/5 = 14.7; 3 of 5 at least 10; not asked before.
		"deploy_frequency": {"14.7 times/month", "N/A", "10 times/month or more Higher is better", "60.0%", "—", "5"},
		"flaky_reruns":     {"Hidden", "N/A", "2 times/week or less Lower is better", "Hidden", "—", "Hidden"},
	}
	for key, cells := range want {
		if got := rows[key]; strings.Join(got, " | ") != strings.Join(cells, " | ") {
			t.Errorf("%s row = %q, want %q", key, got, cells)
		}
	}
	if !strings.Contains(res.Body, `href="/results/`+ids[2]+`/workflows/ci_wait"`) {
		t.Error("Workflows table doesn't link to the Workflow detail view")
	}

	// The results filter applies: Platform alone is 1.5, 1.5, 3.
	platform := findTeamFilter(t, res.Body, "Platform")
	filtered := workflowTable(t, c.Get("/results/"+ids[2]+"/workflows?filter="+platform).Body)
	if got := filtered["ci_wait"]; len(got) < 5 || got[0] != "2 hours/week" || got[3] != "66.7%" || got[4] != "96 hours/year" {
		t.Errorf("Platform ci_wait row = %q", got)
	}
	// Platform's deploy frequency would reveal the two answers outside Platform.
	if got := filtered["deploy_frequency"]; strings.Join(got, " | ") != "Hidden | N/A | 10 times/month or more Higher is better | Hidden | — | Hidden" {
		t.Errorf("Platform deploy_frequency should be hidden: %q", got)
	}
	// A delta would reveal Platform's comparison score, which in turn would
	// reveal the one comparison answer outside Platform.
	if got := filtered["ci_wait"]; len(got) != 6 || got[1] != "Hidden" {
		t.Errorf("Platform ci_wait comparison should be hidden: %q", got)
	}
	comparison := workflowTable(t, c.Get("/results/"+ids[1]+"/workflows?filter="+platform).Body)
	if got := comparison["ci_wait"]; strings.Join(got, " | ") != "Hidden | N/A | 2 hours/week or less Lower is better | Hidden | Hidden | Hidden" {
		t.Errorf("Platform ci_wait comparison Snapshot should hide the entire score: %q", got)
	}

	// A Snapshot that froze Workflows before they were asked lists none.
	legacy := c.Get("/results/" + ids[0] + "/workflows")
	if legacy.Status != http.StatusOK || len(workflowTable(t, legacy.Body)) != 0 || !strings.Contains(legacy.Body, "didn't ask any Workflows") {
		t.Fatalf("legacy Snapshot Workflows: %d %s", legacy.Status, legacy.Body)
	}
	if res := h.Client().Get("/results/" + ids[2] + "/workflows"); res.Status != http.StatusSeeOther {
		t.Fatalf("signed-out Workflows tab: %d", res.Status)
	}
}

var teamFilterOption = regexp.MustCompile(`<option value="(team:[0-9]+)"[^>]*>([^<]+)</option>`)

func findTeamFilter(t *testing.T, body, name string) string {
	t.Helper()
	for _, m := range teamFilterOption.FindAllStringSubmatch(body, -1) {
		if m[2] == name {
			return m[1]
		}
	}
	t.Fatalf("no filter option for Team %s", name)
	return ""
}

func TestWorkflowDetailTabs(t *testing.T) {
	h, ids := workflowResultsFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	base := "/results/" + ids[2] + "/workflows/ci_wait"

	for path, wants := range map[string][]string{
		base: {
			"How many hours a week do you wait for CI?", "3.5 hours/week", "33.3%", "168 hours/year",
			"2 hours/week or less", "Lower is better",
			// Each answer's share: 1.5 ×2, 3 ×2, 6 ×2 of 6.
			"1 to 2 hours: 33.3%", "Less than 1 hour: 0.0%",
			// The trend follows the key and skips the Snapshot that didn't ask it.
			"7 Sep 2026: not asked", "5 Oct 2026: average 4.5 hours/week", "2 Nov 2026: average 3.5 hours/week",
		},
		base + "/breakdowns": {"Platform", "Product Engineering", "Engineering"},
		base + "/drivers":    {`href="/results/` + ids[2] + `/drivers/documentation"`, "Documentation"},
		base + "/comments":   {"CI is slow to find docs for", "Ben Okafor"},
	} {
		res := c.Get(path)
		if res.Status != http.StatusOK {
			t.Errorf("%s: %d %s", path, res.Status, res.Body)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(res.Body, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
		if !strings.Contains(res.Body, `aria-current="page" href="`+path+`"`) {
			t.Errorf("%s: tab is not marked current", path)
		}
	}
	for _, path := range []string{
		base + "/unknown", base + "/overview",
		"/results/" + ids[2] + "/workflows/nope",
		"/results/" + ids[1] + "/workflows/deploy_frequency",
		"/results/" + ids[0] + "/workflows/ci_wait",
	} {
		if res := c.Get(path); res.Status != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, res.Status)
		}
	}

	related := c.Get(base + "/drivers")
	if strings.Contains(related.Body, `/drivers/focus_time"`) {
		t.Error("Related driver tab lists an unrelated Driver")
	}
	comments := c.Get(base + "/comments")
	if strings.Contains(comments.Body, "Builds break without docs") || strings.Contains(comments.Body, "Too many meetings") {
		t.Error("Comments show a Limited Comment from another Team, or one on an unrelated Driver")
	}
	product := h.Client()
	product.LoginAs(seed.People[8].SlackUserID)
	if res := product.Get(base + "/comments"); !strings.Contains(res.Body, "Builds break without docs") {
		t.Error("the author's Team should see the Limited Comment")
	}

	// Annualized cost is only for time loss Workflows.
	deploy := c.Get("/results/" + ids[2] + "/workflows/deploy_frequency")
	if deploy.Status != http.StatusOK || strings.Contains(deploy.Body, "Annualized cost") || strings.Contains(deploy.Body, "hours/year") {
		t.Errorf("non time loss Workflow shows an annualized cost: %d", deploy.Status)
	}
	if !strings.Contains(c.Get("/results/"+ids[2]+"/workflows/deploy_frequency/drivers").Body, "no related Drivers") {
		t.Error("a Workflow without related Drivers should say so")
	}
}

func TestWorkflowDetailBreakdownsHideSmallTeams(t *testing.T) {
	h, ids := workflowResultsFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	res := c.Get("/results/" + ids[2] + "/workflows/ci_wait/breakdowns")
	for team, want := range map[string][]string{
		"Engineering":         {"3.5 hours/week", "33.3%", ">6</td>"},
		"Platform":            {"2 hours/week", "66.7%", ">3</td>"},
		"Product Engineering": {"5 hours/week", "0.0%", ">3</td>"},
	} {
		row := breakdownRow(t, res.Body, team)
		for _, w := range want {
			if !strings.Contains(row, w) {
				t.Errorf("%s row missing %q: %s", team, w, row)
			}
		}
	}
	if breakdownRow(t, res.Body, "Design") != "" {
		t.Error("Breakdowns show a Team with no answers")
	}
	// deploy_frequency: Platform 3 answers, Product Engineering 2. Engineering
	// minus Platform, or the whole Snapshot minus Platform, would reveal
	// Product Engineering's 2 answers, so both are hidden.
	deploy := c.Get("/results/" + ids[2] + "/workflows/deploy_frequency/breakdowns")
	for _, team := range []string{"Engineering", "Platform"} {
		if row := breakdownRow(t, deploy.Body, team); !strings.Contains(row, "Hidden") || strings.Contains(row, "times/month") {
			t.Errorf("%s should be hidden to protect Product Engineering: %s", team, row)
		}
	}
}

func TestDriverAndWorkflowLinkInBothDirections(t *testing.T) {
	h, ids := workflowResultsFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)

	driver := "/results/" + ids[2] + "/drivers/documentation"
	if res := c.Get(driver); !strings.Contains(res.Body, `href="`+driver+`/workflows"`) {
		t.Fatalf("Driver detail has no Related workflows tab: %s", res.Body)
	}
	related := c.Get(driver + "/workflows")
	if related.Status != http.StatusOK || !strings.Contains(related.Body, `aria-current="page" href="`+driver+`/workflows"`) {
		t.Fatalf("Related workflows tab: %d %s", related.Status, related.Body)
	}
	workflow := "/results/" + ids[2] + "/workflows/ci_wait"
	if !strings.Contains(related.Body, `href="`+workflow+`"`) || !strings.Contains(related.Body, "3.5 hours/week") {
		t.Errorf("Related workflows tab doesn't link to its Workflow: %s", related.Body)
	}
	if strings.Contains(related.Body, "/workflows/deploy_frequency") {
		t.Error("Related workflows tab lists an unrelated Workflow")
	}
	if res := c.Get(workflow + "/drivers"); !strings.Contains(res.Body, `href="`+driver+`"`) {
		t.Errorf("Related driver tab doesn't link back to the Driver: %s", res.Body)
	}
	if res := c.Get("/results/" + ids[2] + "/drivers/focus_time/workflows"); !strings.Contains(res.Body, "no related Workflows") {
		t.Errorf("a Driver without related Workflows should say so: %s", res.Body)
	}
	// The legacy Snapshot never asked its frozen Workflows.
	if res := c.Get("/results/" + ids[0] + "/drivers/documentation/workflows"); strings.Contains(res.Body, "/workflows/ci_wait") {
		t.Error("Related workflows tab links to a Workflow the Snapshot didn't ask")
	}
}

func TestSnapshotWithoutResponsesListsItsWorkflowsHidden(t *testing.T) {
	h := apptest.New(t)
	ids := publishWorkflowHistory(t, h, []workflowSnapshot{{
		sendDate:  time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		questions: []schema.SnapshotQuestion{documentationDriver, ciWait},
	}})
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	if got := workflowTable(t, c.Get("/results/"+ids[0]+"/workflows").Body)["ci_wait"]; len(got) == 0 || got[0] != "Hidden" {
		t.Fatalf("ci_wait row = %q, want it listed and hidden", got)
	}
	if res := c.Get("/results/" + ids[0] + "/workflows/ci_wait"); res.Status != http.StatusOK {
		t.Fatalf("Workflow detail: %d", res.Status)
	}
}
