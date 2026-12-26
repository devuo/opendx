package app_test

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/seed"
)

// Shapes of the MCP results tools, as a client decodes them.
type (
	mcpChange struct {
		Delta *float64 `json:"delta"`
	}
	mcpSelected struct {
		SnapshotID           int    `json:"snapshot_id"`
		SendDate             string `json:"send_date"`
		ComparisonSnapshotID *int   `json:"comparison_snapshot_id"`
		MinimumGroupSize     int    `json:"minimum_group_size"`
		AvailableFilters     []struct {
			Value string `json:"value"`
			Label string `json:"label"`
			Kind  string `json:"kind"`
		} `json:"available_filters"`
	}
	mcpWorkflowResults struct {
		mcpSelected
		Workflows []struct {
			Key        string     `json:"key"`
			Name       string     `json:"name"`
			Unit       string     `json:"unit"`
			Average    *float64   `json:"average"`
			InTarget   *float64   `json:"in_target"`
			Responses  *int       `json:"responses"`
			AnnualCost *float64   `json:"annualized_cost_hours"`
			Change     *mcpChange `json:"change"`
		} `json:"workflows"`
	}
	mcpCSATResults struct {
		mcpSelected
		Items []struct {
			Key          string     `json:"key"`
			Name         string     `json:"name"`
			Score        *float64   `json:"score"`
			Responses    *int       `json:"responses"`
			Change       *mcpChange `json:"change"`
			CommentCount int        `json:"comment_count"`
		} `json:"items"`
	}
	mcpOverview struct {
		mcpSelected
		ExperienceIndex *float64 `json:"experience_index"`
		Outcomes        []struct {
			Name      string     `json:"name"`
			TimeLoss  bool       `json:"time_loss"`
			Score     *float64   `json:"score"`
			Responses *int       `json:"responses"`
			Change    *mcpChange `json:"change"`
			Trend     []struct {
				SnapshotID int      `json:"snapshot_id"`
				Value      *float64 `json:"value"`
			} `json:"trend"`
		} `json:"outcomes"`
		ResponseRate struct {
			Available   bool `json:"available"`
			Hidden      bool `json:"hidden"`
			Responses   int  `json:"responses"`
			Respondents int  `json:"respondents"`
		} `json:"response_rate"`
		TopVotesHidden bool `json:"top_votes_hidden"`
		TopVotes       []struct {
			Name string `json:"name"`
			Rank int    `json:"rank"`
		} `json:"top_votes"`
	}
	mcpSplit struct {
		Shares    []float64 `json:"shares"`
		Responses int       `json:"responses"`
	}
	mcpAllocationResults struct {
		mcpSelected
		Questions []struct {
			Key             string    `json:"key"`
			Categories      []string  `json:"categories"`
			Split           *mcpSplit `json:"split"`
			ComparisonAsked bool      `json:"comparison_asked"`
			Comparison      *mcpSplit `json:"comparison"`
			Teams           []struct {
				Team string `json:"team"`
				mcpSplit
			} `json:"teams"`
		} `json:"questions"`
	}
	mcpHeatmap struct {
		mcpSelected
		Metric     string `json:"metric"`
		Breakdowns []struct {
			Value string `json:"value"`
		} `json:"breakdowns"`
		Columns []struct {
			Key        string   `json:"key"`
			Unit       string   `json:"unit"`
			OptimalMin *float64 `json:"optimal_min"`
			OptimalMax *float64 `json:"optimal_max"`
		} `json:"columns"`
		Rows []struct {
			Key             string   `json:"key"`
			TeamID          int      `json:"team_id"`
			Responses       *int     `json:"responses"`
			ExperienceIndex *float64 `json:"experience_index"`
			Cells           []struct {
				Column string     `json:"column"`
				Value  *float64   `json:"value"`
				Change *mcpChange `json:"change"`
			} `json:"cells"`
		} `json:"rows"`
	}
	mcpComment struct {
		Question string `json:"question"`
		Kind     string `json:"kind"`
		Author   string `json:"author"`
		Text     string `json:"text"`
	}
	mcpComments struct {
		SnapshotID int          `json:"snapshot_id"`
		Comments   []mcpComment `json:"comments"`
	}
)

