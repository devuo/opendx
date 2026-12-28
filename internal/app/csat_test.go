package app_test

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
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

const csatSettings = snapshotSettings + "/csat"

var (
	surveyCSATField = regexp.MustCompile(`name="csat:([^"]+)"`)
	customCSATLink  = regexp.MustCompile(`href="/settings/snapshot/csat/(custom-[^"/]+)/audience"`)
)

func surveyCSATKeys(body string) []string {
	var keys []string
	for _, match := range surveyCSATField.FindAllStringSubmatch(body, -1) {
		if !slices.Contains(keys, match[1]) {
			keys = append(keys, match[1])
		}
	}
	slices.Sort(keys)
	return keys
}

// checkboxValue finds the value of the checkbox labelled label on a page.
func checkboxValue(t *testing.T, body, name, label string) string {
	t.Helper()
	re := regexp.MustCompile(`name="` + name + `" value="([^"]+)"[^>]*/?>\s*` + regexp.QuoteMeta(label) + `\s*<`)
	match := re.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("no %s checkbox labelled %q: %s", name, label, body)
	}
	return match[1]
}

// setAudience narrows a CSAT item's Audience to the labelled Teams and Attributes.
func setAudience(t *testing.T, a *apptest.Client, key string, teams, attributes []string) {
	t.Helper()
	page := a.Get(csatSettings + "/" + key + "/audience")
	if page.Status != http.StatusOK {
		t.Fatalf("Audience page for %s: %d %s", key, page.Status, page.Body)
	}
	form := url.Values{}
	for _, label := range teams {
		form.Add("team", checkboxValue(t, page.Body, "team", label))
	}
	for _, label := range attributes {
		form.Add("attribute", checkboxValue(t, page.Body, "attribute", label))
	}
	if res := a.PostForm(csatSettings+"/"+key+"/audience", form); res.Status != http.StatusSeeOther {
		t.Fatalf("save Audience for %s: %d %s", key, res.Status, res.Body)
	}
}

// answerUntilCSAT saves the Driver ratings, Attribute answers and one Vote,
// and returns the survey path, now on the CSAT step.
func answerUntilCSAT(t *testing.T, c *apptest.Client, attributes url.Values) string {
	t.Helper()
	path := surveyPath(t, c)
	page := c.Get(path)
	values := url.Values{}
	for key, v := range attributes {
		values[key] = v
	}
	for _, key := range surveyDriverKeys(page.Body) {
		values.Set("driver:"+key, "3")
	}
	if res := c.PostForm(surveyFormAction(t, page), values); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote("documentation", "Needs work", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("save Votes: %d %s", res.Status, res.Body)
	}
	return path
}

