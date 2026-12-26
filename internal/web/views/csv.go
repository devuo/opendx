package views

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/results"
)

// CSVTable is a results table as CSV records, header first. Values are the
// numbers the page shows, without their unit, which moves to the header (or
// a Unit column). Cells the page hides stay "Hidden".
type CSVTable struct {
	Name    string // the file name, without extension
	Records [][]string
}

// csvPath adds format=csv to a results path and its query.
func csvPath(path string, query url.Values) string {
	query.Set("format", "csv")
	return path + "?" + query.Encode()
}

func csvFileName(table string, sel results.Selection) string {
	for _, snapshot := range sel.Snapshots {
		if snapshot.ID == sel.SnapshotID {
			return "opendx-" + table + "-" + snapshot.SendDate.UTC().Format(time.DateOnly)
		}
	}
	return "opendx-" + table
}

// csvText guards free text against being read as a spreadsheet formula.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func csvPercent(v float64) string { return fmt.Sprintf("%.1f", v) }

func csvChange(c *results.DriverComparison, unit string) string {
	switch {
	case c == nil:
		return "N/A"
	case c.Delta == nil:
		return "Hidden"
	}
	value, decimals := roundedChange(*c.Delta, unit)
	if value == 0 {
		return "0"
	}
	return strconv.FormatFloat(value, 'f', decimals, 64)
}

func csvCount(n int) string { return strconv.Itoa(n) }

// DriversCSVPath is the CSV download of the Drivers table, in the same order.
func DriversCSVPath(report results.DriversReport, sort, direction string) string {
	query := resultsQuery(report.Selection)
	query.Set("sort", sort)
	query.Set("direction", direction)
	return csvPath(fmt.Sprintf("/results/%d", report.SnapshotID), query)
}

func DriversCSV(report results.DriversReport) CSVTable {
	records := [][]string{{"Driver", "Driver score (%)", "Responses", "Score change (points)", "Vote rank", "Comments", "Survey item"}}
	for _, d := range report.Drivers {
		score, responses := "Hidden", "Hidden"
		if d.Score != nil {
			score, responses = csvPercent(d.Score.Value), csvCount(d.Score.SampleSize)
		}
		rank, comments := "Hidden", "Hidden"
		if d.Votes != nil {
			rank, comments = "Unranked", csvCount(d.Votes.CommentCount)
			if d.Votes.Rank > 0 {
				rank = csvCount(d.Votes.Rank)
			}
		}
		records = append(records, []string{
			csvText(d.Name), score, responses, csvChange(d.Comparison, ""), rank, comments, csvText(d.SurveyItem),
		})
	}
	return CSVTable{Name: csvFileName("drivers", report.Selection), Records: records}
}

func WorkflowsCSVPath(report results.WorkflowsReport) string {
	return csvPath(fmt.Sprintf("/results/%d/workflows", report.SnapshotID), resultsQuery(report.Selection))
}

func WorkflowsCSV(report results.WorkflowsReport) CSVTable {
	records := [][]string{{"Workflow", "Average", "Change", "Optimal range", "% in target", "Annualized cost (hours/year)", "Responses", "Unit", "Survey item"}}
	for _, w := range report.Workflows {
		average, inTarget, cost, responses := "Hidden", "Hidden", "Hidden", "Hidden"
		if w.Score != nil {
			average, inTarget, responses = rounded(w.Score.Average), csvPercent(w.Score.InTarget), csvCount(w.Score.SampleSize)
			if w.TimeLoss {
				cost = rounded(*w.Score.AnnualizedCost)
			}
		}
		if !w.TimeLoss {
			cost = ""
		}
		records = append(records, []string{
			csvText(w.Name), average, csvChange(w.Comparison, w.Unit), csvText(optimalRange(w.OptimalMin, w.OptimalMax, w.Unit)),
			inTarget, cost, responses, csvText(w.Unit), csvText(w.SurveyItem),
		})
	}
	return CSVTable{Name: csvFileName("workflows", report.Selection), Records: records}
}