// webPercent formats a percentage as the web app does, or "Hidden".
func webPercent(v *float64) string {
	if v == nil {
		return "Hidden"
	}
	return fmt.Sprintf("%.1f%%", *v)
}

// webRounded formats a Workflow aggregate as the web app does.
func webRounded(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	s = strings.TrimSuffix(s, ".0")
	if s == "-0" {
		s = "0"
	}
	return s
}

func webCount(n *int) string {
	if n == nil {
		return "Hidden"
	}
	return strconv.Itoa(*n)
}

// webChange formats a change as the web app does, with the given suffix.
func webChange(c *mcpChange, suffix string) string {
	switch {
	case c == nil:
		return "N/A"
	case c.Delta == nil:
		return "Hidden"
	}
	precision, scale := 1, 10.0
	if suffix == "pts" {
		precision, scale = 0, 1
	}
	d := math.Round(*c.Delta*scale) / scale
	arrow, value := "→", "0"
	if d > 0 {
		arrow, value = "↑", fmt.Sprintf("%+.*f", precision, d)
	} else if d < 0 {
		arrow, value = "↓", fmt.Sprintf("−%.*f", precision, -d)
	}
	return strings.TrimSpace(arrow + " " + value + " " + suffix)
}

var changeScreenReaderSpan = regexp.MustCompile(`<span class="sr-only">[^<]* since the comparison Snapshot</span>`)

func resultCellText(s string) string {
	return cellText(changeScreenReaderSpan.ReplaceAllString(s, ""))
}

func webIndex(n *float64) string {
	if n == nil {
		return "Hidden"
	}
	return fmt.Sprintf("%.0f", *n)
}

var (
	webRowPattern  = regexp.MustCompile(`(?s)<tr( [^>]*)?>(.*?)</tr>`)
	webCellPattern = regexp.MustCompile(`(?s)<(th|td)[^>]*>(.*?)</(?:th|td)>`)
	webLinkPattern = regexp.MustCompile(`(?s)<a [^>]*>(.*?)</a>`)
)

// webTableRows reads the table rows in body as text cells, keyed by the
// row's header cell. Rows without one are skipped.
func webTableRows(body string) map[string][]string {
	rows := make(map[string][]string)
	for _, row := range webRowPattern.FindAllStringSubmatch(body, -1) {
		cells := webCellPattern.FindAllStringSubmatch(row[2], -1)
		if len(cells) < 2 || cells[0][1] != "th" {
			continue
		}
		var texts []string
		for _, c := range cells[1:] {
			texts = append(texts, resultCellText(c[2]))
		}
		key := cellText(cells[0][2])
		if a := webLinkPattern.FindStringSubmatch(cells[0][2]); a != nil {
			key = cellText(a[1])
		}
		rows[key] = texts
	}
	return rows
}

func resultsQuery(snapshotID int, filter string) string {
	q := url.Values{"snapshot": {strconv.Itoa(snapshotID)}}
	if filter != "" {
		q.Set("filter", filter)
	}
	return "?" + q.Encode()
}

