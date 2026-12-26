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
	"github.com/devuo/opendx/internal/survey"
)

func TestSurveyStartsWithDriverRatings(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	for _, person := range seed.People[1:3] {
		c := h.Client()
		c.LoginAs(person.SlackUserID)
		page := c.Get("/survey")
		if page.Status != http.StatusOK || !strings.Contains(page.Body, "Rate the Drivers") ||
			strings.Contains(page.Body, "Do you write code?") {
			t.Fatalf("opening survey: %d %s", page.Status, page.Body)
		}
	}
}

func surveyFormAction(t *testing.T, res *apptest.Response) string {
	t.Helper()
	_, tail, found := strings.Cut(res.Body, `action="/survey/`)
	action, _, _ := strings.Cut(tail, `"`)
	if !found {
		t.Fatalf("survey form missing: %d %s", res.Status, res.Body)
	}
	return "/survey/" + action
}

func TestSurveyShowsSameFrozenDriversInRespondentOrder(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("changing next Snapshot's Drivers: %d %s", res.Status, res.Body)
	}
	lib, err := survey.DefaultLibrary()
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, d := range lib.Drivers {
		if d.Selected {
			all = append(all, d.Key)
		}
	}

	var firstOrder []string
	for _, index := range []int{1, 2, 3} {
		c := h.Client()
		c.LoginAs(seed.People[index].SlackUserID)
		path := surveyPath(t, c)
		page := c.Get(path)
		if page.Status != http.StatusOK {
			t.Fatalf("ratings: %d %s", page.Status, page.Body)
		}
		order := surveyDriverKeys(page.Body)
		got, want := slices.Clone(order), slices.Clone(all)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("Respondent %d: Drivers %v, want %v", index, got, want)
		}
		for _, label := range []string{"Never", "Rarely", "Sometimes", "Very often", "Always", "Not applicable", "anonymous in results"} {
			if !strings.Contains(page.Body, label) {
				t.Errorf("ratings missing %q", label)
			}
		}
		if !slices.Equal(order, surveyDriverKeys(c.Get(path).Body)) {
			t.Error("Driver order changed on refresh")
		}
		if index == 1 {
			firstOrder = order
		}
		if index == 2 && slices.Equal(firstOrder, order) {
			t.Error("Different Respondents saw the same order")
		}
	}
}

var surveyDriverField = regexp.MustCompile(`name="driver:([^"]+)"`)

func surveyDriverKeys(body string) []string {
	var keys []string
	for _, match := range surveyDriverField.FindAllStringSubmatch(body, -1) {
		if len(keys) == 0 || keys[len(keys)-1] != match[1] {
			keys = append(keys, match[1])
		}
	}
	return keys
}

func surveyPath(t *testing.T, c *apptest.Client) string {
	t.Helper()
	return strings.TrimSuffix(surveyFormAction(t, c.Get("/survey")), "/ratings")
}

