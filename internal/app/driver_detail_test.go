package app_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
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

// detailResponse is one Response in a published Snapshot, by seed.People index.
type detailResponse struct {
	person  int
	ratings map[string]int
	votes   map[string]schema.DriverVote
}

func global(comment string) schema.DriverVote {
	return schema.DriverVote{Comment: comment, Visibility: schema.CommentGlobal}
}

// publishDriverHistory replaces the seeded history with closed Snapshots, oldest first.
func publishDriverHistory(t *testing.T, h *apptest.Harness, snapshots []struct {
	sendDate  time.Time
	drivers   [][2]string // key, name
	responses []detailResponse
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
		for _, d := range s.drivers {
			questions = append(questions, schema.SnapshotQuestion{Kind: "driver", Key: d[0], Name: d[1], SurveyItem: "When I work on " + d[1] + ", it goes well."})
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
			if err := client.Response.Create().SetRespondent(respondent).
				SetDriverRatings(r.ratings).SetDriverVotes(r.votes).Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ids
}

func ratings(documentation int) map[string]int {
	return map[string]int{"documentation": documentation, "focus_time": 3}
}

// Three Snapshots: Documentation is asked in the first and last, and the middle
// one asks a replacement question with the same name but a new identity.
func driverDetailFixture(t *testing.T) (*apptest.Harness, []string) {
	h := apptest.New(t)
	type snapshot = struct {
		sendDate  time.Time
		drivers   [][2]string
		responses []detailResponse
	}
	ids := publishDriverHistory(t, h, []snapshot{
		{
			sendDate: time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC),
			drivers:  [][2]string{{"documentation", "Documentation"}, {"focus_time", "Focus time"}},
			responses: []detailResponse{
				{person: 1, ratings: ratings(5), votes: map[string]schema.DriverVote{"documentation": global("First docs comment")}},
				{person: 2, ratings: ratings(5), votes: map[string]schema.DriverVote{"documentation": global("First docs comment")}},
				{person: 3, ratings: ratings(3), votes: map[string]schema.DriverVote{"focus_time": global("Focus")}},
				{person: 7, ratings: ratings(1)},
				{person: 0, ratings: ratings(3)},
				{person: 8, ratings: ratings(2)},
			},
		},
		{
			sendDate: time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC),
			drivers:  [][2]string{{"focus_time", "Focus time"}, {"docs_new", "Documentation"}},
			responses: []detailResponse{
				{person: 1, ratings: map[string]int{"docs_new": 1, "focus_time": 3}, votes: map[string]schema.DriverVote{"docs_new": global("Replacement")}},
				{person: 2, ratings: map[string]int{"docs_new": 1, "focus_time": 3}, votes: map[string]schema.DriverVote{"docs_new": global("Replacement")}},
				{person: 3, ratings: map[string]int{"docs_new": 1, "focus_time": 3}, votes: map[string]schema.DriverVote{"docs_new": global("Replacement")}},
				{person: 4, ratings: map[string]int{"docs_new": 1, "focus_time": 3}, votes: map[string]schema.DriverVote{"focus_time": global("Focus")}},
			},
		},
		{
			sendDate: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
			drivers:  [][2]string{{"focus_time", "Focus time"}, {"documentation", "Documentation"}},
			responses: []detailResponse{
				{person: 0, ratings: ratings(3)},
				{person: 1, ratings: ratings(5), votes: map[string]schema.DriverVote{"documentation": global("Platform docs are great")}},
				{person: 2, ratings: ratings(5), votes: map[string]schema.DriverVote{"documentation": global("Search is slow")}},
				{person: 3, ratings: ratings(4)},
				{person: 7, ratings: ratings(1), votes: map[string]schema.DriverVote{"documentation": {Comment: "Product docs are thin", Visibility: schema.CommentLimited}}},
				{person: 8, ratings: ratings(2)},
				{person: 14, ratings: ratings(3), votes: map[string]schema.DriverVote{"focus_time": global("Too many meetings")}},
				{person: 15, ratings: ratings(3), votes: map[string]schema.DriverVote{"focus_time": global("Too many meetings")}},
				{person: 16, ratings: ratings(4), votes: map[string]schema.DriverVote{"focus_time": global("Too many meetings")}},
				{person: 17, ratings: ratings(5), votes: map[string]schema.DriverVote{"focus_time": global("Too many meetings")}},
			},
		},
	})
	return h, ids
}

