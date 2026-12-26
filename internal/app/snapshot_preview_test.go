package app_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

const previewSnapshot = snapshotSettings + "/preview"

func TestSnapshotPreviewRequiresAdmin(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if page := a.Get(snapshotSettings); !strings.Contains(page.Body, `href="`+previewSnapshot+`"`) {
		t.Fatal("Snapshot settings have no preview link")
	}
	if page := a.Get(previewSnapshot); page.Status != http.StatusOK || !strings.Contains(page.Body, "Preview Snapshot") {
		t.Fatalf("Admin preview: %d %s", page.Status, page.Body)
	}

	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	if res := c.Get(previewSnapshot); res.Status != http.StatusForbidden {
		t.Errorf("non-Admin preview: got %d, want 403", res.Status)
	}
	if res := c.PostForm(previewSnapshot+"?step=finish", nil); res.Status != http.StatusForbidden {
		t.Errorf("non-Admin preview finish: got %d, want 403", res.Status)
	}
	if res := h.Client().Get(previewSnapshot); res.Status != http.StatusForbidden {
		t.Errorf("signed-out preview: got %d, want 403", res.Status)
	}
}

func TestSnapshotPreviewWalksThroughDraftQuestions(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)

	for path, values := range map[string]url.Values{
		snapshotSettings + "/drivers":   {"driver": {"documentation"}},
		snapshotSettings + "/workflows": {"workflow": {"ci_wait"}},
		attributesPath: {
			"name": {"Role"}, "prompt": {"Which part of the stack do you work on?"}, "option": {"Backend", "Frontend"},
		},
		csatSettings: {"csat": {"ci_cd", "observability", "issue_tracker"}},
	} {
		if res := a.PostForm(path, values); res.Status != http.StatusSeeOther {
			t.Fatalf("update Draft at %s: %d %s", path, res.Status, res.Body)
		}
	}
	setAudience(t, a, "observability", []string{"Engineering"}, nil)
	setAudience(t, a, "issue_tracker", nil, []string{"Role: Frontend"})

	page := a.Get(previewSnapshot)
	checkPreview(t, page, "Rate the Drivers", "Which part of the stack do you work on?")
	if keys := surveyDriverKeys(page.Body); !slices.Equal(keys, []string{"documentation"}) {
		t.Errorf("Draft Drivers: got %v, want documentation", keys)
	}
	page = advancePreview(t, a, page, url.Values{"driver:documentation": {"5"}, "attribute:1": {"2"}})
	checkPreview(t, page, "Vote for Drivers to improve", "Rated highest")
	page = advancePreview(t, a, page, oneVote("documentation", "Review the docs", "global"))
	checkPreview(t, page, "Rate tools and practices")
	if keys := surveyCSATKeys(page.Body); !slices.Equal(keys, []string{"ci_cd"}) {
		t.Errorf("preview CSAT items: got %v, want ci_cd", keys)
	}
	page = advancePreview(t, a, page, url.Values{"csat:ci_cd": {"4"}})
	checkPreview(t, page, "Allocation", "% remaining")
	allocations := url.Values{}
	for _, key := range surveyAllocationKeys(page.Body) {
		allocations.Set("not_applicable:"+key, "1")
	}
	page = advancePreview(t, a, page, allocations)
	checkPreview(t, page, "Outcomes", `name="outcome:ease_of_delivery"`)
	page = advancePreview(t, a, page, outcomeAnswers())
	checkPreview(t, page, "Last few questions", `href="`+previewSnapshot+`?step=outcomes"`)
	workflows := firstWorkflowAnswers(page.Body)
	if len(workflows) != 1 || !workflows.Has("workflow:ci_wait") {
		t.Errorf("Draft Workflows: got %v, want ci_wait", workflows)
	}
	checkPreview(t, a.Get(previewSnapshot+"?step=outcomes"), "Outcomes")
	checkPreview(t, advancePreview(t, a, page, workflows), "Preview complete")
}

func checkPreview(t *testing.T, page *apptest.Response, want ...string) {
	t.Helper()
	if page.Status != http.StatusOK {
		t.Fatalf("preview: %d %s", page.Status, page.Body)
	}
	for _, text := range append([]string{"Preview Snapshot"}, want...) {
		if !strings.Contains(page.Body, text) {
			t.Fatalf("preview missing %q: %s", text, page.Body)
		}
	}
}

func advancePreview(t *testing.T, a *apptest.Client, page *apptest.Response, values url.Values) *apptest.Response {
	t.Helper()
	_, tail, found := strings.Cut(page.Body, `action="`+previewSnapshot+`?step=`)
	if !found {
		t.Fatalf("preview form action missing: %s", page.Body)
	}
	step, _, _ := strings.Cut(tail, `"`)
	return a.PostForm(previewSnapshot+"?step="+step, values)
}

func TestSnapshotPreviewDiscardsAnswers(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	path := surveyPath(t, a)

	if res := a.PostForm(snapshotSettings+"/workflows", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("clear Draft Workflows: %d %s", res.Status, res.Body)
	}
	page := a.Get(previewSnapshot)
	ratings := url.Values{}
	keys := surveyDriverKeys(page.Body)
	if len(keys) == 0 {
		t.Fatal("expected Drivers in preview")
	}
	for _, key := range keys {
		ratings.Set("driver:"+key, "5")
	}
	page = advancePreview(t, a, page, ratings)
	checkPreview(t, page, "Rated highest")
	const comment = "A Comment typed only in the preview"
	page = advancePreview(t, a, page, oneVote(keys[0], comment, "global"))
	checkPreview(t, page, "Allocation")
	allocations := url.Values{}
	for _, key := range surveyAllocationKeys(page.Body) {
		allocations.Set("not_applicable:"+key, "1")
	}
	page = advancePreview(t, a, page, allocations)
	checkPreview(t, page, "Outcomes", "Finish survey")
	checkPreview(t, advancePreview(t, a, page, outcomeAnswers()), "Preview complete")

	other := admin(t, h)
	live := other.Get(path)
	if live.Status != http.StatusOK || !strings.Contains(live.Body, "Rate the Drivers") || strings.Contains(live.Body, " checked") {
		t.Fatalf("preview changed the Admin's live survey: %d %s", live.Status, live.Body)
	}
	if page := other.Get(previewSnapshot); strings.Contains(page.Body, " checked") {
		t.Fatal("a new preview restored answers")
	}
	if settings := other.Get(snapshotSettings); !strings.Contains(settings.Body, participationValue("Overall", 0, 18)) {
		t.Fatal("preview changed the live Response count")
	}
	if metrics := h.GetMetrics(); !strings.Contains(metrics.Body, "\nopendx_responses_received_total 0\n") {
		t.Fatal("preview incremented the Responses received metric")
	}
	if strings.Contains(strings.Join(h.Logs.Lines(), "\n"), comment) {
		t.Fatal("preview Comment appeared in logs")
	}
}