func TestCSATAudienceDecidesWhoRatesEachItem(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(attributesPath, url.Values{
		"name": {"Role"}, "prompt": {"Which part of the stack do you work on?"}, "option": {"Backend", "Frontend"},
	}); res.Status != http.StatusSeeOther {
		t.Fatalf("add Attribute: %d %s", res.Status, res.Body)
	}

	// A custom CSAT item for an internal tool.
	if res := a.PostForm(csatSettings+"/new", url.Values{"name": {"Deploy bot"}, "description": {"The chat bot that ships releases."}}); res.Status != http.StatusSeeOther {
		t.Fatalf("add custom CSAT item: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(csatSettings+"/new", url.Values{"name": {"  "}}); res.Status != http.StatusBadRequest {
		t.Fatalf("blank custom CSAT item: %d", res.Status)
	}
	settings := a.Get(snapshotSettings)
	match := customCSATLink.FindStringSubmatch(settings.Body)
	if match == nil || !strings.Contains(settings.Body, "Deploy bot") {
		t.Fatalf("custom CSAT item missing from settings: %s", settings.Body)
	}
	custom := match[1]

	if res := a.PostForm(csatSettings, url.Values{"csat": {"ci_cd", "observability", "issue_tracker", custom}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select CSAT items: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(csatSettings, url.Values{"csat": {"unknown"}}); res.Status != http.StatusBadRequest {
		t.Fatalf("unknown CSAT item: %d", res.Status)
	}
	setAudience(t, a, "observability", []string{"Engineering"}, nil)
	setAudience(t, a, "issue_tracker", []string{"Product Engineering"}, []string{"Level: Senior"})
	setAudience(t, a, custom, nil, []string{"Role: Frontend"})

	settings = a.Get(snapshotSettings)
	for _, want := range []string{"Everyone", "Teams: Engineering", "Teams: Product Engineering · Attributes: Level: Senior", "Attributes: Role: Frontend"} {
		if !strings.Contains(settings.Body, want) {
			t.Errorf("settings missing Audience %q", want)
		}
	}
	nonAdmin := h.Client()
	nonAdmin.LoginAs(seed.People[1].SlackUserID)
	if res := nonAdmin.Get(csatSettings + "/observability/audience"); res.Status != http.StatusForbidden {
		t.Fatalf("non-Admin Audience page: %d", res.Status)
	}
	if res := nonAdmin.PostForm(csatSettings, url.Values{"csat": {"ci_cd"}}); res.Status != http.StatusForbidden {
		t.Fatalf("non-Admin CSAT selection: %d", res.Status)
	}

	scheduleAndOpen(t, h, a)
	backend, frontend := url.Values{"attribute:1": {"1"}}, url.Values{"attribute:1": {"2"}}
	for _, tc := range []struct {
		person int
		role   url.Values
		want   []string
	}{
		{1, frontend, []string{"ci_cd", custom, "observability"}},          // Platform, Mid.
		{10, backend, []string{"ci_cd", "issue_tracker", "observability"}}, // Product Engineering, Senior.
		{7, backend, []string{"ci_cd", "observability"}},                   // Product Engineering, Staff.
		{2, backend, []string{"ci_cd", "observability"}},                   // Platform, Senior.
		{14, frontend, []string{"ci_cd", custom}},                          // Design.
	} {
		c := h.Client()
		c.LoginAs(seed.People[tc.person].SlackUserID)
		path := answerUntilCSAT(t, c, tc.role)
		page := c.Get(path)
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if got := surveyCSATKeys(page.Body); !slices.Equal(got, want) {
			t.Errorf("person %d: CSAT items %v, want %v", tc.person, got, want)
		}
	}
}

func TestCSATStepTakesOptionalCommentsAndPublishesResults(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(csatSettings, url.Values{"csat": {"ci_cd", "issue_tracker"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select CSAT items: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(attributesPath, url.Values{
		"name": {"Role"}, "prompt": {"Which part of the stack do you work on?"}, "option": {"Backend", "Frontend"},
	}); res.Status != http.StatusSeeOther {
		t.Fatalf("add Attribute: %d %s", res.Status, res.Body)
	}
	setAudience(t, a, "issue_tracker", nil, []string{"Role: Frontend"})
	scheduleAndOpen(t, h, a)
	frontend := url.Values{"attribute:1": {"2"}}

	login := func(index int) *apptest.Client {
		c := h.Client()
		c.LoginAs(seed.People[index].SlackUserID)
		return c
	}
	first := login(1)
	path := answerUntilCSAT(t, first, frontend)
	page := first.Get(path)
	for _, want := range []string{"Very dissatisfied", "Very satisfied", "Not applicable", "Ratings appear only in group results", "Add named Comment"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("CSAT step missing %q", want)
		}
	}
	if !strings.Contains(page.Body, "A named Comment may reveal which answer made you eligible.") ||
		!strings.Contains(page.Body, `name="confirm-comment:issue_tracker"`) ||
		strings.Contains(page.Body, `name="confirm-comment:ci_cd"`) {
		t.Error("expected disclosure confirmation only on the Attribute-restricted item")
	}
	if strings.Contains(page.Body, "Outcomes") {
		t.Fatalf("expected the CSAT step before the Outcomes: %s", page.Body)
	}
	action := surveyFormAction(t, page)
	if res := first.PostForm(action, url.Values{
		"csat:ci_cd": {"5"}, "csat:issue_tracker": {"4"},
		"comment:issue_tracker": {"Unconfirmed feedback"}, "visibility:issue_tracker": {"limited"},
	}); res.Status != http.StatusBadRequest || !strings.Contains(res.Body, "Confirm") ||
		!strings.Contains(res.Body, "Unconfirmed feedback") {
		t.Errorf("unconfirmed Limited Comment: %d %s", res.Status, res.Body)
	}
	for name, values := range map[string]url.Values{
		"missing rating":     {"csat:ci_cd": {"5"}},
		"invalid rating":     {"csat:ci_cd": {"5"}, "csat:issue_tracker": {"9"}},
		"invalid visibility": {"csat:ci_cd": {"5"}, "csat:issue_tracker": {"4"}, "comment:ci_cd": {"Good"}, "visibility:ci_cd": {"secret"}},
	} {
		if res := first.PostForm(action, values); res.Status != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", name, res.Status)
		}
	}
	if early := first.Get(path + "?step=outcomes"); !strings.Contains(early.Body, `name="csat:ci_cd"`) {
		t.Fatalf("Outcomes shown before the CSAT step was saved: %s", early.Body)
	}
	if res := first.PostForm(path+"/outcomes", outcomeAnswers()); res.Status != http.StatusBadRequest || !strings.Contains(res.Body, `name="csat:ci_cd"`) {
		t.Fatalf("save Outcomes before CSAT: %d %s", res.Status, res.Body)
	}
	if res := first.PostForm(path+"/finish", outcomeAnswers()); res.Status != http.StatusBadRequest {
		t.Fatalf("finish before CSAT: %d %s", res.Status, res.Body)
	}
	if res := first.PostForm(path+"/allocations", url.Values{
		"not_applicable:work_types": {"1"}, "not_applicable:delivery_stages": {"1"},
	}); res.Status != http.StatusBadRequest || !strings.Contains(res.Body, "Choose one rating for each CSAT item") {
		t.Fatalf("save Allocation before CSAT: %d %s", res.Status, res.Body)
	}

	answers := map[int]url.Values{
		1: {"csat:ci_cd": {"5"}, "csat:issue_tracker": {"0"}, "comment:ci_cd": {"private-csat-payload"}, "visibility:ci_cd": {"limited"}},
		2: {"csat:ci_cd": {"4"}, "csat:issue_tracker": {"0"}, "comment:issue_tracker": {"We barely use it"}, "visibility:issue_tracker": {"global"}, "confirm-comment:issue_tracker": {"yes"}},
		3: {"csat:ci_cd": {"2"}, "csat:issue_tracker": {"0"}, "comment:ci_cd": {"   "}, "visibility:ci_cd": {"global"}},
		4: {"csat:ci_cd": {"0"}, "csat:issue_tracker": {"3"}},
	}
	for i := 1; i <= 4; i++ {
		c := first
		if i > 1 {
			c = login(i)
			path = answerUntilCSAT(t, c, frontend)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), answers[i]); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: save CSAT: %d %s", i, res.Status, res.Body)
		}
		if allocation := c.Get(path); !strings.Contains(allocation.Body, `action="`+path+`/allocations"`) ||
			!strings.Contains(allocation.Body, `href="`+path+`?step=csat"`) {
			t.Fatalf("person %d: Allocation step should follow CSAT and link back to it: %s", i, allocation.Body)
		}
		if back := c.Get(path + "?step=csat"); !strings.Contains(back.Body, `name="csat:ci_cd"`) {
			t.Fatalf("person %d: saved CSAT step is unavailable: %s", i, back.Body)
		}
		skipAllocations(t, c, path)
		if outcomes := c.Get(path); !strings.Contains(outcomes.Body, `href="`+path+`?step=allocations"`) {
			t.Fatalf("person %d: Outcomes should link back to Allocation: %s", i, outcomes.Body)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: save Outcomes: %d %s", i, res.Status, res.Body)
		}
		last := c.Get(path)
		workflows := firstWorkflowAnswers(last.Body)
		if !strings.Contains(last.Body, "Last few questions") || len(workflows) == 0 {
			t.Fatalf("person %d: expected Workflows after Outcomes: %d %s", i, last.Status, last.Body)
		}
		if res := c.PostForm(surveyFormAction(t, last), workflows); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: finish Workflows: %d %s", i, res.Status, res.Body)
		}
	}
	if strings.Contains(strings.Join(h.Logs.Lines(), "\n"), "private-csat-payload") {
		t.Fatal("survey logs contain CSAT Comment text")
	}

	closePath := snapshotClosePath(t, a)
	id := strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}
	res := first.Get("/results/" + id + "/workflows")
	if got := workflowTable(t, res.Body)["ci_wait"]; res.Status != http.StatusOK || len(got) != 6 || got[5] != "4" {
		t.Fatalf("Workflows results should include all four finished Responses: %d %q", res.Status, got)
	}

	// The Platform viewer sees the Limited Comment; the Design viewer does not.
	for _, viewer := range []struct {
		index    int
		limited  bool
		comments string
	}{{5, true, "1"}, {14, false, "0"}} {
		c := login(viewer.index)
		res := c.Get("/results/" + id + "/csat")
		row := csatRow(t, res.Body, "CI/CD system")
		// 5, 4 and 2 are applicable; Not applicable is left out.
		for _, want := range []string{"66.7%", ">3<", ">" + viewer.comments + "<"} {
			if !strings.Contains(row, want) {
				t.Errorf("viewer %d: CI/CD row missing %q: %s", viewer.index, want, row)
			}
		}
		detail := c.Get("/results/" + id + "/csat/ci_cd/comments")
		if strings.Contains(detail.Body, "private-csat-payload") != viewer.limited {
			t.Errorf("viewer %d: wrong Limited Comment visibility", viewer.index)
		}
		comments := c.Get("/results/" + id + "/csat/issue_tracker/comments").Body
		if !strings.Contains(comments, "We barely use it") || !strings.Contains(comments, seed.People[2].Name) ||
			strings.Contains(comments, "Unconfirmed feedback") {
			t.Errorf("viewer %d: missing Global Comment", viewer.index)
		}
		if row := csatRow(t, res.Body, "Issue tracker"); !strings.Contains(row, "Hidden") {
			t.Errorf("viewer %d: expected the Issue tracker score to be hidden: %s", viewer.index, row)
		}
		if overview := c.Get("/results/" + id + "/csat/ci_cd"); !strings.Contains(overview.Body, "25.0% responded Not applicable") {
			t.Errorf("viewer %d: missing Not applicable share: %s", viewer.index, overview.Body)
		}
	}
}

