package app_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestSurveyGroupsVotesBySavedRatings(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time", "feedback_loop"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	path := surveyPath(t, c)
	values := url.Values{"driver:documentation": {"1"}, "driver:focus_time": {"3"}, "driver:feedback_loop": {"5"}}
	if res := c.PostForm(surveyFormAction(t, c.Get(path)), values); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}

	second := h.Client()
	second.LoginAs(seed.People[1].SlackUserID)
	page := second.Get(path)
	last := -1
	for _, want := range []string{"Rated lowest", `value="documentation"`, "Rated lower", `value="focus_time"`, "Rated highest", `value="feedback_loop"`} {
		index := strings.Index(page.Body, want)
		if index <= last {
			t.Fatalf("expected %q in order in Vote step: %d %s", want, page.Status, page.Body)
		}
		last = index
	}
	if strings.Contains(page.Body, "Your Response was recorded") || !strings.Contains(page.Body, "Comments show your name") {
		t.Fatalf("unexpected Vote step: %s", page.Body)
	}
}

func oneVote(key, comment, visibility string) url.Values {
	return url.Values{"vote": {key}, "comment:" + key: {comment}, "visibility:" + key: {visibility}}
}

func TestSurveyRejectsInvalidVotes(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	path := surveyPath(t, c)
	page := c.Get(path)
	keys := surveyDriverKeys(page.Body)
	ratings := url.Values{}
	for _, key := range keys {
		ratings.Set("driver:"+key, "3")
	}
	if res := c.PostForm(surveyFormAction(t, page), ratings); res.Status != http.StatusSeeOther {
		t.Fatalf("save ratings: %d %s", res.Status, res.Body)
	}

	action := surveyFormAction(t, c.Get(path))
	if len(keys) < 4 {
		t.Fatal("expected at least four eligible Drivers")
	}
	tooMany := url.Values{"vote": keys[:4]}
	for _, key := range keys[:4] {
		tooMany.Set("comment:"+key, "Needs attention")
		tooMany.Set("visibility:"+key, "global")
	}
	duplicate := oneVote(keys[0], "Needs attention", "global")
	duplicate.Add("vote", keys[0])
	tests := map[string]url.Values{
		"no Votes":           {},
		"too many Votes":     tooMany,
		"duplicate Vote":     duplicate,
		"blank Comment":      oneVote(keys[0], "  ", "global"),
		"invalid visibility": oneVote(keys[0], "Needs attention", "unknown"),
		"unknown Driver":     oneVote("unknown", "Needs attention", "global"),
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			res := c.PostForm(action, values)
			if res.Status != http.StatusBadRequest || !strings.Contains(res.Body, "provide a Comment") {
				t.Fatalf("expected Vote validation: %d %s", res.Status, res.Body)
			}
		})
	}
	if res := c.Get(path); strings.Contains(res.Body, "Your Response was recorded") {
		t.Fatal("invalid Votes completed the Response")
	}
	valid := oneVote(keys[0], "private-vote-payload", "limited")
	for _, key := range keys[1:3] {
		valid.Add("vote", key)
		valid.Set("comment:"+key, "Needs attention")
		valid.Set("visibility:"+key, "global")
	}
	if res := c.PostForm(action, valid); res.Status != http.StatusSeeOther {
		t.Fatalf("save valid Votes: %d %s", res.Status, res.Body)
	}
	if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
		t.Fatalf("finish valid Response: %d %s", res.Status, res.Body)
	}
	if strings.Contains(strings.Join(h.Logs.Lines(), "\n"), "private-vote-payload") {
		t.Fatal("survey logs contain Comment text")
	}
}