// TestMCPResultsToolsMatchTheWebApp compares every results tool with the web
// tab showing the same Snapshot and filter, over the seeded history, including
// Team filters small enough to be hidden by the Minimum group size.
func TestMCPResultsToolsMatchTheWebApp(t *testing.T) {
	h := apptest.New(t)
	viewer := activePerson(t, false)
	s := connectMCP(t, h, viewer)
	browser := h.Client()
	browser.LoginAs(viewer.SlackUserID)

	var listed mcpSnapshots
	callTool(t, s, "list_snapshots", nil, &listed)
	if len(listed.Snapshots) == 0 {
		t.Fatal("no seeded Snapshots")
	}
	type selection struct {
		snapshot int
		filter   string
	}
	var selections []selection
	for _, sn := range listed.Snapshots {
		selections = append(selections, selection{sn.ID, ""})
	}
	var latest mcpOverview
	callTool(t, s, "get_overview", nil, &latest)
	if latest.SnapshotID != listed.Snapshots[0].ID || latest.MinimumGroupSize != 3 {
		t.Fatalf("get_overview without snapshot_id = Snapshot %d (minimum %d), want the latest, %d", latest.SnapshotID, latest.MinimumGroupSize, listed.Snapshots[0].ID)
	}
	webFilters := regexp.MustCompile(`<option value="([^"]+)"`).FindAllStringSubmatch(browser.Get("/results/summary").Body, -1)
	for _, f := range latest.AvailableFilters {
		if !slices.ContainsFunc(webFilters, func(m []string) bool { return html.UnescapeString(m[1]) == f.Value }) {
			t.Errorf("MCP filter %q isn't offered on the web", f.Value)
		}
		selections = append(selections, selection{latest.SnapshotID, f.Value})
	}

	shown, hidden := 0, 0
	tally := func(text string) {
		if text == "Hidden" {
			hidden++
		} else {
			shown++
		}
	}
	for _, sel := range selections {
		args := map[string]any{"snapshot_id": sel.snapshot}
		if sel.filter != "" {
			args["filter"] = sel.filter
		}
		name := fmt.Sprintf("Snapshot %d filter %q", sel.snapshot, sel.filter)
		query := resultsQuery(sel.snapshot, sel.filter)

		var workflows mcpWorkflowResults
		callTool(t, s, "get_workflow_results", args, &workflows)
		rows := webTableRows(browser.Get("/results/workflows" + query).Body)
		for _, w := range workflows.Workflows {
			web, ok := rows[w.Name]
			if !ok || len(web) != 6 {
				t.Errorf("%s: Workflow %s isn't in the web table: %v", name, w.Name, web)
				continue
			}
			want := []string{"Hidden", webChange(w.Change, w.Unit), web[2], "Hidden", web[4], "Hidden"}
			if w.Average != nil {
				want[0], want[3], want[5] = webRounded(*w.Average)+" "+w.Unit, webPercent(w.InTarget), webCount(w.Responses)
			}
			if w.AnnualCost != nil {
				want[4] = webRounded(*w.AnnualCost) + " hours/year"
			}
			if !slices.Equal(web, want) {
				t.Errorf("%s: Workflow %s: MCP %v, web %v", name, w.Name, want, web)
			}
			tally(want[0])
		}

		var csat mcpCSATResults
		callTool(t, s, "get_csat_results", args, &csat)
		rows = webTableRows(browser.Get("/results/csat" + query).Body)
		for _, item := range csat.Items {
			web := rows[item.Name]
			if len(web) > 0 {
				// The header cell also holds the description.
				web = web[:min(len(web), 4)]
			}
			want := []string{webPercent(item.Score), webChange(item.Change, "pts"), webCount(item.Responses), strconv.Itoa(item.CommentCount)}
			if !slices.Equal(web, want) {
				t.Errorf("%s: CSAT item %s: MCP %v, web %v", name, item.Name, want, web)
			}
			tally(want[0])
		}

		var overview mcpOverview
		callTool(t, s, "get_overview", args, &overview)
		page := browser.Get("/results/summary" + query).Body
		for _, o := range overview.Outcomes {
			card := regexp.MustCompile(`(?s)<section[^>]*>\s*<h2[^>]*>` + regexp.QuoteMeta(o.Name) + `</h2>(.*?)</section>`).FindStringSubmatch(page)
			if card == nil {
				t.Errorf("%s: Outcome %s isn't on the web", name, o.Name)
				continue
			}
			headline, _, _ := strings.Cut(card[1], "<svg")
			text := resultCellText(headline)
			want := webPercent(o.Score)
			if o.Score != nil {
				want += fmt.Sprintf(" %s, from %d Responses", map[bool]string{true: "Mean share of the week lost", false: "Favorable"}[o.TimeLoss], *o.Responses)
			}
			want += " Change: " + webChange(o.Change, "pts")
			if !strings.HasPrefix(text, want) {
				t.Errorf("%s: Outcome %s: MCP %q, web %q", name, o.Name, want, text)
			}
			var trend []string
			for _, p := range o.Trend {
				trend = append(trend, webPercent(p.Value))
			}
			if label := fmt.Sprintf(`aria-label="%s"`, html.EscapeString(o.Name+" trend: "+strings.Join(trend, ", "))); len(trend) > 0 && !strings.Contains(page, label) {
				t.Errorf("%s: Outcome %s trend %v isn't the web's", name, o.Name, trend)
			}
			tally(webPercent(o.Score))
		}
		if overview.ExperienceIndex != nil && !strings.Contains(page, webIndex(overview.ExperienceIndex)) {
			t.Errorf("%s: Experience Index %s isn't on the web", name, webIndex(overview.ExperienceIndex))
		}
		if r := overview.ResponseRate; r.Available && !r.Hidden && !strings.Contains(page, fmt.Sprintf("%d of %d Respondents", r.Responses, r.Respondents)) {
			t.Errorf("%s: Participation %+v isn't the web's", name, r)
		}

		var allocation mcpAllocationResults
		callTool(t, s, "get_allocation_results", args, &allocation)
		page = browser.Get("/results/allocation" + query).Body
		for _, q := range allocation.Questions {
			for i, category := range q.Categories {
				want := []string{"Hidden", "N/A"}
				if q.Split != nil {
					want[0] = webPercent(&q.Split.Shares[i])
				}
				if allocation.ComparisonSnapshotID != nil && q.ComparisonAsked {
					want[1] = "Hidden"
					if q.Comparison != nil {
						want[1] = webPercent(&q.Comparison.Shares[i])
					}
				}
				if web := allocationRow(t, page, q.Key, "split", category); !slices.Equal(web, want) {
					t.Errorf("%s: Allocation %s %s: MCP %v, web %v", name, q.Key, category, want, web)
				}
				tally(want[0])
			}
			for _, team := range q.Teams {
				want := []string{strconv.Itoa(team.Responses)}
				for _, share := range team.Shares {
					want = append(want, webPercent(&share))
				}
				if web := allocationRow(t, page, q.Key, "teams", team.Team); !slices.Equal(web, want) {
					t.Errorf("%s: Allocation %s Team %s: MCP %v, web %v", name, q.Key, team.Team, want, web)
				}
			}
		}
	}
	if shown == 0 || hidden == 0 {
		t.Errorf("compared %d shown and %d hidden values; want both", shown, hidden)
	}
}

