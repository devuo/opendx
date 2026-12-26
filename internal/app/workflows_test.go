package app_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

// checkedWorkflows returns the keys of the Workflow checkboxes that are checked.
func checkedWorkflows(body string) []string {
	var keys []string
	for _, tag := range regexp.MustCompile(`<input[^>]*name="workflow"[^>]*>`).FindAllString(body, -1) {
		if strings.Contains(tag, " checked") {
			keys = append(keys, regexp.MustCompile(`value="([^"]+)"`).FindStringSubmatch(tag)[1])
		}
	}
	return keys
}

// workflowTooltip returns the HTML of the settings tooltip for a Workflow.
func workflowTooltip(t *testing.T, body, key string) string {
	t.Helper()
	start := strings.Index(body, `id="workflow-tip-`+key+`"`)
	if start < 0 {
		t.Fatalf("no tooltip for Workflow %s", key)
	}
	end := strings.Index(body[start:], "</div><!-- /workflow-tip -->")
	if end < 0 {
		t.Fatalf("unterminated tooltip for Workflow %s", key)
	}
	return body[start : start+end]
}

// workflowRow returns the settings list item for a Workflow.
func workflowRow(t *testing.T, body, key string) string {
	t.Helper()
	row := regexp.MustCompile(`(?s)<li data-workflow="` + regexp.QuoteMeta(key) + `".*?</li><!-- /workflow -->`).FindString(body)
	if row == "" {
		t.Fatalf("no settings row for Workflow %s", key)
	}
	return row
}

var surveyWorkflowField = regexp.MustCompile(`name="workflow:([^"]+)"`)

func surveyWorkflowKeys(body string) []string {
	var keys []string
	for _, match := range surveyWorkflowField.FindAllStringSubmatch(body, -1) {
		if !slices.Contains(keys, match[1]) {
			keys = append(keys, match[1])
		}
	}
	return keys
}

// reachLastFewQuestions answers the steps through Outcomes and returns the
// page that follows them.
func reachLastFewQuestions(t *testing.T, c *apptest.Client) (string, *apptest.Response) {
	t.Helper()
	path := surveyPath(t, c)
	page := c.Get(path)
	keys := surveyDriverKeys(page.Body)
	answers := url.Values{}
	for _, key := range keys {
		answers.Set("driver:"+key, "4")
	}
	if res := c.PostForm(surveyFormAction(t, page), answers); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote(keys[0], "Improve this", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("save Votes: %d %s", res.Status, res.Body)
	}
	skipAllocations(t, c, path)
	outcomes := c.Get(path)
	if !strings.Contains(outcomes.Body, "Outcomes") {
		t.Fatalf("expected the Outcomes step: %s", outcomes.Body)
	}
	if res := c.PostForm(surveyFormAction(t, outcomes), outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("save Outcomes: %d %s", res.Status, res.Body)
	}
	return path, c.Get(path)
}

func TestWorkflowSelectionInSettings(t *testing.T) {
	lib := defaultLibrary(t)
	h := apptest.New(t)
	a := admin(t, h)

	res := a.Get(settingsPath + "?view=detailed")
	if !strings.Contains(res.Body, "Recommended: 8–12") {
		t.Error("settings page has no Workflow recommendation")
	}
	var wantSelected []string
	for _, w := range lib.Workflows {
		if w.Selected {
			wantSelected = append(wantSelected, w.Key)
		}
	}
	if len(wantSelected) < 8 || len(wantSelected) > 12 {
		t.Errorf("default library selects %d Workflows, want the recommended 8–12", len(wantSelected))
	}
	if got := checkedWorkflows(res.Body); !slices.Equal(got, wantSelected) {
		t.Errorf("checked Workflows = %v, want %v", got, wantSelected)
	}

	tips := map[string][]string{
		"ci_wait":          {"2 hours/week or less", "Lower is better", "Less than 1 hour", "CI pipeline"},
		"deploy_frequency": {"10 times/month or more", "Higher is better"},
	}
	for key, wants := range tips {
		for _, view := range []string{"compact", "detailed"} {
			body := a.Get(settingsPath + "?view=" + view).Body
			tip := workflowTooltip(t, body, key)
			for _, want := range wants {
				if !strings.Contains(tip, html.EscapeString(want)) {
					t.Errorf("%s view: %s tooltip missing %q: %s", view, key, want, tip)
				}
			}
		}
	}
	for _, w := range lib.Workflows {
		icon := strings.Contains(workflowRow(t, res.Body, w.Key), `aria-label="Supports time loss"`)
		if icon != w.TimeLoss {
			t.Errorf("%s: time loss icon shown = %v, want %v", w.Key, icon, w.TimeLoss)
		}
	}

	if res := a.PostForm(settingsPath+"/workflows", url.Values{"workflow": {"nope"}}); res.Status != http.StatusBadRequest {
		t.Fatalf("unknown Workflow: %d %s", res.Status, res.Body)
	}
	save := a.PostForm(settingsPath+"/workflows", url.Values{"workflow": {"rework", "ci_wait"}, "view": {"detailed"}})
	if save.Status != http.StatusSeeOther || save.Header.Get("Location") != settingsPath+"?view=detailed" {
		t.Fatalf("save Workflows: %d %s", save.Status, save.Header.Get("Location"))
	}
	if got := checkedWorkflows(a.Get(settingsPath).Body); !slices.Equal(got, []string{"ci_wait", "rework"}) {
		t.Fatalf("checked Workflows after save = %v", got)
	}

	// Only the selected Workflows are frozen into the next Snapshot.
	scheduleAndOpen(t, h, a)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	_, last := reachLastFewQuestions(t, c)
	if got := surveyWorkflowKeys(last.Body); !slices.Equal(got, []string{"ci_wait", "rework"}) {
		t.Fatalf("survey asks Workflows %v, want ci_wait and rework", got)
	}
}