func TestDriverDetailTabsAreReachableByURL(t *testing.T) {
	h, ids := driverDetailFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	base := "/results/" + ids[2] + "/drivers/documentation"

	list := c.Get("/results/" + ids[2])
	if !strings.Contains(list.Body, `href="`+base+`"`) {
		t.Fatalf("Drivers results should link to the Driver detail view: %s", list.Body)
	}
	for path, want := range map[string]string{
		base:                 "Survey item",
		base + "/breakdowns": "Platform",
		base + "/votes":      "Highlight all",
		base + "/comments":   "Platform docs are great",
		base + "/overview":   "",
		base + "/unknown":    "",
		"/results/" + ids[2] + "/drivers/docs_new":      "",
		"/results/" + ids[1] + "/drivers/documentation": "",
	} {
		res := c.Get(path)
		if want == "" {
			if res.Status != http.StatusNotFound {
				t.Errorf("%s: got %d, want 404", path, res.Status)
			}
			continue
		}
		if res.Status != http.StatusOK || !strings.Contains(res.Body, want) || !strings.Contains(res.Body, "When I work on Documentation, it goes well.") {
			t.Errorf("%s: missing %q (%d): %s", path, want, res.Status, res.Body)
		}
		if !strings.Contains(res.Body, `aria-current="page" href="`+path+`"`) {
			t.Errorf("%s: tab is not marked current", path)
		}
	}
	if res := h.Client().Get(base + "/votes"); res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("signed-out Driver detail: %d", res.Status)
	}
}

func TestDriverDetailOverviewTrendsFollowQuestionIdentity(t *testing.T) {
	h, ids := driverDetailFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	res := c.Get("/results/" + ids[2] + "/drivers/documentation")
	for _, want := range []string{
		"Percent favorable", "50.0%", "10 applicable ratings",
		// Current distribution: Bad 2, So-so 3, Good 5 of 10.
		"Bad 20.0%", "So-so 30.0%", "Good 50.0%",
		// Trend points line up by question key, not position or name.
		"7 Sep 2026: average 3.2", "2 Nov 2026: average 3.5", "5 Oct 2026: not asked",
		"7 Sep 2026: Bad 33.3%, So-so 33.3%, Good 33.3%",
	} {
		if !strings.Contains(res.Body, want) {
			t.Errorf("Overview missing %q", want)
		}
	}
	if strings.Contains(res.Body, "average 1.0") {
		t.Error("trend mixed in the replacement question that only shares the name")
	}

	// The older Snapshot's view only covers Snapshots up to it.
	older := c.Get("/results/" + ids[0] + "/drivers/documentation")
	if older.Status != http.StatusOK || !strings.Contains(older.Body, "7 Sep 2026: average 3.2") || strings.Contains(older.Body, "2 Nov 2026") {
		t.Fatalf("older Driver detail: %d", older.Status)
	}
}

func breakdownRow(t *testing.T, body, team string) string {
	t.Helper()
	return regexp.MustCompile(`<tr[^>]*><th scope="row"[^>]*>` + regexp.QuoteMeta(team) + `</th>.*?</tr>`).FindString(body)
}

func TestDriverDetailBreakdownsHideSmallTeams(t *testing.T) {
	h, ids := driverDetailFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	res := c.Get("/results/" + ids[2] + "/drivers/documentation/breakdowns")
	if res.Status != http.StatusOK {
		t.Fatalf("Breakdowns: %d %s", res.Status, res.Body)
	}
	for team, want := range map[string][]string{
		// Engineering covers its sub-Teams: 3, 5, 5, 4, 1, 2 against 3, 5, 5, 3, 1, 2.
		// Design can't see Product Engineering's Limited Vote, so it isn't counted.
		"Engineering": {"50.0%", "+16.7", ">2</td>", ">6</td>"},
		"Platform":    {"100.0%", "+33.3", ">2</td>", ">3</td>"},
		"Design":      {"50.0%", "N/A", ">0</td>", ">4</td>"},
	} {
		row := breakdownRow(t, res.Body, team)
		for _, w := range want {
			if !strings.Contains(row, w) {
				t.Errorf("%s row missing %q: %s", team, w, row)
			}
		}
	}
	if breakdownRow(t, res.Body, "Product Engineering") != "" || strings.Contains(res.Body, "Product Engineering") {
		t.Error("Breakdowns show a Team with fewer than three Responses")
	}
	if strings.Index(res.Body, ">Engineering<") > strings.Index(res.Body, ">Platform<") {
		t.Error("sub-Team listed before its parent")
	}

	// The Limited Vote's author's Team sees it in the Comments and the count.
	product := h.Client()
	product.LoginAs(seed.People[8].SlackUserID)
	own := product.Get("/results/" + ids[2] + "/drivers/documentation/breakdowns")
	if row := breakdownRow(t, own.Body, "Engineering"); !strings.Contains(row, ">3</td>") {
		t.Errorf("Product Engineering should count the Limited Vote it can see: %s", row)
	}
}

