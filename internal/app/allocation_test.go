package app_test

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

var surveyAllocationField = regexp.MustCompile(`name="allocation:([^":]+):[0-9]+"`)

// surveyAllocationKeys lists the Allocation questions on the page, in order.
func surveyAllocationKeys(body string) []string {
	var keys []string
	for _, match := range surveyAllocationField.FindAllStringSubmatch(body, -1) {
		if len(keys) == 0 || keys[len(keys)-1] != match[1] {
			keys = append(keys, match[1])
		}
	}
	return keys
}

// allocationSplit fills one Allocation question's categories in order.
func allocationSplit(values url.Values, key string, percents ...string) url.Values {
	for i, percent := range percents {
		values.Set("allocation:"+key+":"+string(rune('0'+i)), percent)
	}
	return values
}

// skipAllocations marks every Allocation question Not applicable if the
// survey is on the Allocation step.
func skipAllocations(t *testing.T, c *apptest.Client, path string) {
	t.Helper()
	page := c.Get(path)
	if !strings.Contains(page.Body, "Allocation") || !strings.Contains(page.Body, "% remaining") {
		return
	}
	values := url.Values{}
	for _, key := range surveyAllocationKeys(page.Body) {
		values.Set("not_applicable:"+key, "1")
	}
	if res := c.PostForm(surveyFormAction(t, page), values); res.Status != http.StatusSeeOther {
		t.Fatalf("skipping Allocations: %d %s", res.Status, res.Body)
	}
}

// saveRatingsAndVote saves the steps before the Allocations.
func saveRatingsAndVote(t *testing.T, c *apptest.Client) string {
	t.Helper()
	path := surveyPath(t, c)
	page := c.Get(path)
	keys := surveyDriverKeys(page.Body)
	ratings := url.Values{}
	for _, key := range keys {
		ratings.Set("driver:"+key, "4")
	}
	if res := c.PostForm(surveyFormAction(t, page), ratings); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote(keys[0], "Improve this Driver", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("save Votes: %d %s", res.Status, res.Body)
	}
	return path
}

func TestAllocationStepRefusesTotalsOtherThan100(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	path := saveRatingsAndVote(t, c)

	step := c.Get(path)
	if got := strings.Join(surveyAllocationKeys(step.Body), ","); got != "work_types,delivery_stages" {
		t.Fatalf("Allocation step should follow the Votes and ask every Allocation question, got %q: %s", got, step.Body)
	}
	for _, want := range []string{"% remaining", "Not applicable", "Refactoring and paying down technical debt", "Releasing and monitoring"} {
		if !strings.Contains(step.Body, want) {
			t.Errorf("Allocation step missing %q", want)
		}
	}
	// Finishing before the Allocations are saved is refused.
	if res := c.PostForm(strings.TrimSuffix(surveyFormAction(t, step), "/allocations")+"/finish", outcomeAnswers()); res.Status != http.StatusBadRequest {
		t.Fatalf("finish without Allocations: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(path+"/outcomes", outcomeAnswers()); res.Status != http.StatusBadRequest || !strings.Contains(res.Body, "100%") {
		t.Fatalf("save Outcomes without Allocations: %d %s", res.Status, res.Body)
	}

	action := surveyFormAction(t, step)
	valid := func() url.Values {
		values := allocationSplit(url.Values{}, "work_types", "50", "20", "10", "10", "10", "0")
		values.Set("not_applicable:delivery_stages", "1")
		return values
	}
	under := allocationSplit(valid(), "work_types", "50", "20", "10", "10", "0", "0")
	over := allocationSplit(valid(), "work_types", "50", "20", "10", "10", "10", "10")
	negative := allocationSplit(valid(), "work_types", "120", "-20", "0", "0", "0", "0")
	fraction := allocationSplit(valid(), "work_types", "50.5", "19.5", "10", "10", "10", "0")
	missing := valid()
	missing.Del("not_applicable:delivery_stages")
	unknown := valid()
	unknown.Set("allocation:work_types:6", "0")
	for name, values := range map[string]url.Values{
		"under 100": under, "over 100": over, "negative": negative, "fraction": fraction,
		"unanswered question": missing, "unknown category": unknown,
	} {
		res := c.PostForm(action, values)
		if res.Status != http.StatusBadRequest || !strings.Contains(res.Body, "100%") {
			t.Errorf("%s: %d %s", name, res.Status, res.Body)
		}
	}
	if page := c.Get(path); !strings.Contains(page.Body, "% remaining") || strings.Contains(page.Body, "Finish survey") {
		t.Fatal("a refused Allocation moved the survey on")
	}

	if res := c.PostForm(action, valid()); res.Status != http.StatusSeeOther {
		t.Fatalf("save Allocations: %d %s", res.Status, res.Body)
	}
	outcomes := c.Get(path)
	if !strings.Contains(outcomes.Body, `action="`+path+`/outcomes"`) {
		t.Fatalf("Outcomes should follow the Allocations: %s", outcomes.Body)
	}
	back := c.Get(path + "?step=allocations")
	if !strings.Contains(back.Body, `name="allocation:work_types:0" value="50"`) ||
		!regexp.MustCompile(`name="not_applicable:delivery_stages"[^>]* checked`).MatchString(back.Body) {
		t.Fatalf("going back lost the saved Allocations: %s", back.Body)
	}
	if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("finish: %d %s", res.Status, res.Body)
	}
	if res := c.Get(path); !strings.Contains(res.Body, "Your Response was recorded") {
		t.Fatalf("missing completion confirmation: %s", res.Body)
	}
}