func TestMCPHeatmapMatchesTheWebApp(t *testing.T) {
	h := apptest.New(t)
	viewer := activePerson(t, false)
	s := connectMCP(t, h, viewer)
	browser := h.Client()
	browser.LoginAs(viewer.SlackUserID)

	hidden := false
	for _, metric := range []string{"drivers", "votes", "workflow-target", "workflow-average", "csat", "outcomes"} {
		var heatmap mcpHeatmap
		callTool(t, s, "get_heatmap", map[string]any{"metric": metric}, &heatmap)
		if heatmap.Metric != metric || len(heatmap.Rows) < 2 || len(heatmap.Columns) == 0 {
			t.Fatalf("%s Heatmap = %+v", metric, heatmap)
		}
		bys := []string{""}
		if len(heatmap.Breakdowns) > 0 {
			bys = append(bys, heatmap.Breakdowns[0].Value)
		}
		for _, by := range bys {
			if by != "" {
				callTool(t, s, "get_heatmap", map[string]any{"metric": metric, "by": by}, &heatmap)
			}
			q := url.Values{"metric": {metric}}
			if by != "" {
				q.Set("by", by)
			}
			for _, row := range heatmap.Rows {
				if row.TeamID != 0 {
					q.Add("expand", strconv.Itoa(row.TeamID))
				}
			}
			page := browser.Get("/results/heatmap?" + q.Encode()).Body
			for _, row := range heatmap.Rows {
				web := heatmapRow(t, page, row.Key)
				if by == "" {
					cells := webCellPattern.FindAllStringSubmatch(web, 4)
					if got := []string{cellText(cells[1][2]), cellText(cells[2][2])}; !slices.Equal(got, []string{webCount(row.Responses), webIndex(row.ExperienceIndex)}) {
						t.Errorf("%s row %s: MCP Responses %s, Experience Index %s; web %v", metric, row.Key, webCount(row.Responses), webIndex(row.ExperienceIndex), got)
					}
				}
				for i, cell := range row.Cells {
					want := "Hidden"
					if cell.Value != nil {
						suffix := "pts"
						if metric == "drivers" {
							suffix = ""
						}
						if metric == "workflow-average" {
							suffix = heatmap.Columns[i].Unit
						}
						compared := ""
						if heatmap.ComparisonSnapshotID != nil && metric != "votes" {
							compared = " " + webChange(cell.Change, suffix)
						}
						switch metric {
						case "votes":
							want = strconv.Itoa(int(*cell.Value))
							if *cell.Value == 0 {
								want = "Unranked"
							}
						case "workflow-average":
							col := heatmap.Columns[i]
							want = webRounded(*cell.Value) + " " + col.Unit
							if (col.OptimalMin != nil && *cell.Value < *col.OptimalMin) || (col.OptimalMax != nil && *cell.Value > *col.OptimalMax) {
								want += " Outside Optimal range"
							} else {
								want += " Inside Optimal range"
							}
						default:
							want = webPercent(cell.Value)
						}
						want += compared
					} else {
						hidden = true
					}
					if got := resultCellText(heatmapCell(t, web, cell.Column)); got != want {
						t.Errorf("%s by %q row %s column %s: MCP %q, web %q", metric, by, row.Key, cell.Column, want, got)
					}
				}
			}
		}
	}
	if !hidden {
		t.Error("no Heatmap cell was hidden, so suppression wasn't compared")
	}
	if res := callTool(t, s, "get_heatmap", map[string]any{"metric": "salaries"}, nil); !res.IsError {
		t.Error("get_heatmap accepted an unknown metric")
	}
}

