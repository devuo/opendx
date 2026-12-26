package app_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

const questionLibraryPath = "/settings/questions"

func TestCustomDriverInSurveyAndPublishedResults(t *testing.T) {
	const (
		name     = "Reproducible builds"
		wording  = "I can reproduce a build locally."
		baseline = "documentation"
	)
	for _, tc := range []struct {
		name, lastRating, score, index string
	}{
		{name: "suppressed with two applicable Responses", lastRating: "0", score: "Hidden", index: "0"},
		{name: "scored with three applicable Responses", lastRating: "2", score: "66.7%", index: "33"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := apptest.New(t)
			a := signedIn(t, h)
			for _, path := range []string{questionLibraryPath, questionLibraryPath + "/new-driver", settingsPath, attributesPath} {
				page := a.Get(path)
				if page.Status != http.StatusOK || strings.Contains(page.Body, "Writes code") || strings.Contains(page.Body, `name="audience"`) {
					t.Fatalf("unexpected Audience UI at %s: %d %s", path, page.Status, page.Body)
				}
			}
			before := checkedDrivers(a.Get(settingsPath).Body)
			if res := a.PostForm(questionLibraryPath+"/new-driver", url.Values{
				"name": {name}, "survey_item": {wording},
				"vote_label": {"Improve build reproducibility"}, "audience": {"writes_code"},
			}); res.Status != http.StatusSeeOther {
				t.Fatalf("creating Driver: %d %s", res.Status, res.Body)
			}
			var added []string
			for _, key := range checkedDrivers(a.Get(settingsPath).Body) {
				if !slices.Contains(before, key) {
					added = append(added, key)
				}
			}
			if len(added) != 1 {
				t.Fatalf("newly selected Drivers = %v, want one", added)
			}
			custom := added[0]
			if res := a.PostForm(settingsPath+"/drivers", url.Values{"driver": {baseline, custom}}); res.Status != http.StatusSeeOther {
				t.Fatalf("selecting Drivers: %d %s", res.Status, res.Body)
			}
			scheduleAndOpen(t, h, a)

			for i, rating := range []string{"5", "4", tc.lastRating} {
				c := h.Client()
				c.LoginAs(seed.People[i+1].SlackUserID)
				surveyPath := surveyPath(t, c)
				page := c.Get(surveyPath)
				if !strings.Contains(page.Body, wording) {
					t.Fatalf("custom Driver missing for Respondent %d", i)
				}
				answers := url.Values{"driver:" + baseline: {"2"}}
				answers.Set("driver:"+custom, rating)
				if res := c.PostForm(surveyFormAction(t, page), answers); res.Status != http.StatusSeeOther {
					t.Fatalf("saving ratings: %d %s", res.Status, res.Body)
				}
				if res := c.PostForm(surveyFormAction(t, c.Get(surveyPath)), oneVote(baseline, "Improve this Driver", "global")); res.Status != http.StatusSeeOther {
					t.Fatalf("saving Votes: %d %s", res.Status, res.Body)
				}
				if res := finishOutcomes(t, c, surveyPath, outcomeAnswers()); res.Status != http.StatusSeeOther {
					t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
				}
			}

			closePath := snapshotClosePath(t, a)
			id := strings.TrimSuffix(strings.TrimPrefix(closePath, settingsPath+"/"), "/close")
			h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
			if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
				t.Fatalf("closing Snapshot: %d %s", res.Status, res.Body)
			}
			viewer := h.Client()
			viewer.LoginAs(seed.People[1].SlackUserID)
			page := viewer.Get("/results/" + id)
			if page.Status != http.StatusOK {
				t.Fatalf("published results: %d %s", page.Status, page.Body)
			}
			_, customResult, found := strings.Cut(page.Body, name)
			customRow, _, _ := strings.Cut(customResult, "</tr>")
			if !found || !strings.Contains(customRow, wording) || !strings.Contains(customRow, ">"+tc.score+"<") {
				t.Errorf("custom Driver row should include its frozen wording and %s: %q", tc.score, customRow)
			}
			_, afterTitle, found := strings.Cut(page.Body, ">Experience Index</h2>")
			index, _, _ := strings.Cut(afterTitle, "</section>")
			if !found || !strings.Contains(index, ">"+tc.index+"<") {
				t.Errorf("Experience Index should be %s: %q", tc.index, index)
			}
		})
	}
}

