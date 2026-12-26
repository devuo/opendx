package app_test

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/seed"
)

func TestDriversResultsPublishOnClose(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time", "feedback_loop"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	setOrganization := func(name string) {
		t.Helper()
		if res := a.PostForm("/settings/organization", url.Values{"organization_name": {name}}); res.Status != http.StatusSeeOther {
			t.Fatalf("set organization: %d %s", res.Status, res.Body)
		}
	}
	setOrganization("Original Organization")
	scheduleAndOpen(t, h, a)
	var viewer *apptest.Client
	for i, ratings := range []struct{ documentation, focus, feedback string }{
		{"5", "3", "5"}, {"4", "3", "5"}, {"2", "3", "0"}, {"0", "3", "0"},
	} {
		c := h.Client()
		c.LoginAs(seed.People[i+1].SlackUserID)
		viewer = c
		path := surveyPath(t, c)
		values := url.Values{"driver:documentation": {ratings.documentation}, "driver:focus_time": {ratings.focus}, "driver:feedback_loop": {ratings.feedback}}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), values); res.Status != http.StatusSeeOther {
			t.Fatalf("save ratings: %d %s", res.Status, res.Body)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote("documentation", "Improve documentation", "global")); res.Status != http.StatusSeeOther {
			t.Fatalf("save Votes: %d %s", res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("finish Response: %d %s", res.Status, res.Body)
		}
	}
	closePath := snapshotClosePath(t, a)
	id := strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	path := "/results/" + id
	for _, c := range []*apptest.Client{a, viewer} {
		if res := c.Get(path); res.Status != http.StatusNotFound || strings.Contains(res.Body, "Original Organization") {
			t.Fatalf("Open Snapshot results: %d %s", res.Status, res.Body)
		}
	}
	engineering := "1" // Engineering is the first Team in the dev seed.
	for i := 1; i <= 4; i++ {
		value := "Three Respondents"
		if i == 3 {
			value = "One Respondent"
		}
		if res := a.PostForm("/admin/people/"+seed.People[i].SlackUserID+"/attributes", url.Values{"key": {"Test: cohort"}, "value": {value}}); res.Status != http.StatusSeeOther {
			t.Fatalf("set HR Attribute: %d %s", res.Status, res.Body)
		}
	}
	design := createTeam(t, a, "New Team", "")
	if res := a.PostForm("/admin/people/"+seed.People[1].SlackUserID+"/team", url.Values{"team_id": {teamID(t, design)}}); res.Status != http.StatusSeeOther {
		t.Fatalf("move Person after open: %d %s", res.Status, res.Body)
	}
	setOrganization("Renamed Organization")
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}
	if res := h.Client().Get(path); res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login?next="+url.QueryEscape(path) {
		t.Fatalf("signed-out results: %d %s", res.Status, res.Body)
	}
	res := viewer.Get(path + "?sort=score&direction=desc")
	for _, want := range []string{"Experience Index", ">33<", "66.7%", "0.0%", "Hidden", "At Original Organization, when I need to understand a system or a process", "<progress"} {
		if res.Status != http.StatusOK || !strings.Contains(res.Body, want) {
			t.Errorf("closed results missing %q (%d): %s", want, res.Status, res.Body)
		}
	}
	// The shell names the Organization as it is now; the results keep the wording asked.
	if page := mainContent(t, res.Body); strings.Contains(page, "Renamed Organization") || strings.Contains(page, "100.0%") {
		t.Error("results expose current wording or a score based on two ratings")
	}
	if strings.Index(res.Body, "Documentation") > strings.Index(res.Body, "Focus time") ||
		strings.Index(res.Body, "Focus time") > strings.Index(res.Body, "Feedback loop") {
		t.Error("descending Driver scores are out of order or a hidden score was ranked")
	}
	filtered := viewer.Get(path + "?filter=team:" + engineering)
	if filtered.Status != http.StatusOK || !strings.Contains(filtered.Body, "66.7%") ||
		!strings.Contains(filtered.Body, `value="team:`+engineering+`" selected`) {
		t.Fatalf("Engineering results lost sub-Team or recorded Team membership: %d %s", filtered.Status, filtered.Body)
	}
	empty := viewer.Get(path + "?filter=team:" + teamID(t, design))
	if empty.Status != http.StatusOK || strings.Contains(empty.Body, "<progress") || !strings.Contains(empty.Body, "Hidden") {
		t.Fatalf("Team with no Responses in the Snapshot: %d %s", empty.Status, empty.Body)
	}

	resultWithFilter := func(value string) *apptest.Response {
		return viewer.Get(path + "?" + url.Values{"filter": {value}}.Encode())
	}
	three := resultWithFilter("hr:Test%3A+cohort:Three+Respondents")
	if three.Status != http.StatusOK || strings.Count(three.Body, "<progress") != 1 ||
		!strings.Contains(three.Body, `value="hr:Test%3A+cohort:Three+Respondents" selected`) {
		t.Fatalf("HR Attribute did not select three Responses (two applicable Documentation ratings): %d %s", three.Status, three.Body)
	}
	for _, filter := range []string{"hr:Test%3A+cohort:One+Respondent"} {
		small := resultWithFilter(filter)
		if small.Status != http.StatusOK || strings.Contains(small.Body, "<progress") ||
			strings.Contains(mainContent(t, small.Body), "ring-inset") || !strings.Contains(small.Body, "Hidden") {
			t.Fatalf("filter %s exposed a small aggregate or delta: %d %s", filter, small.Status, small.Body)
		}
		summary := viewer.Get(path + "/summary?" + url.Values{"filter": {filter}}.Encode())
		for _, label := range []string{"Experience Index", "Participation"} {
			card := summaryCard(t, summary.Body, label)
			if !strings.Contains(card, ">Hidden<") || strings.Contains(card, "ring-inset") {
				t.Errorf("%s should be hidden with no Change badge: %s", label, card)
			}
		}
	}
	if strings.Contains(res.Body, "Writes code") || resultWithFilter("writes-code:yes").Status != http.StatusBadRequest {
		t.Fatal("results expose the removed filter")
	}
	combined := viewer.Get(path + "?filter=team:" + engineering + "&filter=team:" + teamID(t, design))
	if combined.Status != http.StatusBadRequest || strings.Count(filtered.Body, `name="filter"`) != 1 ||
		strings.Contains(filtered.Body, ` multiple`) {
		t.Fatal("results expose a way to combine filters")
	}

}

