package views

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/devuo/opendx/internal/results"
)

func chartHTML(t *testing.T, component templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	if err := component.Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestGapsAcrossSnapshotCharts(t *testing.T) {
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	p := HomePage{Admin: &HomeAdmin{}, Results: &HomeResults{}, Today: start.AddDate(0, 0, 50)}
	var outcomes []results.TrendPoint
	for i, v := range []*float64{new(30.0), new(60.0), nil, new(50.0), new(90.0), nil} {
		day := start.AddDate(0, 0, i*7)
		p.Results.Trend = append(p.Results.Trend, HomeTrendPoint{SendDate: day, ClosedOn: day.AddDate(0, 0, 5), Value: v})
		outcomes = append(outcomes, results.TrendPoint{Snapshot: results.Snapshot{SendDate: day}, Value: v})
	}
	for name, html := range map[string]string{
		"Admin":   chartHTML(t, timelineCard(p)),
		"Member":  chartHTML(t, trendChart(p.Results.Trend, 300)),
		"Outcome": chartHTML(t, TrendLine("Speed", outcomes, 100, false)),
	} {
		if !strings.Contains(html, "15 Jan 2027") || !strings.Contains(html, "5 Feb 2027") || !strings.Contains(html, "Hidden") {
			t.Errorf("%s missing dates for Hidden points", name)
		}
		path := regexp.MustCompile(`<path d="([^"]+)" fill="none" stroke="currentColor"`).FindStringSubmatch(html)
		if len(path) != 2 || strings.Count(path[1], "M") != 2 || strings.Count(path[1], "L") != 2 {
			t.Errorf("%s: expected two independent runs with two points each, got %v", name, path)
		}
	}
	line, area, dots := sparkline(p.Results.Trend, 300, 56)
	if strings.Count(line, "M") != 2 || strings.Count(line, "L") != 2 || strings.Count(area, "Z") != 2 || len(dots) != 4 {
		t.Errorf("wrong sparkline: %s %s %v", line, area, dots)
	}
}

func TestWorkflowHeatmapRangeWithoutColor(t *testing.T) {
	col := results.HeatmapColumn{Key: "build", OptimalMax: new(5.0), Unit: "min"}
	for _, tc := range []struct {
		v    *float64
		want string
	}{{new(5.0), "Inside Optimal range"}, {new(5.1), "Outside Optimal range"}, {nil, "Hidden"}} {
		html := chartHTML(t, heatmapValueCell(results.HeatmapWorkflowAverage, col, results.HeatmapCell{Value: tc.v}, true))
		if !strings.Contains(html, tc.want) || tc.v == nil && strings.Contains(html, "Optimal range") {
			t.Errorf("want %q only, got %s", tc.want, html)
		}
	}
}