// csatRow returns the CSAT results table row of the named item.
func csatRow(t *testing.T, body, name string) string {
	t.Helper()
	row := regexp.MustCompile(`(?s)<tr>\s*<th[^>]*>\s*<a [^>]*>` + regexp.QuoteMeta(name) + `</a>.*?</tr>`).FindString(body)
	if row == "" {
		t.Fatalf("no CSAT row for %q: %s", name, body)
	}
	return row
}

type csatResponse struct {
	person   int
	ratings  map[string]int
	comments map[string]schema.CSATComment
}

// publishCSATHistory replaces the seeded history with closed Snapshots, oldest first.
func publishCSATHistory(t *testing.T, h *apptest.Harness, snapshots []struct {
	sendDate  time.Time
	items     [][2]string // key, name
	responses []csatResponse
}) []string {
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
		var questions []schema.SnapshotQuestion
		for _, item := range s.items {
			questions = append(questions, schema.SnapshotQuestion{Kind: "csat", Key: item[0], Name: item[1], SurveyItem: "About " + item[1] + "."})
		}
		row, err := client.Snapshot.Create().SetState("Closed").SetWeeks(1).SetSendDate(s.sendDate).SetQuestions(questions).Save(ctx)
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
			if err := client.Response.Create().SetRespondent(respondent).SetDriverRatings(map[string]int{}).
				SetCsatRatings(r.ratings).SetCsatComments(r.comments).Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ids
}

