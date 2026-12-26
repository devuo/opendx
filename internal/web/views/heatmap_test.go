package views

import (
	"testing"

	"github.com/devuo/opendx/internal/results"
)

func TestHeatmapTableGolden(t *testing.T) {
	value, change, count := 75.0, -5.0, 12
	report := results.HeatmapReport{
		Selection: results.Selection{SnapshotID: 2, ComparisonID: 1},
		Metric:    results.HeatmapDrivers,
		Columns:   []results.HeatmapColumn{{Key: "documentation", Name: "Documentation"}, {Key: "feedback", Name: "Feedback loop"}},
		Rows: []results.HeatmapRow{
			{Key: "organization", Name: "Organization", Responses: &count, ExperienceIndex: &value,
				Cells: []results.HeatmapCell{{Value: &value, Comparison: &results.DriverComparison{Delta: &change}}, {Value: &value}}},
			{ID: 1, Key: "team:1", Name: "Engineering", Expandable: true, Responses: &count, ExperienceIndex: &value,
				Cells: []results.HeatmapCell{{Value: &value, Comparison: &results.DriverComparison{}}, {Value: &value}}},
			{ID: 2, ParentID: 1, Depth: 1, Key: "team:2", Name: "Platform",
				Cells: []results.HeatmapCell{{Comparison: &results.DriverComparison{}}, {}}},
		},
	}
	assertGolden(t, "heatmap.html", heatmapTable(report, map[int]bool{1: true}))
}
