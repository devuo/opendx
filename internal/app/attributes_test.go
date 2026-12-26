package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

const attributesPath = "/settings/snapshot/attributes"

func TestAdminDefinesUpToThreeSelfReportedAttributes(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	person := h.Client()
	person.LoginAs(seed.People[1].SlackUserID)
	if res := person.Get(attributesPath); res.Status != http.StatusForbidden {
		t.Fatalf("non-Admin settings: %d", res.Status)
	}
	for _, tc := range []struct{ count, status int }{
		{1, 400}, {12, 400}, {2, 303}, {11, 303}, {2, 303}, {2, 400},
	} {
		var options []string
		for i := range tc.count {
			options = append(options, fmt.Sprintf("Option %d", i+1))
		}
		res := a.PostForm(attributesPath, url.Values{
			"name": {"Location"}, "prompt": {"Where do you work?"}, "option": options,
		})
		if res.Status != tc.status {
			t.Fatalf("%d options: got %d, want %d", tc.count, res.Status, tc.status)
		}
	}
	if page := a.Get(attributesPath); strings.Count(page.Body, "Where do you work?") != 3 {
		t.Fatalf("expected three configured Attributes: %s", page.Body)
	}
}

func TestSelfReportedAttributesAreFrozenAndSavedWithDriverRatings(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	add := func(name, prompt string) {
		t.Helper()
		res := a.PostForm(attributesPath, url.Values{
			"name": {name}, "prompt": {prompt}, "option": {"Second choice", "First choice"},
		})
		if res.Status != http.StatusSeeOther {
			t.Fatalf("adding Attribute: %d %s", res.Status, res.Body)
		}
	}
	add("Location", "Where do you work?")
	add("Developer Type", "Which stack do you work in?")
	scheduleAndOpen(t, h, a)
	add("Late", "Added after opening")

	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	page := c.Get("/survey")
	if !strings.Contains(page.Body, "Where do you work?") || !strings.Contains(page.Body, "Which stack do you work in?") ||
		strings.Contains(page.Body, "Added after opening") || strings.Index(page.Body, "Second choice") > strings.Index(page.Body, "First choice") {
		t.Fatalf("unexpected first step: %s", page.Body)
	}
	action := surveyFormAction(t, page)
	for _, values := range []url.Values{
		{"attribute:1": {"1"}},
		{"attribute:1": {"1"}, "attribute:2": {"2"}, "attribute:3": {"2"}},
		{"attribute:1": {"999"}, "attribute:2": {"2"}},
		{"attribute:1": {"1", "2"}, "attribute:2": {"2"}},
	} {
		for _, key := range surveyDriverKeys(page.Body) {
			values.Set("driver:"+key, "5")
		}
		if res := c.PostForm(action, values); res.Status != http.StatusBadRequest {
			t.Fatalf("invalid first step %v: %d %s", values, res.Status, res.Body)
		}
	}

	answers := url.Values{"attribute:1": {"1"}, "attribute:2": {"2"}}
	keys := surveyDriverKeys(page.Body)
	for _, key := range keys {
		answers.Set("driver:"+key, "5")
	}
	res := c.PostForm(action, answers)
	if res.Status != http.StatusSeeOther {
		t.Fatalf("saving ratings step: %d %s", res.Status, res.Body)
	}
	path := res.Header.Get("Location")
	second := h.Client()
	second.LoginAs(seed.People[1].SlackUserID)
	if back := second.Get(path + "?step=ratings"); !strings.Contains(back.Body, `name="attribute:2" value="2" checked`) {
		t.Fatalf("saved Attribute missing after resume: %s", back.Body)
	}
	if res := second.PostForm(surveyFormAction(t, second.Get(path)), oneVote(keys[0], "Improve this", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("saving Votes: %d %s", res.Status, res.Body)
	}
	if res := finishOutcomes(t, second, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
	}
	if done := second.Get(path); !strings.Contains(done.Body, "Your Response was recorded.") {
		t.Fatalf("Response not recorded: %s", done.Body)
	}
}

func TestSelfReportedAttributesFilterResultsWithSuppression(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(attributesPath, url.Values{
		"name": {"Work setup"}, "prompt": {"How do you usually work?"}, "option": {"Hybrid", "On site"},
	}); res.Status != http.StatusSeeOther {
		t.Fatalf("adding Attribute: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)
	for i, location := range []string{"1", "1", "1", "2"} {
		rating := "5"
		if location == "2" {
			rating = "2"
		}
		c := h.Client()
		c.LoginAs(seed.People[i+1].SlackUserID)
		res := c.PostForm(surveyFormAction(t, c.Get("/survey")), url.Values{"driver:documentation": {rating}, "attribute:1": {location}})
		if res.Status != http.StatusSeeOther {
			t.Fatalf("ratings step: %d %s", res.Status, res.Body)
		}
		path := res.Header.Get("Location")
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote("documentation", "Improve documentation", "global")); res.Status != http.StatusSeeOther {
			t.Fatalf("save Votes: %d %s", res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("finish Response: %d %s", res.Status, res.Body)
		}
	}
	closePath := snapshotClosePath(t, a)
	path := "/results/" + strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}

	viewer := h.Client()
	viewer.LoginAs(seed.People[1].SlackUserID)
	all := viewer.Get(path)
	if !strings.Contains(all.Body, "75.0%") {
		t.Fatalf("unfiltered results should cover all four Responses: %s", all.Body)
	}
	for _, label := range []string{">Work setup: Hybrid<", ">Work setup: On site<"} {
		if !strings.Contains(all.Body, label) {
			t.Fatalf("Attribute filter missing %q: %s", label, all.Body)
		}
	}
	remote := viewer.Get(path + "?filter=self:1:1")
	if remote.Status != http.StatusOK || strings.Count(remote.Body, "<progress") != 1 || !strings.Contains(remote.Body, "100.0%") ||
		!strings.Contains(remote.Body, `value="self:1:1" selected`) {
		t.Fatalf("three Hybrid Responses not shown: %d %s", remote.Status, remote.Body)
	}
	office := viewer.Get(path + "?filter=self:1:2")
	if office.Status != http.StatusOK || strings.Contains(office.Body, "<progress") || !strings.Contains(office.Body, "Hidden") {
		t.Fatalf("one On site Response not suppressed: %d %s", office.Status, office.Body)
	}
	// Seeded Snapshots predate the Attribute: switching to one keeps the filter and hides the score.
	older := resultsSnapshotOptions(t, all.Body, "snapshot")[1][1]
	switched := viewer.Get("/results?" + url.Values{"snapshot": {older}, "filter": {"self:1:1"}}.Encode())
	if switched.Status != http.StatusOK || strings.Contains(switched.Body, "<progress") ||
		!strings.Contains(switched.Body, `value="self:1:1" selected`) {
		t.Fatalf("switching to a Snapshot before the Attribute existed: %d %s", switched.Status, switched.Body)
	}
	if res := viewer.Get(path + "?filter=self:1:3"); res.Status != http.StatusBadRequest {
		t.Fatalf("unknown Attribute option accepted: %d", res.Status)
	}
}