// allocationRow returns the cells of the row labeled label in one Allocation
// question's table.
func allocationRow(t *testing.T, body, key, table, label string) []string {
	t.Helper()
	section := regexp.MustCompile(`(?s)<section id="allocation-` + key + `".*?</section>`).FindString(body)
	if section == "" {
		t.Fatalf("results missing Allocation question %s: %s", key, body)
	}
	tbl := regexp.MustCompile(`(?s)<table data-` + table + `.*?</table>`).FindString(section)
	row := regexp.MustCompile(`(?s)<tr><th scope="row"[^>]*>` + regexp.QuoteMeta(label) + `</th>(.*?)</tr>`).FindStringSubmatch(tbl)
	if row == nil {
		return nil
	}
	var cells []string
	for _, cell := range regexp.MustCompile(`<td[^>]*>([^<]*)</td>`).FindAllStringSubmatch(row[1], -1) {
		cells = append(cells, cell[1])
	}
	return cells
}

func TestAllocationResultsAverageSplitsCompareAndBreakDownByTeam(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)

	// People 1–5 are in Platform, 7 and 8 in Product Engineering, 14 and 15
	// in Design. The two hidden Teams hold four Responses between them, so
	// Platform's row can't be subtracted to reveal either of them.
	for _, r := range []struct {
		person   int
		work     []string
		delivery []string
	}{
		{1, []string{"50", "20", "10", "10", "10", "0"}, []string{"25", "25", "25", "25"}},
		{2, []string{"30", "30", "20", "10", "10", ""}, []string{"10", "70", "10", "10"}},
		{3, []string{"40", "20", "20", "10", "10", "0"}, nil},
		{4, []string{"40", "10", "30", "10", "10", "0"}, nil},
		{5, nil, nil},
		{7, []string{"100", "0", "0", "0", "0", "0"}, nil},
		{8, []string{"60", "40", "0", "0", "0", "0"}, nil},
		{14, []string{"40", "40", "0", "0", "0", "20"}, nil},
		{15, []string{"40", "0", "0", "0", "0", "60"}, nil},
	} {
		c := h.Client()
		c.LoginAs(seed.People[r.person].SlackUserID)
		path := saveRatingsAndVote(t, c)
		values := url.Values{}
		if r.work == nil {
			values.Set("not_applicable:work_types", "1")
		} else {
			allocationSplit(values, "work_types", r.work...)
		}
		if r.delivery == nil {
			values.Set("not_applicable:delivery_stages", "1")
		} else {
			allocationSplit(values, "delivery_stages", r.delivery...)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), values); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: save Allocations: %d %s", r.person, res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: finish: %d %s", r.person, res.Status, res.Body)
		}
	}
	closePath := snapshotClosePath(t, a)
	id := strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	path := "/results/" + id + "/allocation"
	if res := a.Get(path); res.Status != http.StatusNotFound {
		t.Fatalf("Open Snapshot Allocation results: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}
	if res := h.Client().Get(path); res.Status != http.StatusSeeOther {
		t.Fatalf("signed-out Allocation results: %d", res.Status)
	}
	viewer := h.Client()
	viewer.LoginAs(seed.People[16].SlackUserID)
	res := viewer.Get(path)
	if res.Status != http.StatusOK {
		t.Fatalf("Allocation results: %d %s", res.Status, res.Body)
	}
	if !regexp.MustCompile(`href="/results/` + id + `/allocation(\?[^"]*)?"`).MatchString(viewer.Get("/results/" + id).Body) {
		t.Error("Drivers tab has no link to the Allocation tab")
	}

	// Eight Responses split their time; the Not applicable one is left out.
	for category, want := range map[string]string{
		"New features and improvements":              "50.0%", // (50+30+40+40+100+60+40+40)/8
		"Bug fixes and maintenance":                  "20.0%", // (20+30+20+10+0+40+40+0)/8
		"Refactoring and paying down technical debt": "10.0%", // (10+20+20+30)/8
		"Incidents, operations and support":          "5.0%",
		"Other":                                      "10.0%", // (20+60)/8
	} {
		cells := allocationRow(t, res.Body, "work_types", "split", category)
		if len(cells) != 2 || cells[0] != want {
			t.Errorf("%s average = %v, want %s first", category, cells, want)
		}
		if !strings.Contains(res.Body, "<title>"+category+": "+want+"</title>") {
			t.Errorf("stacked bar missing %s at %s", category, want)
		}
	}
	if !strings.Contains(res.Body, "8 Responses") {
		t.Error("Allocation results should count the eight applicable Responses")
	}
	// Two applicable Responses are under the Minimum group size.
	if cells := allocationRow(t, res.Body, "delivery_stages", "split", "Writing code"); len(cells) != 2 || cells[0] != "Hidden" {
		t.Errorf("Stages of delivery with two Responses should be hidden, got %v", cells)
	}
	if strings.Contains(res.Body, "47.5%") || strings.Contains(res.Body, "17.5%") {
		t.Error("results expose an aggregate of two Responses")
	}

	// The comparison bar matches the older Snapshot's own split.
	compareID := regexp.MustCompile(`<option value="([0-9]+)" selected>`).FindAllStringSubmatch(
		regexp.MustCompile(`(?s)<select id="results-compare".*?</select>`).FindString(res.Body), -1)
	if len(compareID) != 1 {
		t.Fatal("missing default comparison Snapshot")
	}
	older := viewer.Get("/results/" + compareID[0][1] + "/allocation")
	for _, category := range []string{"New features and improvements", "Other"} {
		prior := allocationRow(t, older.Body, "work_types", "split", category)
		current := allocationRow(t, res.Body, "work_types", "split", category)
		if len(prior) != 2 || len(current) != 2 || !strings.HasSuffix(prior[0], "%") || current[1] != prior[0] {
			t.Errorf("%s comparison = %v, want the older Snapshot's %v", category, current, prior)
		}
		if !strings.Contains(res.Body, "<title>"+category+": "+prior[0]+"</title>") {
			t.Errorf("comparison stacked bar missing %s at %s", category, prior[0])
		}
	}

	// Platform has four Responses; Product Engineering's and Design's two are hidden.
	if cells := allocationRow(t, res.Body, "work_types", "teams", "Platform"); len(cells) != 7 ||
		cells[0] != "4" || cells[1] != "40.0%" || cells[2] != "20.0%" || cells[3] != "20.0%" || cells[6] != "0.0%" {
		t.Errorf("Platform breakdown = %v", cells)
	}
	for _, team := range []string{"Product Engineering", "Engineering", "Design"} {
		if cells := allocationRow(t, res.Body, "work_types", "teams", team); cells != nil {
			t.Errorf("breakdown shows %s with fewer than 3 Responses: %v", team, cells)
		}
	}
	if strings.Contains(res.Body, "80.0%") {
		t.Error("results expose Product Engineering's two Responses")
	}

	filtered := viewer.Get(path + "?filter=team:" + platformTeamID(t, viewer, id))
	if cells := allocationRow(t, filtered.Body, "work_types", "split", "New features and improvements"); len(cells) != 2 || cells[0] != "40.0%" {
		t.Errorf("Platform filter = %v, want 40.0%%", cells)
	}
}

// platformTeamID reads the Platform Team filter value from the results page.
func platformTeamID(t *testing.T, c *apptest.Client, snapshotID string) string {
	t.Helper()
	m := regexp.MustCompile(`<option value="team:([0-9]+)"[^>]*>Platform</option>`).FindStringSubmatch(c.Get("/results/" + snapshotID).Body)
	if m == nil {
		t.Fatal("missing Platform filter")
	}
	return m[1]
}

// editAllocation saves the Stages of delivery question with these categories.
func editAllocation(c *apptest.Client, positions, labels []string) *apptest.Response {
	return c.PostForm(questionLibraryPath+"/allocation/delivery_stages", url.Values{
		"name": {"Delivery stages"}, "survey_item": {"How was your time split across delivery?"},
		"option_position": positions, "option_label": labels,
	})
}

func TestAdminEditsUnusedAllocationCategories(t *testing.T) {
	// A fresh deployment, so no Snapshot has used the Allocation questions.
	h := apptest.New(t, apptest.WithoutSeed(), withBootstrapAdmin("founder@example.com"))
	a := h.Client()
	if res := a.SignInWithSlack(apptest.SlackIdentity{UserID: "UFOUNDER1", TeamID: "T0000001", Name: "Fran Founder", Email: "founder@example.com", EmailVerified: true}); res.Status != http.StatusSeeOther {
		t.Fatalf("bootstrap Admin sign-in: %d %s", res.Status, res.Body)
	}
	path := questionLibraryPath + "/allocation/delivery_stages"
	if page := a.Get(questionLibraryPath); !strings.Contains(page.Body, `href="`+path+`"`) {
		t.Fatal("library does not link to the Allocation question")
	}
	if page := a.Get(path); !strings.Contains(page.Body, "% remaining") || !strings.Contains(page.Body, "Not applicable") {
		t.Fatal("the editor preview does not show the Allocation step")
	}
	if res := editAllocation(a, []string{"1", "0", "2", "-1"}, []string{"Writing code", "Discovery and design", "Testing and review", "Waiting"}); res.Status != http.StatusSeeOther {
		t.Fatalf("editing unused categories: %d %s", res.Status, res.Body)
	}
	page := a.Get(path)
	if strings.Contains(page.Body, "Releasing and monitoring") || !strings.Contains(page.Body, `value="Waiting"`) ||
		!strings.Contains(page.Body, "How was your time split across delivery?") ||
		strings.Index(page.Body, `value="Writing code"`) > strings.Index(page.Body, `value="Discovery and design"`) {
		t.Fatalf("library did not save the categories: %s", page.Body)
	}
	for name, labels := range map[string][]string{"one category": {"Only one"}, "blank category": {"Coding", " "}} {
		positions := []string{"0", "1"}[:len(labels)]
		if res := editAllocation(a, positions, labels); res.Status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, res.Status, res.Body)
		}
	}
}