func TestSurveyRecordsResponseOnlyAfterValidFinish(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	path := surveyPath(t, c)
	page := c.Get(path)
	finish := surveyFormAction(t, page)
	keys := surveyDriverKeys(page.Body)
	if len(keys) < 2 {
		t.Fatal("expected multiple Drivers")
	}

	answers := url.Values{}
	for _, key := range keys[1:] {
		answers.Set("driver:"+key, "5")
	}
	if res := c.PostForm(finish, answers); res.Status != http.StatusBadRequest {
		t.Fatalf("partial finish: %d %s", res.Status, res.Body)
	}
	answers.Set("driver:"+keys[0], "0") // I don't know / Not applicable.
	answers.Set("driver:unknown", "5")
	if res := c.PostForm(finish, answers); res.Status != http.StatusBadRequest {
		t.Fatalf("unknown Driver rating: %d %s", res.Status, res.Body)
	}
	answers.Del("driver:unknown")
	answers.Set("driver:"+keys[0], "9")
	if res := c.PostForm(finish, answers); res.Status != http.StatusBadRequest {
		t.Fatalf("invalid rating: %d %s", res.Status, res.Body)
	}
	answers.Set("driver:"+keys[0], "0")

	second := h.Client()
	second.LoginAs(seed.People[1].SlackUserID)
	if page := second.Get(path); !strings.Contains(page.Body, "Rate the Drivers") || strings.Contains(page.Body, "Your Response was recorded") {
		t.Fatalf("incomplete survey appeared finished: %s", page.Body)
	}
	if res := second.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("saving ratings: %d %s", res.Status, res.Body)
	}
	if res := second.PostForm(surveyFormAction(t, second.Get(path)), oneVote(keys[0], "Improve this Driver", "global")); res.Status != http.StatusSeeOther {
		t.Fatalf("saving Votes: %d %s", res.Status, res.Body)
	}
	skipAllocations(t, second, path)
	if res := second.PostForm(surveyFormAction(t, second.Get(path)), outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("saving Outcomes: %d %s", res.Status, res.Body)
	}
	last := second.Get(path)
	finish = surveyFormAction(t, last)
	answers = firstWorkflowAnswers(last.Body)
	if res := second.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
	}
	if res := second.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("retrying finish: %d %s", res.Status, res.Body)
	}
	if page := c.Get(path + "?step=ratings"); !strings.Contains(page.Body, "Your Response was recorded") || strings.Contains(page.Body, "Do you write code?") {
		t.Fatalf("missing completion confirmation: %s", page.Body)
	}
}

func TestSurveyRequiresAnOpenSnapshotAndPopulationMembership(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	if res := c.Get("/survey"); res.Status != http.StatusNotFound {
		t.Fatalf("no open Snapshot: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)

	if !navHas(t, c.Get("/").Body, "/survey") {
		t.Error("the navigation has no survey link for a Respondent")
	}
	step := surveyFormAction(t, c.Get("/survey"))
	outsider := h.Client()
	outsider.LoginAs(seed.People[len(seed.People)-1].SlackUserID)
	if res := outsider.Get("/survey"); res.Status != http.StatusNotFound {
		t.Fatalf("outside the population: %d %s", res.Status, res.Body)
	}
	if res := outsider.PostForm(step, nil); res.Status != http.StatusNotFound {
		t.Fatalf("outside the population POST: %d %s", res.Status, res.Body)
	}
	anonymous := h.Client()
	if res := anonymous.Get("/survey"); res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("signed out: %d %s", res.Status, res.Body)
	}

	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(snapshotClosePath(t, a), url.Values{}); res.Status != http.StatusSeeOther {
		t.Fatalf("closing Snapshot: %d %s", res.Status, res.Body)
	}
	if res := c.PostForm(step, nil); res.Status != http.StatusNotFound {
		t.Fatalf("closed Snapshot POST: %d %s", res.Status, res.Body)
	}
}

func TestSurveySubmitPayloadStaysOutOfLogs(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	path := surveyPath(t, c)
	page := c.Get(path)
	finish := surveyFormAction(t, page)
	keys := surveyDriverKeys(page.Body)
	if len(keys) == 0 {
		t.Fatal("expected Drivers")
	}

	answers := url.Values{}
	for _, key := range keys {
		answers.Set("driver:"+key, "4")
	}
	const ratingMarker = "private-driver-rating-payload"
	field := "driver:" + keys[0]
	answers.Set(field, ratingMarker)
	if res := c.PostForm(finish, answers); res.Status != http.StatusBadRequest {
		t.Fatalf("invalid rating: %d %s", res.Status, res.Body)
	}
	answers.Set(field, "4")
	if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("valid finish: %d %s", res.Status, res.Body)
	}

	logs := strings.Join(h.Logs.Lines(), "\n")
	if !strings.Contains(logs, finish) {
		t.Fatal("survey request was missing from HTTP logs")
	}
	for _, secret := range []string{ratingMarker, field} {
		if strings.Contains(logs, secret) {
			t.Errorf("survey logs contain payload data %q", secret)
		}
	}
}