func TestDriverDetailVotesBumpChart(t *testing.T) {
	h, ids := driverDetailFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)
	res := c.Get("/results/" + ids[2] + "/drivers/documentation/votes")
	for _, want := range []string{
		"<svg", "Highlight all", `x-model="all"`,
		"Documentation, 7 Sep 2026: rank 1", "Documentation, 2 Nov 2026: rank 2",
		"Focus time, 7 Sep 2026: rank 2", "Focus time, 2 Nov 2026: rank 1",
	} {
		if !strings.Contains(res.Body, want) {
			t.Errorf("Votes tab missing %q", want)
		}
	}
	// The replacement question shares the name but is its own line.
	highlighted := regexp.MustCompile(`<g stroke="#4f46e5".*?</g>`).FindString(res.Body)
	if !strings.Contains(highlighted, "Documentation, 7 Sep 2026: rank 1") || strings.Contains(highlighted, "5 Oct 2026") ||
		!strings.Contains(res.Body, "Documentation, 5 Oct 2026: rank 1") {
		t.Errorf("bump chart should keep the replacement question on its own line: %s", highlighted)
	}
}

func TestDriverDetailCommentsRespectVisibility(t *testing.T) {
	h, ids := driverDetailFixture(t)
	path := "/results/" + ids[2] + "/drivers/documentation/comments"
	design := h.Client()
	design.LoginAs(seed.People[14].SlackUserID)
	res := design.Get(path)
	for _, want := range []string{"Platform docs are great", "Search is slow", seed.People[1].Name} {
		if !strings.Contains(res.Body, want) {
			t.Errorf("Comments missing %q", want)
		}
	}
	for _, unwanted := range []string{"Product docs are thin", "Too many meetings", "First docs comment"} {
		if strings.Contains(res.Body, unwanted) {
			t.Errorf("Comments show %q", unwanted)
		}
	}
	product := h.Client()
	product.LoginAs(seed.People[8].SlackUserID)
	if res := product.Get(path); !strings.Contains(res.Body, "Product docs are thin") {
		t.Error("author's Team cannot see a Limited Comment")
	}
}

// Scores that differ from a published sub-Team, or from the whole Snapshot,
// by fewer than three ratings would reveal how those few people answered.
func TestDriverDetailBreakdownsBlockDifferencing(t *testing.T) {
	h := apptest.New(t)
	drivers := [][2]string{{"documentation", "Documentation"}}
	ids := publishDriverHistory(t, h, []struct {
		sendDate  time.Time
		drivers   [][2]string
		responses []detailResponse
	}{
		{
			// Engineering has 4 ratings and Platform 3; Design 4 of 8 overall.
			sendDate: time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC), drivers: drivers,
			responses: []detailResponse{
				{person: 1, ratings: ratings(5), votes: map[string]schema.DriverVote{"documentation": global("Docs")}},
				{person: 2, ratings: ratings(5)}, {person: 3, ratings: ratings(4)},
				{person: 7, ratings: ratings(1), votes: map[string]schema.DriverVote{"documentation": {Comment: "Docs", Visibility: schema.CommentLimited}}},
				{person: 14, ratings: ratings(3)}, {person: 15, ratings: ratings(3)}, {person: 16, ratings: ratings(4)}, {person: 17, ratings: ratings(5)},
			},
		},
		{
			// Engineering 6 against Platform 3 and the whole Snapshot 10 is safe.
			sendDate: time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC), drivers: drivers,
			responses: []detailResponse{
				{person: 0, ratings: ratings(3)},
				{person: 1, ratings: ratings(5)}, {person: 2, ratings: ratings(5)}, {person: 3, ratings: ratings(4)},
				{person: 7, ratings: ratings(1)}, {person: 8, ratings: ratings(2)},
				{person: 14, ratings: ratings(3)}, {person: 15, ratings: ratings(3)}, {person: 16, ratings: ratings(4)}, {person: 17, ratings: ratings(5)},
			},
		},
	})
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)

	older := c.Get("/results/" + ids[0] + "/drivers/documentation/breakdowns")
	// Engineering's Votes minus Platform's would show whether Product
	// Engineering's one Respondent voted, though their Comment is Limited.
	if row := breakdownRow(t, older.Body, "Engineering"); strings.Count(row, ">Hidden</td>") != 3 {
		t.Errorf("Engineering should hide its score, Votes and sample size: %s", row)
	}
	if row := breakdownRow(t, older.Body, "Platform"); !strings.Contains(row, ">1</td>") {
		t.Errorf("Platform should show its Vote: %s", row)
	}
	for team, want := range map[string]string{
		"Engineering": "Hidden", // minus Platform would reveal one rating
		"Platform":    "Hidden", // the whole Snapshot minus Platform and Design would too
		"Design":      "50.0%",
	} {
		if row := breakdownRow(t, older.Body, team); !strings.Contains(row, want) || (want == "Hidden" && strings.Contains(row, "%")) {
			t.Errorf("older %s row should show %s: %s", team, want, row)
		}
	}

	res := c.Get("/results/" + ids[1] + "/drivers/documentation/breakdowns")
	for team, want := range map[string][]string{
		"Engineering": {"50.0%", ">Hidden</td>"},
		"Platform":    {"100.0%", ">Hidden</td>"},
		"Design":      {"50.0%", ">0</span>"},
	} {
		row := breakdownRow(t, res.Body, team)
		for _, w := range want {
			if !strings.Contains(row, w) {
				t.Errorf("%s row missing %q: %s", team, w, row)
			}
		}
	}
}