func TestUsedAllocationCategoriesCanOnlyBeRelabeled(t *testing.T) {
	// The seeded history has already used the default Allocation questions.
	h := apptest.New(t)
	a := signedIn(t, h)
	scheduleAndOpen(t, h, a)
	labels := []string{"Discovery and design", "Writing code", "Testing and review", "Releasing and monitoring"}
	for name, tc := range map[string]struct{ positions, labels []string }{
		"add":     {[]string{"0", "1", "2", "3", "-1"}, append(slices.Clone(labels), "Extra")},
		"remove":  {[]string{"0", "1", "2"}, labels[:3]},
		"reorder": {[]string{"1", "0", "2", "3"}, []string{labels[1], labels[0], labels[2], labels[3]}},
	} {
		if res := editAllocation(a, tc.positions, tc.labels); res.Status != http.StatusBadRequest {
			t.Errorf("%s on a used Allocation question: %d %s", name, res.Status, res.Body)
		}
	}
	if res := editAllocation(a, []string{"0", "1", "2", "3"}, []string{labels[0], "Coding", labels[2], labels[3]}); res.Status != http.StatusSeeOther {
		t.Fatalf("relabeling a used category: %d %s", res.Status, res.Body)
	}
	if page := a.Get(questionLibraryPath + "/allocation/delivery_stages"); !strings.Contains(page.Body, `value="Coding"`) {
		t.Fatal("library does not show the new label")
	}
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	if page := c.Get(saveRatingsAndVote(t, c)); strings.Contains(page.Body, "Coding") || !strings.Contains(page.Body, "Writing code") {
		t.Fatal("relabeling changed the open Snapshot's frozen categories")
	}
}

