package app_test

import (
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

var surveyOutcomeField = regexp.MustCompile(`name="outcome:([^"]+)"`)

func surveyOutcomeKeys(body string) []string {
	var keys []string
	for _, match := range surveyOutcomeField.FindAllStringSubmatch(body, -1) {
		if len(keys) == 0 || keys[len(keys)-1] != match[1] {
			keys = append(keys, match[1])
		}
	}
	return keys
}

// outcomeAnswers answers every Outcome favorably and loses 10% of the week.
func outcomeAnswers() url.Values {
	return url.Values{
		"outcome:ease_of_delivery": {"4"},
		"outcome:speed":            {"4"},
		"outcome:quality":          {"4"},
		"outcome:energy":           {"4"},
		"outcome:weekly_time_loss": {"10"},
	}
}

// finishOutcomes skips any pending Allocation questions, submits Outcomes, then
// answers the Last few questions step, if there is one, with each Workflow's
// first option. It returns the response to the last post.
func finishOutcomes(t *testing.T, c *apptest.Client, path string, answers url.Values) *apptest.Response {
	t.Helper()
	skipAllocations(t, c, path)
	page := c.Get(path)
	if !strings.Contains(page.Body, "Outcomes") {
		t.Fatalf("expected the Outcomes step: %d %s", page.Status, page.Body)
	}
	res := c.PostForm(surveyFormAction(t, page), answers)
	if res.Status != http.StatusSeeOther {
		return res
	}
	if last := c.Get(path); strings.Contains(last.Body, "Last few questions") {
		res = c.PostForm(surveyFormAction(t, last), firstWorkflowAnswers(last.Body))
	}
	return res
}

var surveyWorkflowOption = regexp.MustCompile(`name="workflow:([^"]+)" value="([^"]+)"`)

// firstWorkflowAnswers picks the first option of each Workflow on the page.
func firstWorkflowAnswers(body string) url.Values {
	answers := url.Values{}
	for _, match := range surveyWorkflowOption.FindAllStringSubmatch(body, -1) {
		if !answers.Has("workflow:" + match[1]) {
			answers.Set("workflow:"+match[1], match[2])
		}
	}
	return answers
}

func TestOutcomesStepFollowsVotesAndAsksEveryoneEaseOfDelivery(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))

	for i := range 2 {
		c := h.Client()
		c.LoginAs(seed.People[i+1].SlackUserID)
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
		skipAllocations(t, c, path)

		step := c.Get(path)
		if strings.Contains(step.Body, "Your Response was recorded") {
			t.Fatal("saving Votes recorded the Response before the Outcomes")
		}
		got := strings.Join(surveyOutcomeKeys(step.Body), ",")
		want := "speed,quality,ease_of_delivery,energy,weekly_time_loss"
		if got != want {
			t.Fatalf("Respondent %d: Outcomes %s, want %s", i, got, want)
		}
		for _, label := range []string{"Very slow", "Very stable", "50% or more"} {
			if !strings.Contains(step.Body, label) {
				t.Errorf("Outcomes step missing %q", label)
			}
		}

		back := c.Get(path + "?step=votes")
		if !strings.Contains(back.Body, `value="`+keys[0]+`" checked`) || !strings.Contains(back.Body, "Improve this Driver") {
			t.Fatalf("going back lost the saved Vote: %s", back.Body)
		}

		action := surveyFormAction(t, step)
		partial := outcomeAnswers()
		partial.Del("outcome:ease_of_delivery")
		invalid := outcomeAnswers()
		invalid.Set("outcome:weekly_time_loss", "15")
		cases := map[string]url.Values{"missing Outcome": partial, "invalid option": invalid}
		for name, values := range cases {
			if res := c.PostForm(action, values); res.Status != http.StatusBadRequest {
				t.Fatalf("%s: %d %s", name, res.Status, res.Body)
			}
		}
		if res := c.Get(path); strings.Contains(res.Body, "Your Response was recorded") {
			t.Fatal("invalid Outcomes completed the Response")
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("finish: %d %s", res.Status, res.Body)
		}
		if res := c.Get(path); !strings.Contains(res.Body, "Your Response was recorded") {
			t.Fatalf("missing completion confirmation: %s", res.Body)
		}
	}
}

// overviewRespondent is one Respondent's answers in the Overview test.
type overviewRespondent struct {
	speed, quality, ease, energy, timeLoss string
	votes                                  []string
}

