package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func heatmapRow(t *testing.T, body, key string) string {
	t.Helper()
	row := regexp.MustCompile(`<tr data-heatmap-row="` + regexp.QuoteMeta(key) + `"[^>]*>.*?</tr>`).FindString(body)
	if row == "" {
		t.Fatalf("missing Heatmap row %q", key)
	}
	return row
}

func heatmapCell(t *testing.T, row, key string) string {
	t.Helper()
	cell := regexp.MustCompile(`<td data-heatmap-column="` + regexp.QuoteMeta(key) + `"[^>]*>.*?</td>`).FindString(row)
	if cell == "" {
		t.Fatalf("missing Heatmap cell %q in %s", key, row)
	}
	return cell
}

func TestHeatmapDataTypesByTeamAndHRAttribute(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	if res := h.Client().Get("/results/heatmap"); res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("signed-out Heatmap: %d %s", res.Status, res.Header.Get("Location"))
	}
	if body := c.Get("/results").Body; !strings.Contains(body, "/heatmap") {
		t.Fatal("missing Heatmap tab")
	}

	for _, tc := range []struct {
		metric, column, otherPath, otherRow string
		otherValueIndex                     int
	}{
		{"drivers", "documentation", "/results", "Documentation", 0},
		{"votes", "documentation", "/results", "Documentation", 3},
		{"workflow-target", "ci_wait", "/results/workflows", "data-workflow=\"ci_wait\"", 3},
		{"workflow-average", "ci_wait", "/results/workflows", "data-workflow=\"ci_wait\"", 0},
	} {
		t.Run(tc.metric, func(t *testing.T) {
			path := "/results/heatmap?metric=" + tc.metric
			byTeam, byAttribute := c.Get(path), c.Get(path+"&by=hr:Level")
			for _, res := range []*apptest.Response{byTeam, byAttribute} {
				if res.Status != http.StatusOK {
					t.Fatalf("Heatmap: %d %s", res.Status, res.Body)
				}
				if got := strings.Contains(res.Body, `name="compare"`); got != (tc.metric != "votes") {
					t.Fatalf("Compare to visible = %v for %s", got, tc.metric)
				}
			}
			team := heatmapRow(t, byTeam.Body, "team:1")
			if !strings.Contains(team, `aria-expanded="false"`) ||
				!strings.Contains(byTeam.Body, "Experience Index") || !strings.Contains(byTeam.Body, "Responses") ||
				strings.Contains(byTeam.Body, `data-heatmap-row="team:2"`) {
				t.Fatal("Team view is missing counts, Experience Index, or a collapsed branch")
			}
			expanded := c.Get(path + "&expand=1")
			heatmapCell(t, heatmapRow(t, expanded.Body, "team:2"), tc.column)
			heatmapCell(t, heatmapRow(t, byAttribute.Body, "hr:Level:Mid"), tc.column)
			other := c.Get(tc.otherPath)
			var want string
			for _, row := range regexp.MustCompile(`<tr(?: [^>]*)?>.*?</tr>`).FindAllString(other.Body, -1) {
				if strings.Contains(row, tc.otherRow) {
					cells := webCellPattern.FindAllStringSubmatch(row, -1)
					if len(cells) > 0 {
						cells = cells[1:] // skip the row header
					}
					if len(cells) > tc.otherValueIndex {
						want = resultCellText(cells[tc.otherValueIndex][2])
					}
					break
				}
			}
			organization := heatmapCell(t, heatmapRow(t, byTeam.Body, "organization"), tc.column)
			if want == "" || !strings.Contains(organization, ">"+want+"<") {
				t.Fatalf("organization cell %s differs from %s value %q", organization, tc.otherPath, want)
			}
		})
	}
	for _, tc := range []struct{ metric, other, label, column, section string }{
		{"csat", "/results/csat", "Source control and code hosting", "source_control", "tr"},
		{"outcomes", "/results/summary", "Weekly time loss", "weekly_time_loss", "section"},
	} {
		t.Run(tc.metric, func(t *testing.T) {
			path := "/results/heatmap?metric=" + tc.metric
			other := c.Get(tc.other).Body
			var want string
			sections := regexp.MustCompile(`<` + tc.section + `(?: [^>]*)?>.*?</` + tc.section + `>`)
			percentage := regexp.MustCompile(`>[0-9]+\.[0-9]%<`)
			for _, section := range sections.FindAllString(other, -1) {
				if strings.Contains(section, ">"+tc.label+"<") {
					want = percentage.FindString(section)
					break
				}
			}
			if want == "" {
				t.Fatalf("no score for %s on %s", tc.label, tc.other)
			}
			for _, by := range []string{"", "&by=hr:Level"} {
				res := c.Get(path + by)
				if res.Status != http.StatusOK {
					t.Fatalf("Heatmap: %d", res.Status)
				}
				cell := heatmapCell(t, heatmapRow(t, res.Body, "organization"), tc.column)
				if !strings.Contains(cell, want) {
					t.Errorf("organization cell %s differs from %s value %q", cell, tc.other, want)
				}
				key := "team:1"
				if by != "" {
					key = "hr:Level:Mid"
				}
				heatmapCell(t, heatmapRow(t, res.Body, key), tc.column)
			}
		})
	}
}