// A delta reveals its baseline score, which must not combine with a sub-Team
// published only on the baseline's own Breakdowns tab.
func TestDriverDetailDeltaNeedsPublishedBaselineScore(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	research := teamID(t, createTeam(t, a, "Research", ""))
	for _, i := range []int{18, 19} {
		if res := a.PostForm("/admin/people/"+seed.People[i].SlackUserID+"/team", url.Values{"team_id": {research}}); res.Status != http.StatusSeeOther {
			t.Fatalf("move Person to Research: %d %s", res.Status, res.Body)
		}
	}
	drivers := [][2]string{{"documentation", "Documentation"}}
	ids := publishDriverHistory(t, h, []struct {
		sendDate  time.Time
		drivers   [][2]string
		responses []detailResponse
	}{
		{
			// Platform 3 is published; Engineering 4 is not, as it would
			// reveal its one direct member's rating. Research's two
			// unlisted Responses keep the whole-Snapshot remainder at three.
			sendDate: time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC), drivers: drivers,
			responses: []detailResponse{
				{person: 0, ratings: ratings(5)},
				{person: 1, ratings: ratings(5)}, {person: 2, ratings: ratings(2)}, {person: 3, ratings: ratings(4)},
				{person: 14, ratings: ratings(3)}, {person: 15, ratings: ratings(3)}, {person: 16, ratings: ratings(4)},
				{person: 18, ratings: ratings(3)}, {person: 19, ratings: ratings(3)},
			},
		},
		{
			// Platform drops below three, so it is not listed here.
			sendDate: time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC), drivers: drivers,
			responses: []detailResponse{
				{person: 0, ratings: ratings(3)}, {person: 1, ratings: ratings(5)}, {person: 2, ratings: ratings(5)},
				{person: 7, ratings: ratings(1)},
				{person: 14, ratings: ratings(3)}, {person: 15, ratings: ratings(3)}, {person: 16, ratings: ratings(4)}, {person: 17, ratings: ratings(5)},
			},
		},
	})
	c := h.Client()
	c.LoginAs(seed.People[14].SlackUserID)

	older := c.Get("/results/" + ids[0] + "/drivers/documentation/breakdowns")
	if row := breakdownRow(t, older.Body, "Platform"); !strings.Contains(row, "66.7%") {
		t.Fatalf("older Platform score should be published: %s", row)
	}
	if row := breakdownRow(t, older.Body, "Engineering"); strings.Contains(row, "%") {
		t.Fatalf("older Engineering score should be hidden: %s", row)
	}
	res := c.Get("/results/" + ids[1] + "/drivers/documentation/breakdowns")
	row := breakdownRow(t, res.Body, "Engineering")
	if !strings.Contains(row, "50.0%") || strings.Contains(row, "ring-inset") || strings.Count(row, ">Hidden</td>") != 1 {
		t.Errorf("Engineering should show its score but hide the delta: %s", row)
	}
	if breakdownRow(t, res.Body, "Platform") != "" {
		t.Error("Platform has fewer than three Responses")
	}
}