// TestMCPCommentsRespectVisibility reads the same Comments as the web app's
// Driver and CSAT pages, and Limited Comments only reach the author's Team
// and its parent Team.
func TestMCPCommentsRespectVisibility(t *testing.T) {
	h, ids := driverDetailFixture(t)
	latest, _ := strconv.Atoi(ids[2])

	design := connectMCP(t, h, seed.People[14])
	var got mcpComments
	callTool(t, design, "get_comments", map[string]any{"snapshot_id": latest, "key": "documentation"}, &got)
	var texts []string
	for _, c := range got.Comments {
		texts = append(texts, c.Text)
		if c.Kind != "driver" || c.Question != "Documentation" || c.Author == "" {
			t.Errorf("Comment %+v isn't a named Documentation Vote Comment", c)
		}
	}
	slices.Sort(texts)
	if !slices.Equal(texts, []string{"Platform docs are great", "Search is slow"}) {
		t.Errorf("Design sees Documentation Comments %v, want the two Global ones", texts)
	}
	web := h.Client()
	web.LoginAs(seed.People[14].SlackUserID)
	page := web.Get("/results/" + ids[2] + "/drivers/documentation/comments").Body
	for _, c := range got.Comments {
		if !strings.Contains(page, html.EscapeString(c.Text)) || !strings.Contains(page, html.EscapeString(c.Author)) {
			t.Errorf("Comment %+v isn't on the web page", c)
		}
	}

	callTool(t, design, "get_comments", map[string]any{"snapshot_id": latest}, &got)
	if len(got.Comments) != 6 || slices.ContainsFunc(got.Comments, func(c mcpComment) bool { return c.Text == "Product docs are thin" }) {
		t.Errorf("Design sees %+v, want every Global Comment and not the Limited one", got.Comments)
	}

	product := connectMCP(t, h, seed.People[8])
	callTool(t, product, "get_comments", map[string]any{"snapshot_id": latest, "key": "documentation"}, &got)
	if !slices.ContainsFunc(got.Comments, func(c mcpComment) bool { return c.Text == "Product docs are thin" }) {
		t.Errorf("the author's Team can't see the Limited Comment: %+v", got.Comments)
	}
	var detail struct {
		Comments []mcpComment `json:"comments"`
		Trend    []struct {
			SnapshotID   int      `json:"snapshot_id"`
			Asked        bool     `json:"asked"`
			Value        *float64 `json:"value"`
			Distribution *struct {
				Bad, Good, Average float64
				SoSo               float64 `json:"so_so"`
			}
		} `json:"trend"`
	}
	callTool(t, design, "get_driver_detail", map[string]any{"key": "documentation"}, &detail)
	if slices.ContainsFunc(detail.Comments, func(c mcpComment) bool { return c.Text == "Product docs are thin" }) {
		t.Error("get_driver_detail shows a Limited Comment outside the author's Team")
	}
	// The trend follows question identity: the middle Snapshot asked a
	// replacement with the same name.
	if len(detail.Trend) != 3 || !detail.Trend[0].Asked || detail.Trend[1].Asked || !detail.Trend[2].Asked {
		t.Errorf("Documentation trend = %+v, want asked, not asked, asked", detail.Trend)
	}
	overview := web.Get("/results/" + ids[2] + "/drivers/documentation").Body
	for _, p := range detail.Trend {
		if !p.Asked {
			if p.Distribution != nil {
				t.Error("trend has a distribution when the Driver was not asked")
			}
			continue
		}
		d := p.Distribution
		if d == nil || p.Value == nil || *p.Value != d.Good ||
			!strings.Contains(overview, fmt.Sprintf("average %.1f", d.Average)) ||
			!strings.Contains(overview, fmt.Sprintf("Bad %.1f%%, So-so %.1f%%, Good %.1f%%", d.Bad, d.SoSo, d.Good)) {
			t.Errorf("Driver trend distribution differs from the web view: %+v", d)
		}
	}
}