func ci(rating int) map[string]int { return map[string]int{"ci_cd": rating} }

// csatFixture publishes two Snapshots. In the current one, CI/CD has 9
// Responses: 2 Not applicable and 7 applicable ratings, 4 of them favorable.
func csatFixture(t *testing.T) (*apptest.Harness, []string) {
	h := apptest.New(t)
	type snapshot = struct {
		sendDate  time.Time
		items     [][2]string
		responses []csatResponse
	}
	ids := publishCSATHistory(t, h, []snapshot{
		{
			sendDate: time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC),
			items:    [][2]string{{"ci_cd", "CI/CD system"}},
			responses: []csatResponse{
				{person: 1, ratings: ci(5)}, {person: 2, ratings: ci(5)}, {person: 3, ratings: ci(2)}, {person: 4, ratings: ci(2)},
			},
		},
		{
			sendDate: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
			items:    [][2]string{{"ci_cd", "CI/CD system"}, {"observability", "Observability tools"}},
			responses: []csatResponse{
				{person: 1, ratings: map[string]int{"ci_cd": 5, "observability": 4}, comments: map[string]schema.CSATComment{
					"ci_cd": {Comment: "Pipelines are flaky on Fridays", Visibility: schema.CommentLimited},
				}},
				{person: 2, ratings: map[string]int{"ci_cd": 5, "observability": 4}, comments: map[string]schema.CSATComment{
					"ci_cd":         {Comment: "Fast builds", Visibility: schema.CommentGlobal},
					"observability": {Comment: "Dashboards are useful", Visibility: schema.CommentGlobal},
				}},
				{person: 3, ratings: ci(2)},
				{person: 4, ratings: ci(1)},
				{person: 7, ratings: ci(0)},
				{person: 8, ratings: ci(0)},
				{person: 14, ratings: ci(4)},
				{person: 15, ratings: ci(4)},
				{person: 16, ratings: ci(3)},
			},
		},
	})
	return h, ids
}