func TestDevSeedPublishesHistoricalDrivers(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	res := c.Get("/results")
	if res.Status != http.StatusOK || !strings.Contains(res.Body, "<progress") {
		t.Fatalf("seeded Results: %d %s", res.Status, res.Body)
	}
	options := resultsSnapshotOptions(t, res.Body, "snapshot")
	if len(options) != 3 {
		t.Fatalf("Snapshot picker is missing distinct dates in newest-first order: %v", options)
	}
	var previous time.Time
	for _, option := range options {
		date, err := time.Parse("2 Jan 2006", option[2])
		if err != nil || (!previous.IsZero() && !date.Before(previous)) {
			t.Fatalf("Snapshot picker is missing distinct dates in newest-first order: %v", options)
		}
		previous = date
	}

	res = c.Get("/results?snapshot=" + options[2][1])
	if res.Status != http.StatusOK || !strings.Contains(res.Body, `value="`+options[2][1]+`" selected`) || !strings.Contains(res.Body, "<progress") {
		t.Fatalf("select older Snapshot: %d %s", res.Status, res.Body)
	}
}

func resultsSnapshotOptions(t *testing.T, body, name string) [][]string {
	t.Helper()
	match := regexp.MustCompile(`<select [^>]*name="` + name + `"[^>]*>(.*?)</select>`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("missing %s picker", name)
	}
	return regexp.MustCompile(`<option value="([0-9]+)"[^>]*>([^<]+)</option>`).FindAllStringSubmatch(match[1], -1)
}