func CSATCSVPath(report results.CSATReport) string {
	return csvPath(fmt.Sprintf("/results/%d/csat", report.SnapshotID), resultsQuery(report.Selection))
}

func CSATCSV(report results.CSATReport) CSVTable {
	records := [][]string{{"CSAT item", "CSAT score (%)", "Score change (pts)", "Applicable ratings", "Comments", "Description"}}
	for _, item := range report.Items {
		score, ratings := "Hidden", "Hidden"
		if item.Score != nil {
			score, ratings = csvPercent(item.Score.Value), csvCount(item.Score.SampleSize)
		}
		records = append(records, []string{
			csvText(item.Name), score, csvChange(item.Comparison, "pts"), ratings, csvCount(item.CommentCount), csvText(item.Description),
		})
	}
	return CSVTable{Name: csvFileName("csat", report.Selection), Records: records}
}

// Allocation questions have two tables each: the overall split and the
// split by Team.
const (
	AllocationSplitTable = "split"
	AllocationTeamsTable = "teams"
)

func AllocationCSVPath(sel results.Selection, question, table string) string {
	query := resultsQuery(sel)
	query.Set("question", question)
	query.Set("table", table)
	return csvPath(fmt.Sprintf("/results/%d/allocation", sel.SnapshotID), query)
}

// AllocationCSV returns one Allocation table, or false if the question or
// table doesn't exist.
func AllocationCSV(report results.AllocationReport, key, table string) (CSVTable, bool) {
	for _, question := range report.Questions {
		if question.Key != key {
			continue
		}
		var records [][]string
		switch table {
		case AllocationSplitTable:
			comparison := "Comparison"
			if report.ComparisonID != 0 {
				comparison = snapshotLabel(report.Selection, report.ComparisonID)
			}
			records = append(records, []string{"Category", snapshotLabel(report.Selection, report.SnapshotID) + " (%)", comparison + " (%)"})
			for i, category := range question.Categories {
				records = append(records, []string{
					csvText(category),
					strings.TrimSuffix(splitShare(question.Split, i), "%"),
					strings.TrimSuffix(comparisonShare(report.Selection, question, i), "%"),
				})
			}
		case AllocationTeamsTable:
			header := []string{"Team", "Responses"}
			for _, category := range question.Categories {
				header = append(header, csvText(category)+" (%)")
			}
			records = append(records, header)
			for _, team := range question.Teams {
				record := []string{csvText(team.Team), csvCount(team.SampleSize)}
				for _, share := range team.Shares {
					record = append(record, csvPercent(share))
				}
				records = append(records, record)
			}
		default:
			return CSVTable{}, false
		}
		name := csvFileName("allocation-"+question.Key+"-"+table, report.Selection)
		return CSVTable{Name: name, Records: records}, true
	}
	return CSVTable{}, false
}

func HeatmapCSVPath(report results.HeatmapReport) string {
	query := resultsQuery(report.Selection)
	query.Del("filter")
	query.Set("metric", string(report.Metric))
	if report.By != "" {
		query.Set("by", report.By)
	}
	return csvPath(fmt.Sprintf("/results/%d/heatmap", report.SnapshotID), query)
}