func TestCSATResultsTableExcludesNotApplicable(t *testing.T) {
	h, ids := csatFixture(t)
	login := func(index int) *apptest.Client {
		c := h.Client()
		c.LoginAs(seed.People[index].SlackUserID)
		return c
	}
	path := "/results/" + ids[1] + "/csat"
	if res := h.Client().Get(path); res.Status != http.StatusSeeOther {
		t.Fatalf("signed-out CSAT results: %d", res.Status)
	}
	for _, viewer := range []struct {
		index    int
		comments string
	}{{0, "2"}, {5, "2"}, {14, "1"}} {
		res := login(viewer.index).Get(path)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, `aria-current="page"`) {
			t.Fatalf("CSAT results: %d %s", res.Status, res.Body)
		}
		ci := csatRow(t, res.Body, "CI/CD system")
		for _, want := range []string{"57.1%", ">7<", "+7 pts", ">" + viewer.comments + "<", `href="/results/` + ids[1] + `/csat/ci_cd"`} {
			if !strings.Contains(ci, want) {
				t.Errorf("viewer %d: CI/CD row missing %q: %s", viewer.index, want, ci)
			}
		}
		obs := csatRow(t, res.Body, "Observability tools")
		for _, want := range []string{"Hidden", "N/A", ">1<"} {
			if !strings.Contains(obs, want) {
				t.Errorf("viewer %d: Observability row missing %q: %s", viewer.index, want, obs)
			}
		}
		if strings.Contains(obs, "100.0%") {
			t.Errorf("viewer %d: score under the Minimum group size is shown: %s", viewer.index, obs)
		}
	}

	// Filters apply to the scores.
	page := login(14).Get(path)
	design := checkboxOption(t, page.Body, "Design")
	filtered := login(14).Get(path + "?filter=" + url.QueryEscape(design))
	if row := csatRow(t, filtered.Body, "CI/CD system"); !strings.Contains(row, "66.7%") || !strings.Contains(row, ">3<") {
		t.Errorf("filtered CI/CD row: %s", row)
	}
	if res := login(14).Get("/results/" + ids[1] + "/summary"); !regexp.MustCompile(`href="/results/` + ids[1] + `/csat["?]`).MatchString(res.Body) {
		t.Error("results tabs do not link to CSAT")
	}
}