func TestPublishedVotesAndCommentVisibility(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)

	login := func(index int) *apptest.Client {
		c := h.Client()
		c.LoginAs(seed.People[index].SlackUserID)
		return c
	}
	for i := 1; i <= 3; i++ {
		c := login(i)
		path := surveyPath(t, c)
		ratings := url.Values{"driver:documentation": {"5"}, "driver:focus_time": {"3"}}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), ratings); res.Status != http.StatusSeeOther {
			t.Fatalf("save ratings: %d %s", res.Status, res.Body)
		}
		votes := oneVote("documentation", "Global documentation feedback", "global")
		if i == 1 {
			votes.Set("comment:documentation", "Limited documentation feedback")
			votes.Set("visibility:documentation", "limited")
		}
		if i <= 2 {
			votes.Add("vote", "focus_time")
			votes.Set("comment:focus_time", "<b>Global focus feedback</b>")
			votes.Set("visibility:focus_time", "global")
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), votes); res.Status != http.StatusSeeOther {
			t.Fatalf("save Votes: %d %s", res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("finish Response: %d %s", res.Status, res.Body)
		}
	}

	closePath := snapshotClosePath(t, a)
	path := "/results/" + strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	if res := a.Get(path); res.Status != http.StatusNotFound || !strings.Contains(res.Body, "Results unavailable") {
		t.Fatalf("Open Snapshot results: %d %s", res.Status, res.Body)
	}
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}

	if page := a.Get(path); !strings.Contains(page.Body, `aria-disabled="true"`) || !strings.Contains(page.Body, "No CSAT items") {
		t.Error("a Snapshot without CSAT should explain why the tab is disabled")
	}
	for _, viewer := range []struct {
		index   int
		limited bool
		count   string
	}{
		{0, true, "3"},   // Parent Team.
		{2, true, "3"},   // Same Team.
		{7, false, "2"},  // Sibling Team.
		{14, false, "2"}, // Unrelated Team.
		{18, false, "2"}, // No Team.
	} {
		res := login(viewer.index).Get(path)
		if res.Status != http.StatusOK {
			t.Fatalf("published results: %d %s", res.Status, res.Body)
		}
		if strings.Contains(res.Body, "documentation feedback") || strings.Contains(res.Body, "focus feedback") || strings.Contains(res.Body, "driver-comments") {
			t.Errorf("viewer %d: named Comments leaked into the Drivers table", viewer.index)
		}
		c := login(viewer.index)
		docs := c.Get(path + "/drivers/documentation/comments")
		focus := c.Get(path + "/drivers/focus_time/comments")
		if !strings.Contains(docs.Body, "Global documentation feedback") || !strings.Contains(docs.Body, seed.People[2].Name) ||
			strings.Contains(docs.Body, "Limited documentation feedback") != viewer.limited {
			t.Errorf("viewer %d has incorrect detail Comment visibility", viewer.index)
		}
		if !strings.Contains(focus.Body, "&lt;b&gt;Global focus feedback&lt;/b&gt;") || !strings.Contains(focus.Body, seed.People[1].Name) {
			t.Errorf("viewer %d missing escaped named Comment on Driver detail", viewer.index)
		}
		for _, want := range []string{"Vote rank", "Comments", "100.0%"} {
			if !strings.Contains(res.Body, want) {
				t.Errorf("viewer %d missing %q", viewer.index, want)
			}
		}
		for driver, cells := range map[string]string{"Documentation": "3,1," + viewer.count, "Focus time": "3,2,2"} {
			row := regexp.MustCompile(`<tr>\s*<th[^>]*>\s*<a [^>]*>` + driver + `\b.*?</tr>`).FindString(res.Body)
			numbers := regexp.MustCompile(`<td[^>]*>([0-9]+)</td>`).FindAllStringSubmatch(row, -1)
			var values []string
			for _, number := range numbers {
				values = append(values, number[1])
			}
			if strings.Join(values, ",") != cells || strings.Contains(row, seed.People[1].Name) {
				t.Errorf("viewer %d: unexpected %s result row %s", viewer.index, driver, row)
			}
		}
	}
	// The vote columns must stay Snapshot-wide too. A changing count could
	// identify a named author when only one person voted for a Driver.
	for _, index := range []int{0, 7} {
		c := login(index)
		for _, filter := range []string{"team%3A3", "team%3A4"} {
			res := c.Get(path + "?filter=" + filter)
			if res.Status != http.StatusOK || strings.Contains(res.Body, "documentation feedback") || strings.Contains(res.Body, "focus feedback") || strings.Contains(res.Body, "driver-comments") {
				t.Errorf("viewer %d: filter %s returned named Comments (status %d)", index, filter, res.Status)
			}
			table := regexp.MustCompile(`<tbody[^>]*>.*?</tbody>`).FindString(res.Body)
			cells := regexp.MustCompile(`<td[^>]*>([0-9]+)</td>`).FindAllStringSubmatch(table, -1)
			want := []string{"1", "3", "2", "2"}
			if index == 7 {
				want[1] = "2"
			}
			var got []string
			for _, cell := range cells {
				got = append(got, cell[1])
			}
			if strings.Join(got, ",") != strings.Join(want, ",") || strings.Count(table, "Hidden</td>") < 4 {
				t.Errorf("viewer %d: filter %s should keep Snapshot-wide vote columns and suppress small-cohort scores", index, filter)
			}
			if !strings.Contains(res.Body, "filter="+filter+"&amp;sort=rank") {
				t.Errorf("viewer %d: Vote rank sort link lost the filter", index)
			}
		}
	}
}