func TestLastFewQuestionsStepFinishesTheSurvey(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	path, last := reachLastFewQuestions(t, c)
	if strings.Contains(last.Body, "Your Response was recorded") {
		t.Fatal("saving the Outcomes recorded the Response before the Workflows")
	}
	if !strings.Contains(last.Body, "Last few questions") {
		t.Fatalf("expected the Last few questions step: %s", last.Body)
	}
	keys := surveyWorkflowKeys(last.Body)
	if len(keys) == 0 || !strings.Contains(last.Body, "Less than 1 hour") {
		t.Fatalf("Last few questions step lists no Workflow options: %s", last.Body)
	}

	back := c.Get(path + "?step=outcomes")
	if !strings.Contains(back.Body, `name="outcome:speed" value="4" checked`) {
		t.Fatalf("going back lost the saved Outcomes: %s", back.Body)
	}

	answers := url.Values{}
	for _, key := range keys {
		answers.Set("workflow:"+key, "")
	}
	for _, key := range keys {
		for _, tag := range regexp.MustCompile(`name="workflow:`+regexp.QuoteMeta(key)+`" value="([^"]+)"`).FindAllStringSubmatch(last.Body, 1) {
			answers.Set("workflow:"+key, tag[1])
		}
	}
	action := surveyFormAction(t, last)
	partial := url.Values{}
	for k, v := range answers {
		partial[k] = v
	}
	partial.Del("workflow:" + keys[0])
	invalid := url.Values{}
	for k, v := range answers {
		invalid[k] = v
	}
	invalid.Set("workflow:"+keys[0], "12345")
	for name, values := range map[string]url.Values{"missing Workflow": partial, "invalid option": invalid} {
		if res := c.PostForm(action, values); res.Status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, res.Status, res.Body)
		}
	}
	if res := c.Get(path); strings.Contains(res.Body, "Your Response was recorded") {
		t.Fatal("invalid Workflow answers completed the Response")
	}
	if res := c.PostForm(action, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("finish: %d %s", res.Status, res.Body)
	}
	if res := c.Get(path); !strings.Contains(res.Body, "Your Response was recorded") {
		t.Fatalf("missing completion confirmation: %s", res.Body)
	}
}

