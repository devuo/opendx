package app_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestSurveyStepCountFollowsCSATAudience(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	for path, values := range map[string]url.Values{
		snapshotSettings + "/drivers":   {"driver": {"documentation"}},
		snapshotSettings + "/workflows": nil,
		attributesPath:                  {"name": {"Role"}, "prompt": {"Which part of the stack do you work on?"}, "option": {"Backend", "Frontend"}},
		csatSettings:                    {"csat": {"issue_tracker"}},
	} {
		if res := a.PostForm(path, values); res.Status != http.StatusSeeOther {
			t.Fatalf("save %s: %d %s", path, res.Status, res.Body)
		}
	}
	setAudience(t, a, "issue_tracker", nil, []string{"Role: Frontend"})
	// Preview only includes CSAT items open to everyone.
	checkPreview(t, a.Get(previewSnapshot), "Step 1 of 4")
	checkPreview(t, a.Get(previewSnapshot+"?step=outcomes"), "Step 4 of 4", "Finish survey")
	done := a.PostForm(previewSnapshot+"?step=finish", nil)
	checkPreview(t, done, "Preview complete")
	if strings.Contains(done.Body, "Step 1") || strings.Contains(done.Body, "Your Response was recorded") {
		t.Error("preview completion shows a survey step or claims a Response was recorded")
	}

	scheduleAndOpen(t, h, a)
	for i, tc := range []struct{ answer, step, heading string }{
		{"1", "Step 3 of 4", "Allocation"},
		{"2", "Step 3 of 5", "Rate tools and practices"},
	} {
		c := h.Client()
		c.LoginAs(seed.People[i+1].SlackUserID)
		page := c.Get("/survey")
		if !strings.Contains(page.Body, "Step 1") || strings.Contains(page.Body, "Step 1 of") {
			t.Error("show only the current step while Attribute answers can change the total")
		}
		path := answerUntilCSAT(t, c, url.Values{"attribute:1": {tc.answer}})
		page = c.Get(path)
		if !strings.Contains(page.Body, tc.step) || !strings.Contains(page.Body, tc.heading) {
			t.Fatalf("expected %s and %s in %s", tc.step, tc.heading, page.Body)
		}
	}
}
