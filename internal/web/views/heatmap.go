package views

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/scoring"
)

var heatmapMetrics = []struct {
	metric results.HeatmapMetric
	label  string
}{
	{results.HeatmapDrivers, "Drivers"},
	{results.HeatmapVotes, "Votes rank"},
	{results.HeatmapWorkflowTarget, "Workflows (% in target)"},
	{results.HeatmapWorkflowAverage, "Workflows (average)"},
	{results.HeatmapCSAT, "CSAT"},
	{results.HeatmapOutcomes, "Outcomes"},
}

func heatmapMetricLabel(metric results.HeatmapMetric) string {
	for _, option := range heatmapMetrics {
		if option.metric == metric {
			return option.label
		}
	}
	return ""
}

func heatmapBreakdownLabel(report results.HeatmapReport) string {
	for _, option := range report.Breakdowns {
		if option.Value == report.By {
			return option.Label
		}
	}
	return "Team"
}

func visibleHeatmapRows(rows []results.HeatmapRow, expanded map[int]bool) []results.HeatmapRow {
	open := make(map[int]bool)
	var visible []results.HeatmapRow
	for _, row := range rows {
		if row.ParentID == 0 || open[row.ParentID] {
			visible = append(visible, row)
			open[row.ID] = expanded[row.ID]
		}
	}
	return visible
}

func heatmapToggleURL(report results.HeatmapReport, expanded map[int]bool, id int) string {
	query := resultsQuery(report.Selection)
	query.Set("metric", string(report.Metric))
	var open []int
	for _, row := range report.Rows {
		if row.Expandable && expanded[row.ID] != (row.ID == id) {
			open = append(open, row.ID)
		}
	}
	slices.Sort(open)
	for _, id := range open {
		query.Add("expand", strconv.Itoa(id))
	}
	return fmt.Sprintf("/results/%d/heatmap?%s", report.SnapshotID, query.Encode())
}

func heatmapDisclosure(expanded bool) string {
	if expanded {
		return "▾"
	}
	return "▸"
}

func heatmapToggleLabel(name string, expanded bool) string {
	if expanded {
		return "Collapse " + name
	}
	return "Expand " + name
}

func heatmapValue(metric results.HeatmapMetric, column results.HeatmapColumn, value float64) string {
	switch metric {
	case results.HeatmapVotes:
		if value == 0 {
			return "Unranked"
		}
		return strconv.Itoa(int(value))
	case results.HeatmapWorkflowAverage:
		return withUnit(value, column.Unit)
	default:
		return percent(value)
	}
}

func heatmapChangeUnit(metric results.HeatmapMetric, unit string) string {
	switch metric {
	case results.HeatmapDrivers:
		return ""
	case results.HeatmapWorkflowAverage:
		return unit
	default:
		return "pts"
	}
}

func heatmapRange(column results.HeatmapColumn, value float64) string {
	if scoring.InOptimalRange(value, column.OptimalMin, column.OptimalMax) {
		return "Inside Optimal range"
	}
	return "Outside Optimal range"
}

func heatmapColor(metric results.HeatmapMetric, column results.HeatmapColumn, value *float64) string {
	if value == nil {
		return "bg-slate-50 text-slate-600"
	}
	switch metric {
	case results.HeatmapVotes:
		switch *value {
		case 0:
			return "bg-slate-50 text-slate-600"
		case 1:
			return "bg-indigo-300"
		case 2, 3:
			return "bg-indigo-200"
		default:
			return "bg-indigo-100"
		}
	case results.HeatmapWorkflowAverage:
		if scoring.InOptimalRange(*value, column.OptimalMin, column.OptimalMax) {
			return "bg-emerald-100 text-emerald-950"
		}
		return "bg-amber-100 text-amber-950"
	default:
		shades := [...]string{"bg-indigo-50", "bg-indigo-100", "bg-indigo-200", "bg-indigo-300", "bg-indigo-400"}
		return shades[min(4, int(*value/20))]
	}
}