func TestSurveyWithoutWorkflowsFinishesAfterOutcomes(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(settingsPath+"/workflows", url.Values{}); res.Status != http.StatusSeeOther {
		t.Fatalf("clear Workflows: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	_, after := reachLastFewQuestions(t, c)
	if !strings.Contains(after.Body, "Your Response was recorded") || strings.Contains(after.Body, "Last few questions") {
		t.Fatalf("with no Workflows the Outcomes should finish the survey: %s", after.Body)
	}
}

// newWorkflowForm is a valid custom Workflow.
func newWorkflowForm() url.Values {
	return url.Values{
		"name":            {"Waiting on other teams"},
		"survey_item":     {"In a typical week, how many hours do you wait for another team at {company}?"},
		"unit":            {"hours/week"},
		"option_position": {"-1", "-1", "-1"},
		"option_label":    {"Under an hour", "1 to 3 hours", "More than 3 hours"},
		"option_value":    {"0.5", "2", "5"},
		"optimal_max":     {"1"},
		"lower_is_better": {"on"},
		"time_loss":       {"on"},
		"driver":          {"documentation", "cross_team_work"},
	}
}

var workflowLink = regexp.MustCompile(`href="(/settings/questions/workflow/custom-[^"]+)"`)

func TestCustomWorkflowCanBeCreatedWithAllFields(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.Get("/settings/questions"); !strings.Contains(res.Body, `href="/settings/questions/new-workflow"`) {
		t.Fatalf("Question library has no Add Workflow link: %s", res.Body)
	}
	form := a.Get("/settings/questions/new-workflow")
	for _, want := range []string{`name="unit"`, `name="optimal_min"`, `name="optimal_max"`, `name="lower_is_better"`, `name="time_loss"`, `name="driver" value="documentation"`, `name="option_value"`} {
		if !strings.Contains(form.Body, want) {
			t.Errorf("new Workflow form missing %s", want)
		}
	}

	invalid := map[string]func(url.Values){
		"no unit":          func(v url.Values) { v.Set("unit", " ") },
		"no optimal range": func(v url.Values) { v.Del("optimal_max") },
		"empty range":      func(v url.Values) { v.Set("optimal_min", "3") },
		"time loss in %":   func(v url.Values) { v.Set("unit", "%") },
		"unknown Driver":   func(v url.Values) { v.Add("driver", "nope") },
		"one option": func(v url.Values) {
			v["option_position"], v["option_label"], v["option_value"] = []string{"-1"}, []string{"Only"}, []string{"1"}
		},
		"no option numbers":  func(v url.Values) { v.Del("option_value") },
		"same option number": func(v url.Values) { v["option_value"] = []string{"0.5", "2", "2"} },
	}
	for name, change := range invalid {
		values := newWorkflowForm()
		change(values)
		if res := a.PostForm("/settings/questions/new-workflow", values); res.Status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, res.Status, res.Body)
		}
	}
	if links := workflowLink.FindAllString(a.Get("/settings/questions").Body, -1); len(links) != 0 {
		t.Fatalf("an invalid Workflow was created: %v", links)
	}

	if res := a.PostForm("/settings/questions/new-workflow", newWorkflowForm()); res.Status != http.StatusSeeOther {
		t.Fatalf("create Workflow: %d %s", res.Status, res.Body)
	}
	link := workflowLink.FindStringSubmatch(a.Get("/settings/questions").Body)
	if link == nil {
		t.Fatal("the new Workflow is not in the Question library")
	}
	key := strings.TrimPrefix(link[1], "/settings/questions/workflow/")

	// The editor shows every saved field.
	edit := a.Get(link[1])
	for _, want := range []string{
		`value="Waiting on other teams"`, `value="hours/week"`, `name="optimal_max" value="1"`,
		`name="lower_is_better" checked`, `name="time_loss" checked`,
		`name="driver" value="documentation" checked`, `name="driver" value="cross_team_work" checked`,
		`value="More than 3 hours"`, `name="option_value" value="5"`,
	} {
		if !strings.Contains(edit.Body, want) {
			t.Errorf("Workflow editor missing %s", want)
		}
	}
	if strings.Contains(edit.Body, `name="driver" value="focus_time" checked`) {
		t.Error("Workflow editor checks an unrelated Driver")
	}

	// It's selected for the next Snapshot, with its Optimal range and
	// related Drivers in both directions.
	settings := a.Get(settingsPath)
	if !slices.Contains(checkedWorkflows(settings.Body), key) {
		t.Error("a new Workflow should be selected for the next Snapshot")
	}
	tip := workflowTooltip(t, settings.Body, key)
	for _, want := range []string{"1 hours/week or less", "Lower is better", "Documentation", "Working across teams", "More than 3 hours"} {
		if !strings.Contains(tip, want) {
			t.Errorf("new Workflow tooltip missing %q: %s", want, tip)
		}
	}
	if !strings.Contains(workflowRow(t, settings.Body, key), `aria-label="Supports time loss"`) {
		t.Error("new time loss Workflow has no time loss icon")
	}
	if !strings.Contains(tooltip(t, settings.Body, "documentation"), "Waiting on other teams") {
		t.Error("the related Driver doesn't list the new Workflow")
	}

	// Editing changes the fields, including the related Drivers.
	changed := newWorkflowForm()
	changed.Del("time_loss")
	changed.Set("unit", "%")
	changed["driver"] = []string{"focus_time"}
	changed["option_position"] = []string{"0", "1", "2"}
	if res := a.PostForm(link[1], changed); res.Status != http.StatusSeeOther {
		t.Fatalf("edit Workflow: %d %s", res.Status, res.Body)
	}
	settings = a.Get(settingsPath)
	if strings.Contains(tooltip(t, settings.Body, "documentation"), "Waiting on other teams") ||
		!strings.Contains(tooltip(t, settings.Body, "focus_time"), "Waiting on other teams") {
		t.Error("editing the related Drivers didn't move the relationship")
	}
	if strings.Contains(workflowRow(t, settings.Body, key), `aria-label="Supports time loss"`) {
		t.Error("the time loss flag wasn't cleared")
	}

	// The Snapshot freezes the custom Workflow and the survey asks it.
	scheduleAndOpen(t, h, a)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	_, last := reachLastFewQuestions(t, c)
	if !slices.Contains(surveyWorkflowKeys(last.Body), key) || !strings.Contains(last.Body, "More than 3 hours") {
		t.Fatalf("survey doesn't ask the custom Workflow: %s", last.Body)
	}

	// Once frozen, the unit can't change, since results compare by key.
	newUnit := url.Values{}
	for k, v := range changed {
		newUnit[k] = v
	}
	newUnit.Set("unit", "minutes")
	if res := a.PostForm(link[1], newUnit); res.Status != http.StatusBadRequest {
		t.Fatalf("changing a frozen Workflow's unit: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(link[1], changed); res.Status != http.StatusSeeOther {
		t.Fatalf("editing a frozen Workflow with its unit: %d %s", res.Status, res.Body)
	}
}