func TestMCPCSATCommentsRespectVisibility(t *testing.T) {
	h, ids := csatFixture(t)
	latest, _ := strconv.Atoi(ids[len(ids)-1])
	for _, viewer := range []struct {
		index   int
		limited bool
	}{{0, true}, {2, true}, {7, false}, {14, false}} {
		p := seed.People[viewer.index]
		s := connectMCP(t, h, p)
		var got mcpComments
		callTool(t, s, "get_comments", map[string]any{"snapshot_id": latest}, &got)
		want := []string{"Dashboards are useful", "Fast builds"}
		if viewer.limited {
			want = append(want, "Pipelines are flaky on Fridays")
		}
		var texts []string
		for _, c := range got.Comments {
			if c.Kind != "csat" || c.Author == "" {
				t.Errorf("viewer %d: Comment %+v isn't a named CSAT Comment", viewer.index, c)
			}
			texts = append(texts, c.Text)
		}
		slices.Sort(texts)
		slices.Sort(want)
		if !slices.Equal(texts, want) {
			t.Errorf("viewer %d: MCP Comments %v, want %v", viewer.index, texts, want)
		}

		var detail struct {
			Comments []mcpComment `json:"comments"`
		}
		callTool(t, s, "get_csat_detail", map[string]any{"snapshot_id": latest, "key": "ci_cd"}, &detail)
		web := h.Client()
		web.LoginAs(p.SlackUserID)
		page := web.Get("/results/" + ids[len(ids)-1] + "/csat/ci_cd/comments").Body
		for _, text := range []string{"Fast builds", "Pipelines are flaky on Fridays"} {
			onWeb := strings.Contains(page, text)
			inMCP := slices.ContainsFunc(detail.Comments, func(c mcpComment) bool { return c.Text == text })
			if onWeb != inMCP {
				t.Errorf("viewer %d: %q on the web %v, in get_csat_detail %v", viewer.index, text, onWeb, inMCP)
			}
		}
	}
}