// HeatmapCSV lists every row, including Teams collapsed on the page.
func HeatmapCSV(report results.HeatmapReport) CSVTable {
	compare := report.ComparisonID != 0
	header := []string{csvText(heatmapBreakdownLabel(report))}
	if report.By == "" {
		header = append(header, "Responses", "Experience Index")
	}
	for _, column := range report.Columns {
		name := csvText(column.Name)
		switch report.Metric {
		case results.HeatmapVotes:
			header = append(header, name+" (rank)")
		case results.HeatmapWorkflowAverage:
			header = append(header, name+" ("+column.Unit+")")
			if compare {
				header = append(header, name+" change ("+column.Unit+")")
			}
		default:
			header = append(header, name+" (%)")
			if compare {
				unit := "pts"
				if report.Metric == results.HeatmapDrivers {
					unit = "points"
				}
				header = append(header, name+" change ("+unit+")")
			}
		}
	}
	records := [][]string{header}
	for _, row := range report.Rows {
		record := []string{csvText(row.Name)}
		if report.By == "" {
			responses, index := "Hidden", "Hidden"
			if row.Responses != nil {
				responses = csvCount(*row.Responses)
			}
			if row.ExperienceIndex != nil {
				index = indexValue(row.ExperienceIndex)
			}
			record = append(record, responses, index)
		}
		for i, cell := range row.Cells {
			value, change := "Hidden", ""
			if cell.Value != nil {
				switch report.Metric {
				case results.HeatmapVotes:
					value = heatmapValue(report.Metric, report.Columns[i], *cell.Value)
				case results.HeatmapWorkflowAverage:
					value = rounded(*cell.Value)
				default:
					value = csvPercent(*cell.Value)
				}
				change = csvChange(cell.Comparison, heatmapChangeUnit(report.Metric, report.Columns[i].Unit))
			}
			record = append(record, value)
			if compare {
				record = append(record, change)
			}
		}
		records = append(records, record)
	}
	return CSVTable{Name: csvFileName("heatmap-"+string(report.Metric), report.Selection), Records: records}
}

func detailCSVName(kind, key string, snapshot results.Snapshot) string {
	return "opendx-" + kind + "-" + key + "-breakdowns-" + snapshot.SendDate.UTC().Format(time.DateOnly)
}

func breakdownChangeHeader(baseline *results.Snapshot, unit string) string {
	if baseline == nil {
		return "Score change (" + unit + ")"
	}
	return "Change since " + ShortDate(baseline.SendDate) + " (" + unit + ")"
}

func DriverBreakdownsCSV(d results.DriverDetail) CSVTable {
	records := [][]string{{"Team", "Driver score (%)", breakdownChangeHeader(d.BreakdownBaseline, "points"), "Votes", "Applicable ratings"}}
	for _, row := range d.Breakdowns {
		score, ratings, votes := "Hidden", "Hidden", "Hidden"
		if row.Score != nil {
			score, ratings = csvPercent(row.Score.Value), csvCount(row.Score.SampleSize)
		}
		if row.Votes != nil {
			votes = csvCount(*row.Votes)
		}
		records = append(records, []string{csvText(row.Name), score, csvChange(row.Comparison, ""), votes, ratings})
	}
	return CSVTable{Name: detailCSVName("driver", d.Key, d.Snapshot), Records: records}
}

func WorkflowBreakdownsCSV(d results.WorkflowDetail) CSVTable {
	header := []string{"Team", "Average (" + csvText(d.Unit) + ")", "% in target"}
	if d.TimeLoss {
		header = append(header, "Annualized cost (hours/year)")
	}
	records := [][]string{append(header, "Answers")}
	for _, row := range d.Breakdowns {
		record := []string{csvText(row.Name)}
		if row.Score == nil {
			for range len(header) {
				record = append(record, "Hidden")
			}
		} else {
			record = append(record, rounded(row.Score.Average), csvPercent(row.Score.InTarget))
			if d.TimeLoss {
				record = append(record, rounded(*row.Score.AnnualizedCost))
			}
			record = append(record, csvCount(row.Score.SampleSize))
		}
		records = append(records, record)
	}
	return CSVTable{Name: detailCSVName("workflow", d.Key, d.Snapshot), Records: records}
}

func CSATBreakdownsCSV(d results.CSATDetail) CSVTable {
	records := [][]string{{"Team", "CSAT score (%)", breakdownChangeHeader(d.BreakdownBaseline, "pts"), "Applicable ratings"}}
	for _, row := range d.Breakdowns {
		score, ratings := "Hidden", "Hidden"
		if row.Score != nil {
			score, ratings = csvPercent(row.Score.Value), csvCount(row.Score.SampleSize)
		}
		records = append(records, []string{csvText(row.Name), score, csvChange(row.Comparison, "pts"), ratings})
	}
	return CSVTable{Name: detailCSVName("csat", d.Key, d.Snapshot), Records: records}
}