func TestQuestionEditorRendersSurveyPreview(t *testing.T) {
	h := apptest.New(t)
	a := signedIn(t, h)
	if res := a.PostForm("/settings/organization", url.Values{"organization_name": {"Acme & Co"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("setting organization name: %d %s", res.Status, res.Body)
	}
	editPath := questionLibraryPath + "/driver/" + defaultLibrary(t).Drivers[0].Key
	form := driverEditForm()
	form.Set("survey_item", "At {company}, I can reproduce a build.")
	form.Set("vote_label", "Reproduce builds at {company}")
	if res := a.PostForm(editPath, form); res.Status != http.StatusSeeOther {
		t.Fatalf("saving preview fixture: %d %s", res.Status, res.Body)
	}
	for _, tc := range []struct {
		name, path, item, vote, option string
	}{
		{"new Driver", questionLibraryPath + "/new-driver", "", "", "Always"},
		{"edit Driver", editPath, "At Acme &amp; Co, I can reproduce a build.", "Reproduce builds at Acme &amp; Co", "Every time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := a.Get(tc.path)
			if page.Status != http.StatusOK {
				t.Fatalf("loading editor: %d %s", page.Status, page.Body)
			}
			for _, want := range []string{`src="/static/question-editor.js"`, "data-question-editor", `data-company="Acme &amp; Co"`} {
				if !strings.Contains(page.Body, want) {
					t.Errorf("editor is missing %q", want)
				}
			}
			_, afterMarker, _ := strings.Cut(page.Body, "data-preview>")
			preview, _, _ := strings.Cut(afterMarker, "</section>")
			for _, want := range []string{
				"data-preview-item>" + tc.item + "</legend>",
				"data-preview-vote>" + tc.vote + "</span>",
				"data-preview-options",
				"<span>" + tc.option + "</span>",
			} {
				if !strings.Contains(preview, want) {
					t.Errorf("preview is missing %q: %s", want, preview)
				}
			}
		})
	}
	if res := a.Get("/static/question-editor.js"); res.Status != http.StatusOK {
		t.Errorf("loading editor script: %d", res.Status)
	}
}

func TestUsedDriverOptionsCanOnlyBeRelabeled(t *testing.T) {
	h := apptest.New(t)
	a := signedIn(t, h)
	scheduleAndOpen(t, h, a)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	surveyPath := surveyPath(t, c)
	ratings := c.Get(surveyPath)
	keys := surveyDriverKeys(ratings.Body)
	answers := url.Values{}
	for _, key := range keys {
		answers.Set("driver:"+key, "5")
	}
	if res := c.PostForm(surveyFormAction(t, ratings), answers); res.Status != http.StatusSeeOther {
		t.Fatalf("saving ratings: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(surveyFormAction(t, c.Get(surveyPath)), oneVote(keys[0], "Improve this Driver", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("saving Votes: %d %s", res.Status, res.Body)
	}
	if res := finishOutcomes(t, c, surveyPath, outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
	}

	path := questionLibraryPath + "/driver/" + keys[0]
	if page := a.Get(path); page.Status != http.StatusOK || !strings.Contains(page.Body, "This question already has Responses") {
		t.Fatalf("editing used Driver should warn about Responses: %d %s", page.Status, page.Body)
	}
	for _, tc := range []struct {
		name              string
		positions, labels []string
	}{
		{"add", []string{"0", "1", "2", "3", "4", "5", "-1"}, []string{"Never", "Rarely", "Sometimes", "Very often", "Always", "Not applicable", "Extra"}},
		{"remove", []string{"0", "1", "2", "3", "4"}, []string{"Never", "Rarely", "Sometimes", "Very often", "Always"}},
		{"reorder", []string{"1", "0", "2", "3", "4", "5"}, []string{"Rarely", "Never", "Sometimes", "Very often", "Always", "Not applicable"}},
		{"swap labels", []string{"0", "1", "2", "3", "4", "5"}, []string{"Rarely", "Never", "Sometimes", "Very often", "Always", "Not applicable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := driverEditForm()
			form["option_position"], form["option_label"] = tc.positions, tc.labels
			if res := a.PostForm(path, form); res.Status != http.StatusBadRequest {
				t.Fatalf("editing options: %d %s", res.Status, res.Body)
			}
		})
	}
	if page := a.Get(path); strings.Contains(page.Body, "Updated Driver wording") {
		t.Fatal("refused edit saved other fields")
	}
	if res := a.PostForm(path, driverEditForm()); res.Status != http.StatusSeeOther {
		t.Fatalf("relabeling an option: %d %s", res.Status, res.Body)
	}
	if page := a.Get(path); !strings.Contains(page.Body, "Every time") || !strings.Contains(page.Body, "Updated Driver wording") {
		t.Fatal("library does not show saved wording and label")
	}
	if page := a.Get(settingsPath); !strings.Contains(page.Body, "<li>Always</li>") || strings.Contains(page.Body, "<li>Every time</li>") {
		t.Fatal("editing the library changed the frozen answer options")
	}
}

func driverEditForm() url.Values {
	return url.Values{
		"name": {"Updated Driver"}, "survey_item": {"Updated Driver wording"},
		"vote_label":      {"Improve this Driver"},
		"option_position": {"0", "1", "2", "3", "4", "5"},
		"option_label":    {"Never", "Rarely", "Sometimes", "Very often", "Every time", "I don't know / Not applicable"},
	}
}

func TestArchivePreservesFrozenQuestionAndRemovesItFromSelection(t *testing.T) {
	h := apptest.New(t)
	a := signedIn(t, h)
	driver := defaultLibrary(t).Drivers[0]
	scheduleAndOpen(t, h, a)
	path := questionLibraryPath + "/driver/" + driver.Key
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(snapshotClosePath(t, a), nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(path+"/archive", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("archive Driver: %d %s", res.Status, res.Body)
	}
	if page := a.Get(questionLibraryPath); page.Status != http.StatusOK || strings.Contains(page.Body, path) {
		t.Fatal("archived Driver still in library")
	}
	if page := a.Get(path); page.Status != http.StatusNotFound {
		t.Fatalf("editing archived Driver: %d", page.Status)
	}
	page := a.Get(settingsPath)
	if strings.Contains(page.Body, `value="`+driver.Key+`"`) {
		t.Fatal("archived Driver can still be selected")
	}
	if !strings.Contains(page.Body, "Closed Snapshot") || !strings.Contains(page.Body, "<p class=\"font-medium\">"+driver.Name+"</p>") {
		t.Fatal("archived Driver missing from its past Snapshot")
	}
	if res := a.PostForm(settingsPath+"/drivers", url.Values{"driver": {driver.Key}}); res.Status != http.StatusBadRequest {
		t.Fatalf("selecting an archived Driver: %d", res.Status)
	}

	if res := scheduleSnapshot(a, "2027-01-18", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("schedule next Snapshot: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC))
	waitForPage(t, a, settingsPath, "Open Snapshot")
	page = a.Get(settingsPath)
	if strings.Contains(page.Body, driver.Name) {
		t.Fatal("archived Driver appeared in the next Snapshot")
	}
}