func TestHeatmapSuppressesSmallCellsAndUsesFrozenAttributes(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	historical := resultsSnapshotOptions(t, a.Get("/results").Body, "snapshot")[0][1]
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d", res.Status)
	}
	if res := a.PostForm(csatSettings, url.Values{"csat": {"source_control"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select CSAT item: %d", res.Status)
	}
	if res := a.PostForm(attributesPath, url.Values{
		"name": {"Work setup"}, "prompt": {"How do you usually work?"}, "option": {"Hybrid", "On site"},
	}); res.Status != http.StatusSeeOther {
		t.Fatalf("create Attribute: %d", res.Status)
	}
	scheduleAndOpen(t, h, a)
	closePath := snapshotClosePath(t, a)
	id := strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close")
	path := "/results/" + id + "/heatmap"
	if res := a.Get(path); res.Status != http.StatusNotFound {
		t.Fatalf("Open Snapshot Heatmap: %d", res.Status)
	}

	for i, person := range []int{1, 2, 3, 7, 8, 9} {
		c := h.Client()
		c.LoginAs(seed.People[person].SlackUserID)
		focus, setup := "0", "1"
		if i < 2 {
			focus, setup = "5", "2"
		}
		values := url.Values{"driver:documentation": {"5"}, "driver:focus_time": {focus}, "attribute:1": {setup}}
		res := c.PostForm(surveyFormAction(t, c.Get("/survey")), values)
		if res.Status != http.StatusSeeOther {
			t.Fatalf("ratings: %d", res.Status)
		}
		survey := res.Header.Get("Location")
		vote := oneVote("documentation", fmt.Sprintf("Named Comment %d", i), "global")
		if res := c.PostForm(surveyFormAction(t, c.Get(survey)), vote); res.Status != http.StatusSeeOther {
			t.Fatalf("vote: %d", res.Status)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(survey)), url.Values{"csat:source_control": {"5"}}); res.Status != http.StatusSeeOther {
			t.Fatalf("save CSAT rating: %d %s", res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, survey, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("finish Response: %d", res.Status)
		}
	}
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d", res.Status)
	}
	for _, tc := range []struct{ query, row, column string }{
		{"?expand=1", "team:2", "focus_time"},
		{"?by=self:1", "self:1:2", "documentation"},
		// The larger value is also hidden because subtracting it from the
		// organization score would recover the two-person value.
		{"?by=self:1", "self:1:1", "documentation"},
		{"?by=self:1&metric=votes", "self:1:2", "documentation"},
		{"?by=self:1&metric=workflow-target", "self:1:2", "ci_wait"},
		{"?by=self:1&metric=workflow-average", "self:1:2", "ci_wait"},
		{"?by=self:1&metric=csat", "self:1:2", "source_control"},
		{"?by=self:1&metric=outcomes", "self:1:2", "weekly_time_loss"},
	} {
		res := a.Get(path + tc.query)
		if res.Status != http.StatusOK {
			t.Fatalf("%s: %d %s", tc.query, res.Status, res.Body)
		}
		cell := heatmapCell(t, heatmapRow(t, res.Body, tc.row), tc.column)
		if !strings.Contains(cell, ">Hidden<") || strings.Contains(res.Body, "Named Comment") {
			t.Fatalf("Heatmap disclosed a small cell or a Comment: %s", cell)
		}
	}
	votes := a.Get(path + "?metric=votes&expand=1")
	for _, row := range []string{"organization", "team:2", "team:3"} {
		cell := heatmapCell(t, heatmapRow(t, votes.Body, row), "documentation")
		if !strings.Contains(cell, ">1<") {
			t.Fatalf("expected %s Vote rank 1, got %s", row, cell)
		}
	}
	other := a.Get("/results/" + id)
	if !regexp.MustCompile(`>Documentation</a>.*?<td[^>]*>1</td>`).MatchString(other.Body) {
		t.Fatal("Drivers tab does not show the same organization Vote rank")
	}
	selfVotes := a.Get(path + "?metric=votes&by=self:1")
	if cell := heatmapCell(t, heatmapRow(t, selfVotes.Body, "self:1:1"), "documentation"); !strings.Contains(cell, ">1<") {
		t.Fatalf("expected self-reported Attribute Vote rank 1, got %s", cell)
	}
	older := a.Get("/results/" + historical + "/heatmap?by=self:1")
	if older.Status != http.StatusOK || strings.Contains(older.Body, "Work setup") || strings.Contains(older.Body, "Writes code") {
		t.Fatal("historical Heatmap offers an Attribute it never asked")
	}
}