func TestMCPAttritionMatchesTheWebApp(t *testing.T) {
	h := apptest.New(t)
	viewer := activePerson(t, false)
	s := connectMCP(t, h, viewer)
	var got struct {
		Months   int      `json:"months"`
		Grouping string   `json:"grouping"`
		Periods  []string `json:"periods"`
		Teams    []struct {
			Team   string `json:"team"`
			Counts []int  `json:"counts"`
		} `json:"teams"`
	}
	// A Person in a Team leaves.
	deactivateInSlack(t, h, seed.People[5])
	browser := h.Client()
	browser.LoginAs(viewer.SlackUserID)
	for _, tc := range []struct {
		args  map[string]any
		query string
	}{{nil, ""}, {map[string]any{"months": 12, "grouping": "quarterly"}, "?months=12&grouping=quarterly"}} {
		callTool(t, s, "get_attrition", tc.args, &got)
		rows := webTableRows(browser.Get("/organization/attrition" + tc.query).Body)
		if len(got.Periods) == 0 || !slices.Equal(rows["Team"], got.Periods) {
			t.Errorf("%v: MCP periods %v, web %v", tc.args, got.Periods, rows["Team"])
		}
		for _, team := range got.Teams {
			var want []string
			for _, n := range team.Counts {
				want = append(want, strconv.Itoa(n))
			}
			if !slices.Equal(rows[team.Team], want) {
				t.Errorf("%v: Team %s: MCP %v, web %v", tc.args, team.Team, want, rows[team.Team])
			}
		}
	}
	if len(got.Teams) == 0 {
		t.Error("no Attrition was compared")
	}
	if res := callTool(t, s, "get_attrition", map[string]any{"months": 5}, nil); !res.IsError {
		t.Error("get_attrition accepted 5 months")
	}
}

func TestMCPCommentsFilterByDriverKeyWithDuplicateNames(t *testing.T) {
	h := apptest.New(t)
	other := focusDriver
	other.Name = documentationDriver.Name
	ids := publishWorkflowHistory(t, h, []workflowSnapshot{{
		sendDate:  time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		questions: []schema.SnapshotQuestion{documentationDriver, other},
		responses: []workflowResponse{
			{person: 1, votes: map[string]schema.DriverVote{documentationDriver.Key: global("Documentation Comment")}},
			{person: 2, votes: map[string]schema.DriverVote{other.Key: global("Focus time Comment")}},
		},
	}})
	id, _ := strconv.Atoi(ids[0])
	s := connectMCP(t, h, seed.People[14])
	for key, want := range map[string]string{documentationDriver.Key: "Documentation Comment", other.Key: "Focus time Comment"} {
		var got mcpComments
		mustCall(t, s, "get_comments", map[string]any{"snapshot_id": id, "key": key}, &got)
		if len(got.Comments) != 1 || got.Comments[0].Text != want {
			t.Errorf("Comments for %s = %+v, want only %q", key, got.Comments, want)
		}
	}
}