func TestOverviewShowsIndexOutcomesParticipationAndTopVotes(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time", "clear_requirements", "learning"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)
	// Vote counts: Documentation 3, Focus time 2, Clear requirements 1 and
	// Room to learn 1.
	respondents := []overviewRespondent{
		{"5", "5", "5", "3", "0", []string{"documentation", "focus_time"}},
		{"4", "5", "4", "3", "10", []string{"documentation", "focus_time"}},
		{"2", "5", "1", "3", "20", []string{"documentation"}},
		{"1", "3", "2", "4", "50", []string{"clear_requirements", "learning"}},
	}
	for i, r := range respondents {
		c := h.Client()
		c.LoginAs(seed.People[i+1].SlackUserID)
		path := surveyPath(t, c)
		ratings := url.Values{
			"driver:documentation": {"5"}, "driver:clear_requirements": {"5"},
			"driver:focus_time": {"2"}, "driver:learning": {"2"},
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), ratings); res.Status != http.StatusSeeOther {
			t.Fatalf("save ratings: %d %s", res.Status, res.Body)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), votesFor(r.votes...)); res.Status != http.StatusSeeOther {
			t.Fatalf("save Votes: %d %s", res.Status, res.Body)
		}
		answers := url.Values{
			"outcome:speed": {r.speed}, "outcome:quality": {r.quality},
			"outcome:ease_of_delivery": {r.ease}, "outcome:energy": {r.energy}, "outcome:weekly_time_loss": {r.timeLoss},
		}

		if res := finishOutcomes(t, c, path, answers); res.Status != http.StatusSeeOther {
			t.Fatalf("finish: %d %s", res.Status, res.Body)
		}
	}
	closePath := snapshotClosePath(t, a)
	id := strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	overview := "/results/" + id + "/summary"
	if res := a.Get(overview); res.Status != http.StatusNotFound {
		t.Fatalf("Open Snapshot Overview: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}
	viewer := h.Client()
	viewer.LoginAs(seed.People[9].SlackUserID)
	if res := h.Client().Get(overview); res.Status != http.StatusSeeOther {
		t.Fatalf("signed-out Overview: %d", res.Status)
	}

	res := viewer.Get(overview)
	if res.Status != http.StatusOK {
		t.Fatalf("Overview: %d %s", res.Status, res.Body)
	}
	timeLoss := summaryCard(t, res.Body, "Weekly time loss")
	if !regexp.MustCompile(`bg-emerald-50[^"]*" title="Weekly time loss down −12 pts since the comparison Snapshot"`).MatchString(timeLoss) {
		t.Errorf("a fall in weekly time loss should have a green down badge: %s", timeLoss)
	}
	// Two Drivers are always favorable and two never, so the Index is 50.
	wantCards := map[string]string{
		"Experience Index": ">50<",
		"Speed":            "50.0%", // 5, 4 of 5, 4, 2, 1.
		"Quality":          "75.0%", // 5, 5, 5 of 5, 5, 5, 3.
		"Ease of delivery": "50.0%", // 5, 4 of 5, 4, 1, 2.
		"Energy":           "25.0%", // 4 of 3, 3, 3, 4.
		"Weekly time loss": "20.0%", // Mean of 0, 10, 20, 50.
		"Participation":    "4 of 18",
	}
	for name, want := range wantCards {
		if got := summaryCard(t, res.Body, name); !strings.Contains(got, want) {
			t.Errorf("%s card should show %s: %s", name, want, got)
		}
	}
	if got := topVotes(t, res.Body); got != "1 Documentation, 2 Focus time, 3 Clear requirements" {
		t.Errorf("top Votes should list only the three highest-ranked Drivers, got %q", got)
	}
	if !regexp.MustCompile(`href="/results/` + id + `(\?[^"]*)?"`).MatchString(res.Body) {
		t.Error("Overview has no link to the Drivers tab")
	}
	if drivers := viewer.Get("/results/" + id); !regexp.MustCompile(`href="/results/` + id + `/summary(\?[^"]*)?"`).MatchString(drivers.Body) {
		t.Error("Drivers tab has no link to the Overview")
	}

	engineering := viewer.Get(overview + "?filter=team%3A1")
	if got := topVotes(t, engineering.Body); got != "1 Documentation, 2 Focus time, 3 Clear requirements" {
		t.Errorf("filtered top Votes should match the whole Snapshot, got %q", got)
	}
	if got := summaryCard(t, engineering.Body, "Top voted Drivers"); !strings.Contains(got, "whole Snapshot") {
		t.Errorf("filtered top Votes should say they cover the whole Snapshot: %s", got)
	}
	if got := summaryCard(t, engineering.Body, "Participation"); !strings.Contains(got, "4 of 14") {
		t.Errorf("Engineering Participation should count its sub-Teams: %s", got)
	}

}

func TestOverviewComparesOutcomesAndShowsTrend(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	initial := c.Get("/results/summary")
	snapshots := resultsSnapshotOptions(t, initial.Body, "snapshot")
	if initial.Status != http.StatusOK || len(snapshots) != 3 {
		t.Fatalf("seeded Overview: %d %v", initial.Status, snapshots)
	}
	speed := func(body string) float64 {
		t.Helper()
		m := regexp.MustCompile(`([0-9]+\.[0-9])%`).FindStringSubmatch(summaryCard(t, body, "Speed"))
		if len(m) != 2 {
			t.Fatalf("missing Speed score: %s", summaryCard(t, body, "Speed"))
		}
		value, _ := strconv.ParseFloat(m[1], 64)
		return value
	}
	latest, middle, oldest := snapshots[0][1], snapshots[1][1], snapshots[2][1]
	for _, filter := range []string{"", "team%3A1"} {
		query := "?compare=" + oldest
		if filter != "" {
			query += "&filter=" + filter
		}
		compared := c.Get("/results/" + latest + "/summary" + query)
		prior := c.Get("/results/" + oldest + "/summary?filter=" + filter)
		want := speed(compared.Body) - speed(prior.Body)
		card := summaryCard(t, compared.Body, "Speed")
		m := regexp.MustCompile(`aria-hidden="true">([+−][0-9]+|0) pts<`).FindStringSubmatch(card)
		if len(m) != 2 {
			t.Fatalf("filter %q: Speed card has no comparison: %s", filter, card)
		}
		// Both displayed scores are rounded, so allow for rounding.
		if got, _ := strconv.ParseFloat(strings.ReplaceAll(m[1], "−", "-"), 64); math.Abs(got-want) > 0.6 {
			t.Errorf("filter %q: Speed card compares by %v pts, want about %.1f", filter, got, want)
		}

		label := regexp.MustCompile(`aria-label="Speed trend: ([^"]+)"`).FindStringSubmatch(summaryCard(t, compared.Body, "Speed"))
		if len(label) != 2 {
			t.Fatalf("filter %q: missing Speed trend", filter)
		}
		points := strings.Split(label[1], ", ")
		middleSpeed := speed(c.Get("/results/" + middle + "/summary?filter=" + filter).Body)
		wantPoints := []string{
			strconv.FormatFloat(speed(prior.Body), 'f', 1, 64) + "%",
			strconv.FormatFloat(middleSpeed, 'f', 1, 64) + "%",
			strconv.FormatFloat(speed(compared.Body), 'f', 1, 64) + "%",
		}
		if strings.Join(points, ", ") != strings.Join(wantPoints, ", ") {
			t.Errorf("filter %q: Speed trend %v, want oldest to newest %v", filter, points, wantPoints)
		}
	}
	older := c.Get("/results/" + middle + "/summary")
	if label := regexp.MustCompile(`aria-label="Speed trend: ([^"]+)"`).FindStringSubmatch(older.Body); len(label) != 2 || strings.Count(label[1], "%") != 2 {
		t.Errorf("an older Snapshot's trend should stop at that Snapshot: %v", label)
	}
	if got := summaryCard(t, c.Get("/results/"+oldest+"/summary").Body, "Speed"); strings.Contains(got, "ring-inset") {
		t.Errorf("the oldest Snapshot has nothing to compare to: %s", got)
	}
}

func votesFor(keys ...string) url.Values {
	votes := url.Values{}
	for _, key := range keys {
		votes.Add("vote", key)
		votes.Set("comment:"+key, "Needs attention")
		votes.Set("visibility:"+key, "global")
	}
	return votes
}

// topVotes lists the top voted Drivers as "rank name" pairs.
func topVotes(t *testing.T, body string) string {
	t.Helper()
	var got []string
	for _, item := range regexp.MustCompile(`<li[^>]*>(.*?)</li>`).FindAllStringSubmatch(summaryCard(t, body, "Top voted Drivers"), -1) {
		got = append(got, strings.Join(strings.Fields(strings.ReplaceAll(stripTags(item[1]), ".", " ")), " "))
	}
	return strings.Join(got, ", ")
}

// summaryCard returns the Summary section labelled with name.
func summaryCard(t *testing.T, body, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<section[^>]*>\s*<h2[^>]*>` + regexp.QuoteMeta(name) + `</h2>.*?</section>`).FindString(body)
	if m == "" {
		t.Fatalf("Overview has no %q card", name)
	}
	return m
}