// checkboxOption finds a results filter option's value by its label.
func checkboxOption(t *testing.T, body, label string) string {
	t.Helper()
	match := regexp.MustCompile(`<option value="([^"]+)"[^>]*>` + regexp.QuoteMeta(label) + `</option>`).FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("no filter option %q", label)
	}
	return match[1]
}

func TestCSATDetailView(t *testing.T) {
	h, ids := csatFixture(t)
	login := func(index int) *apptest.Client {
		c := h.Client()
		c.LoginAs(seed.People[index].SlackUserID)
		return c
	}
	base := "/results/" + ids[1] + "/csat/ci_cd"
	c := login(5)
	for path, want := range map[string]string{
		base:                                   "22.2% responded Not applicable",
		base + "/breakdowns":                   "Platform",
		base + "/comments":                     "Fast builds",
		base + "/unknown":                      "",
		"/results/" + ids[1] + "/csat/unknown": "",
		"/results/" + ids[0] + "/csat/observability": "",
	} {
		res := c.Get(path)
		if want == "" {
			if res.Status != http.StatusNotFound {
				t.Errorf("%s: got %d, want 404", path, res.Status)
			}
			continue
		}
		if res.Status != http.StatusOK || !strings.Contains(res.Body, want) || !strings.Contains(res.Body, "About CI/CD system.") {
			t.Errorf("%s: missing %q (%d): %s", path, want, res.Status, res.Body)
		}
		if !strings.Contains(res.Body, `aria-current="page" href="`+path+`"`) {
			t.Errorf("%s: tab is not marked current", path)
		}
	}

	overview := c.Get(base).Body
	for _, want := range []string{"57.1%", "7 applicable ratings", "Bad 28.6%", "So-so 14.3%", "Good 57.1%"} {
		if !strings.Contains(overview, want) {
			t.Errorf("Overview missing %q", want)
		}
	}
	if hidden := c.Get("/results/" + ids[1] + "/csat/observability").Body; strings.Contains(hidden, "responded Not applicable") || !strings.Contains(hidden, "Hidden") {
		t.Errorf("Observability Overview should hide scores under the Minimum group size: %s", hidden)
	}

	breakdowns := c.Get(base + "/breakdowns").Body
	for team, want := range map[string]string{"Engineering": "50.0%", "Platform": "50.0%", "Design": "66.7%"} {
		if row := breakdownRow(t, breakdowns, team); !strings.Contains(row, want) {
			t.Errorf("Breakdowns: %s row %q missing %s", team, row, want)
		}
	}
	if row := breakdownRow(t, breakdowns, "Product Engineering"); row != "" {
		t.Errorf("Breakdowns show a Team with fewer than three Responses: %s", row)
	}
	if row := breakdownRow(t, breakdowns, "Platform"); !strings.Contains(row, "0 pts") {
		t.Errorf("Breakdowns: Platform change missing: %s", row)
	}

	for _, viewer := range []struct {
		index   int
		limited bool
	}{{0, true}, {2, true}, {7, false}, {14, false}} {
		body := login(viewer.index).Get(base + "/comments").Body
		if !strings.Contains(body, "Fast builds") || !strings.Contains(body, seed.People[2].Name) {
			t.Errorf("viewer %d: missing Global Comment", viewer.index)
		}
		if strings.Contains(body, "Pipelines are flaky on Fridays") != viewer.limited {
			t.Errorf("viewer %d: wrong Limited Comment visibility", viewer.index)
		}
	}
}