func TestAllocationTeamBreakdownCantBeSubtractedFromTheOverallSplit(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	// Work types has three Platform Responses and one from Product Engineering.
	// Stages of delivery also has three Product Engineering Responses and one
	// from Design, which could be isolated by subtracting both larger Teams.
	for _, person := range []int{1, 2, 3, 7, 8, 9, 14} {
		c := h.Client()
		c.LoginAs(seed.People[person].SlackUserID)
		path := saveRatingsAndVote(t, c)
		values := allocationSplit(url.Values{}, "work_types", "50", "20", "10", "10", "10", "0")
		if person == 7 {
			values = allocationSplit(url.Values{}, "work_types", "0", "0", "0", "0", "0", "100")
		}
		if person > 7 {
			values.Set("not_applicable:work_types", "1")
		}
		allocationSplit(values, "delivery_stages", "20", "30", "40", "10")
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), values); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: save Allocations: %d %s", person, res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("person %d: finish: %d %s", person, res.Status, res.Body)
		}
	}
	closePath := snapshotClosePath(t, a)
	id := strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}
	viewer := h.Client()
	viewer.LoginAs(seed.People[15].SlackUserID)
	path := "/results/" + id + "/allocation"
	res := viewer.Get(path)
	if cells := allocationRow(t, res.Body, "work_types", "split", "Other"); len(cells) != 2 || cells[0] != "25.0%" {
		t.Fatalf("overall Other share = %v, want 25.0%%", cells)
	}
	if cells := allocationRow(t, res.Body, "work_types", "teams", "Platform"); cells != nil {
		t.Errorf("Platform's row leaves a single Response to subtract: %v", cells)
	}
	filter := "?filter=team:" + platformTeamID(t, viewer, id)
	filtered := viewer.Get(path + filter)
	if filtered.Status != http.StatusOK {
		t.Fatalf("Allocation results filtered to Platform: %d", filtered.Status)
	}
	if cells := allocationRow(t, filtered.Body, "work_types", "split", "Other"); len(cells) != 2 || cells[0] != "Hidden" {
		t.Errorf("Platform filter leaves a single Response to subtract: %v", cells)
	}
	if cells := allocationRow(t, filtered.Body, "work_types", "teams", "Platform"); cells != nil {
		t.Errorf("Platform's row reappears under its filter: %v", cells)
	}
	if cells := allocationRow(t, res.Body, "delivery_stages", "teams", "Product Engineering"); len(cells) != 5 || cells[0] != "3" {
		t.Errorf("Product Engineering's breakdown = %v, want a row covering three Responses", cells)
	}
	if cells := allocationRow(t, filtered.Body, "delivery_stages", "split", "Writing code"); len(cells) != 2 || cells[0] != "Hidden" {
		t.Errorf("Platform filter and Product Engineering row leave one Design Response to subtract: %v", cells)
	}

	if res := scheduleSnapshot(a, "2027-01-18", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule next Snapshot: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC))
	waitForPage(t, a, snapshotSettings, "Open Snapshot")
	nextClosePath := snapshotClosePath(t, a)
	nextID := strings.TrimSuffix(strings.TrimPrefix(nextClosePath, snapshotSettings+"/"), "/close")
	h.Clock.Set(time.Date(2027, 1, 23, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(nextClosePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close next Snapshot: %d %s", res.Status, res.Body)
	}
	comparisonPath := "/results/" + nextID + "/allocation"
	if cells := allocationRow(t, viewer.Get(comparisonPath).Body, "work_types", "split", "Other"); len(cells) != 2 || cells[1] != "25.0%" {
		t.Errorf("unfiltered comparison Other share = %v, want 25.0%%", cells)
	}
	if cells := allocationRow(t, viewer.Get(comparisonPath+filter).Body, "work_types", "split", "Other"); len(cells) != 2 || cells[1] != "Hidden" {
		t.Errorf("comparison publishes a filtered split that is hidden on its own Snapshot: %v", cells)
	}
}