func TestDriverComparisonUsesOlderSnapshotsAndSurvivesSorting(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	initial := c.Get("/results")
	snapshots := resultsSnapshotOptions(t, initial.Body, "snapshot")
	if len(snapshots) != 3 {
		t.Fatalf("expected three seeded Snapshots, got %v", snapshots)
	}
	comparisons := resultsSnapshotOptions(t, initial.Body, "compare")
	if len(comparisons) != 2 || comparisons[0][1] != snapshots[1][1] || comparisons[1][1] != snapshots[2][1] ||
		!strings.Contains(comparisons[0][0], " selected") {
		t.Fatalf("expected previous Snapshot selected by default and oldest available, got %v", comparisons)
	}

	path := "/results/" + snapshots[0][1] + "?compare=" + snapshots[2][1] + "&filter=team:1"
	older := c.Get(path)
	if older.Status != http.StatusOK || !strings.Contains(older.Body, "Score change") ||
		!regexp.MustCompile(`[+−][0-9]+\.[0-9]`).MatchString(older.Body) || older.Body == initial.Body {
		t.Fatalf("missing comparison against oldest Snapshot: %d", older.Status)
	}
	score := func(body string) float64 {
		t.Helper()
		m := regexp.MustCompile(`<th scope="row"[^>]*><a [^>]*>Documentation</a><p[^<]*</p></th>.*?<progress [^>]*value="([^"]+)"`).FindStringSubmatch(body)
		if len(m) != 2 {
			t.Fatal("missing Documentation score")
		}
		value, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	prior := c.Get("/results/" + snapshots[2][1] + "?filter=team:1")
	want := strings.ReplaceAll(fmt.Sprintf("%+.1f", score(older.Body)-score(prior.Body)), "-", "−")
	row := regexp.MustCompile(`<th scope="row"[^>]*><a [^>]*>Documentation</a><p.*?</tr>`).FindString(older.Body)
	if !strings.Contains(row, want) {
		t.Fatalf("Documentation comparison should contain %q: %s", want, row)
	}
	link := regexp.MustCompile(`href="([^"]*sort=score[^"]*)"`).FindStringSubmatch(older.Body)
	if len(link) != 2 {
		t.Fatal("missing score sort link")
	}
	copied := html.UnescapeString(link[1])
	fresh := h.Client()
	fresh.LoginAs(seed.People[2].SlackUserID)
	if !strings.Contains(copied, "compare="+snapshots[2][1]) || !strings.Contains(copied, "filter=team%3A1") || mainContent(t, fresh.Get(copied).Body) != mainContent(t, c.Get(copied).Body) {
		t.Fatalf("copied URL failed to reproduce the comparison and sort: %s", copied)
	}
}

func TestDriverComparisonShowsNAForMissingQuestion(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	initial := c.Get("/results")
	published := resultsSnapshotOptions(t, initial.Body, "snapshot")
	if len(published) < 2 {
		t.Fatal("expected historical Snapshots")
	}

	// Set up an older Snapshot that never asked Documentation. Its ratings
	// are irrelevant without the corresponding frozen question.
	ctx := context.Background()
	client, _, err := db.Open(ctx, h.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := strconv.Atoi(published[1][1])
	if err != nil {
		t.Fatal(err)
	}
	older, err := client.Snapshot.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	questions := slices.DeleteFunc(older.Questions, func(q schema.SnapshotQuestion) bool {
		return q.Kind == "driver" && q.Key == "documentation"
	})
	if err := older.Update().SetQuestions(questions).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	res := c.Get("/results/" + published[0][1])
	documentation := regexp.MustCompile(`<th scope="row"[^>]*><a [^>]*>Documentation</a><p.*?</tr>`).FindString(res.Body)
	if res.Status != http.StatusOK || !strings.Contains(documentation, "<progress") ||
		!strings.Contains(documentation, ">N/A</td>") {
		t.Fatalf("Driver missing from comparison Snapshot should show N/A beside the current score: %d %s", res.Status, documentation)
	}
}