// Before CSAT could be selected, every Snapshot froze all CSAT items but
// never asked them. Upgrading must not make Respondents rate them or list
// them in results.
func TestCSATItemsFrozenBeforeSelectionAreNotAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opendx.db")
	sqlDB := legacyDatabase(t, path, "_add_csat.sql")
	ctx := context.Background()
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := sqlDB.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	csat := `{"kind":"csat","key":"ci_cd","name":"CI/CD system","survey_item":"Builds and deploys.","options":[{"label":"Satisfied","value":4},{"label":"Not applicable","value":0}]}`
	speed := `{"kind":"outcome","key":"speed","name":"Speed","survey_item":"How fast?","options":[{"label":"Slow","value":1},{"label":"Fast","value":4}]}`
	viewer := seed.People[0]
	exec(`INSERT INTO persons (id, slack_user_id, name, email) VALUES (1, ?, ?, ?)`, viewer.SlackUserID, viewer.Name, viewer.Email)
	exec(`INSERT INTO snapshots (id, state, send_date, weeks, questions) VALUES (1, 'Closed', '2026-09-07', 1, ?)`, "["+speed+","+csat+"]")
	exec(`INSERT INTO snapshots (id, state, send_date, weeks, questions) VALUES (2, 'Open', '2027-01-04', 1, ?)`, "["+csat+","+speed+"]")
	exec(`INSERT INTO respondents (id, person_id, person_name, team_id, team_name, snapshot_id) VALUES (1, 1, ?, 1, 'Engineering', 1)`, viewer.Name)
	exec(`INSERT INTO responses (respondent_id, driver_ratings, outcome_answers) VALUES (1, '{}', '{"speed":4}')`)
	exec(`INSERT INTO respondents (id, person_id, person_name, team_id, team_name, snapshot_id) VALUES (2, 1, ?, 1, 'Engineering', 2)`, viewer.Name)
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	h := apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
	c := h.Client()
	c.LoginAs(viewer.SlackUserID)
	empty := c.Get("/results/1/csat")
	for _, want := range []string{`This Snapshot has no CSAT items.</h2>`, `id="results-snapshot"`, `aria-describedby="csat-unavailable"`, `aria-disabled="true"`, `href="/results/1/summary">View Summary</a>`} {
		if empty.Status != http.StatusOK || !strings.Contains(empty.Body, want) {
			t.Errorf("empty CSAT results missing %q (status %d)", want, empty.Status)
		}
	}
	if strings.Contains(empty.Body, "Download CSV") || strings.Contains(empty.Body, "CI/CD system") {
		t.Error("closed Snapshot lists or exports CSAT items it never asked")
	}
	if res := c.Get("/results/1/csat/ci_cd"); res.Status != http.StatusNotFound {
		t.Errorf("CSAT detail of an item never asked: %d", res.Status)
	}

	path = surveyPath(t, c)
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), url.Values{}); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}
	if res := finishOutcomes(t, c, path, url.Values{"outcome:speed": {"4"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("finish without CSAT: %d %s", res.Status, res.Body)
	}
	if res := c.Get(path); !strings.Contains(res.Body, "Your Response was recorded") {
		t.Fatalf("Response not recorded: %s", res.Body)
	}
}