func TestMCPWorkflowDetailMatchesTheWebApp(t *testing.T) {
	h, ids := workflowResultsFixture(t)
	id, _ := strconv.Atoi(ids[2])
	for _, viewer := range []struct {
		index   int
		limited bool
	}{{14, false}, {8, true}} {
		p := seed.People[viewer.index]
		s := connectMCP(t, h, p)
		web := h.Client()
		web.LoginAs(p.SlackUserID)
		base := "/results/" + ids[2] + "/workflows/"
		var detail struct {
			Average      *float64
			InTarget     *float64 `json:"in_target"`
			Responses    *int
			Distribution []struct {
				Label   string
				Percent float64
			}
			RelatedDrivers []struct{ Key string } `json:"related_drivers"`
			Comments       []mcpComment
		}
		mustCall(t, s, "get_workflow_detail", map[string]any{"snapshot_id": id, "key": "ci_wait"}, &detail)
		overview := web.Get(base + "ci_wait")
		if detail.Average == nil || *detail.Average != 3.5 || !strings.Contains(overview.Body, "3.5 hours/week") ||
			webPercent(detail.InTarget) != "33.3%" || !strings.Contains(overview.Body, webPercent(detail.InTarget)) || len(detail.Distribution) == 0 {
			t.Errorf("CI Wait overview differs from MCP: %+v", detail)
		}
		for _, option := range detail.Distribution {
			if !strings.Contains(overview.Body, fmt.Sprintf("%s: %.1f%%", option.Label, option.Percent)) {
				t.Errorf("Workflow option missing on web: %+v", option)
			}
		}
		if len(detail.RelatedDrivers) != 1 || detail.RelatedDrivers[0].Key != "documentation" ||
			!strings.Contains(web.Get(base+"ci_wait/drivers").Body, "/drivers/documentation") {
			t.Errorf("related Drivers: %+v", detail.RelatedDrivers)
		}
		page := web.Get(base + "ci_wait/comments").Body
		for comment, want := range map[string]bool{"CI is slow to find docs for": true, "Builds break without docs": viewer.limited, "Too many meetings": false} {
			present := slices.ContainsFunc(detail.Comments, func(c mcpComment) bool { return c.Text == comment })
			if present != want || strings.Contains(page, comment) != want {
				t.Errorf("Person %s: Comment %q visibility differs, want %t", p.Name, comment, want)
			}
		}
		var driver struct {
			Workflows []struct {
				Key, Unit  string
				OptimalMax *float64 `json:"optimal_max"`
				InTarget   *float64 `json:"in_target"`
				Score      *float64
			} `json:"related_workflows"`
		}
		mustCall(t, s, "get_driver_detail", map[string]any{"snapshot_id": id, "key": "documentation"}, &driver)
		page = web.Get("/results/" + ids[2] + "/drivers/documentation/workflows").Body
		if len(driver.Workflows) != 1 {
			t.Errorf("Driver related Workflows = %+v", driver.Workflows)
		} else if w := driver.Workflows[0]; w.Key != "ci_wait" || w.Score == nil || *w.Score != 3.5 ||
			w.OptimalMax == nil || *w.OptimalMax != 2 || !strings.Contains(page, "2 "+w.Unit+" or less") ||
			webPercent(w.InTarget) != "33.3%" || !strings.Contains(page, webPercent(w.InTarget)) {
			t.Errorf("Driver related Workflow differs from the web view: %+v", w)
		}
		mustCall(t, s, "get_workflow_detail", map[string]any{"snapshot_id": id, "key": "flaky_reruns"}, &detail)
		if detail.Average != nil || detail.InTarget != nil || detail.Responses != nil || detail.Distribution != nil ||
			!strings.Contains(web.Get(base+"flaky_reruns").Body, "Hidden") {
			t.Errorf("suppressed Workflow overview differs from MCP: %+v", detail)
		}
	}
}
