package results

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/hrattribute"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
)

type HeatmapMetric string

const (
	HeatmapDrivers         HeatmapMetric = "drivers"
	HeatmapVotes           HeatmapMetric = "votes"
	HeatmapWorkflowTarget  HeatmapMetric = "workflow-target"
	HeatmapWorkflowAverage HeatmapMetric = "workflow-average"
	HeatmapCSAT            HeatmapMetric = "csat"
	HeatmapOutcomes        HeatmapMetric = "outcomes"
)

var ErrInvalidHeatmap = errors.New("invalid Heatmap selection")

type HeatmapReport struct {
	Selection
	Metric     HeatmapMetric
	By         string // empty for the Team tree
	Breakdowns []FilterOption
	Columns    []HeatmapColumn
	Rows       []HeatmapRow
}

type HeatmapColumn struct {
	Key, Name, Unit        string
	OptimalMin, OptimalMax *float64
	LowerIsBetter          bool
}

type HeatmapRow struct {
	Key, Name           string
	ID, ParentID, Depth int // for Team rows
	Expandable          bool
	Responses           *int
	ExperienceIndex     *float64
	Cells               []HeatmapCell
}

type HeatmapCell struct {
	Value      *float64
	Comparison *DriverComparison
}

// Heatmap returns anonymous aggregates for the organization and a single
// breakdown. It does not expose a Team × Attribute intersection.
func (s *Service) Heatmap(ctx context.Context, callerID, snapshotID, comparisonID int, metric HeatmapMetric, by string) (HeatmapReport, error) {
	kind, err := heatmapKind(metric)
	if err != nil {
		return HeatmapReport{}, err
	}
	sel, err := s.selectResults(ctx, callerID, snapshotID, comparisonID, "")
	if err != nil {
		return HeatmapReport{}, err
	}
	if metric == HeatmapVotes {
		sel.ComparisonID, sel.Comparisons = 0, nil
	}
	report := HeatmapReport{Selection: sel, Metric: metric, By: by}
	if sel.snapshot == nil {
		return report, nil
	}
	breakdowns, err := s.heatmapAttributes(ctx, sel.snapshot)
	if err != nil {
		return HeatmapReport{}, err
	}
	for _, breakdown := range breakdowns {
		report.Breakdowns = append(report.Breakdowns, breakdown.FilterOption)
	}
	var selected *heatmapAttribute
	var teams []*ent.Team
	if by != "" {
		for i := range breakdowns {
			if breakdowns[i].Value == by {
				selected = &breakdowns[i]
				break
			}
		}
		if selected == nil {
			// When switching to a Snapshot that predates the selected
			// self-reported Attribute, fall back to the Team tree.
			if !strings.HasPrefix(by, "self:") || !hasSelfReportedFilter(sel.Attributes, by) {
				return HeatmapReport{}, ErrInvalidHeatmap
			}
			report.By = ""
		}
	}
	if selected == nil {
		teams, err = s.client.Team.Query().All(ctx)
		if err != nil {
			return HeatmapReport{}, err
		}
	}

	questions, rows, err := s.heatmapSnapshot(ctx, sel.snapshot, metric, kind, teams, selected)
	if err != nil {
		return HeatmapReport{}, err
	}
	for _, q := range questions {
		report.Columns = append(report.Columns, HeatmapColumn{
			Key: q.Key, Name: q.Name, Unit: q.Unit, OptimalMin: q.OptimalMin, OptimalMax: q.OptimalMax,
			LowerIsBetter: metric == HeatmapWorkflowAverage && q.LowerIsBetter || metric == HeatmapOutcomes && q.Key == TimeLossOutcome,
		})
	}
	report.Rows = rows
	if sel.ComparisonID == 0 {
		return report, nil
	}
	older, err := s.client.Snapshot.Query().
		Where(snapshot.IDEQ(sel.ComparisonID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
	if err != nil {
		return HeatmapReport{}, err
	}
	priorQuestions, priorRows, err := s.heatmapSnapshot(ctx, older, metric, kind, teams, selected)
	if err != nil {
		return HeatmapReport{}, err
	}
	priorColumns := make(map[string]int, len(priorQuestions))
	for i, q := range priorQuestions {
		priorColumns[q.Key] = i
	}
	priorByRow := make(map[string][]HeatmapCell, len(priorRows))
	for _, row := range priorRows {
		priorByRow[row.Key] = row.Cells
	}
	for _, row := range report.Rows {
		prior := priorByRow[row.Key]
		for i, q := range questions {
			j, asked := priorColumns[q.Key]
			if !asked {
				continue
			}
			cell := &row.Cells[i]
			cell.Comparison = &DriverComparison{}
			if cell.Value != nil && prior != nil && prior[j].Value != nil {
				delta := *cell.Value - *prior[j].Value
				cell.Comparison.Delta = &delta
			}
		}
	}
	return report, nil
}

func heatmapKind(metric HeatmapMetric) (string, error) {
	switch metric {
	case HeatmapDrivers, HeatmapVotes:
		return "driver", nil
	case HeatmapWorkflowTarget, HeatmapWorkflowAverage:
		return "workflow", nil
	case HeatmapCSAT:
		return "csat", nil
	case HeatmapOutcomes:
		return "outcome", nil
	default:
		return "", ErrInvalidHeatmap
	}
}

func hasSelfReportedFilter(options []FilterOption, by string) bool {
	for _, option := range options {
		if strings.HasPrefix(option.Value, by+":") {
			return true
		}
	}
	return false
}

type heatmapAttribute struct {
	FilterOption
	hrKey, selfKey string
	choices        []heatmapAttributeValue
}

type heatmapAttributeValue struct {
	FilterOption
	hrValue   string
	selfValue int
}

func (s *Service) heatmapAttributes(ctx context.Context, row *ent.Snapshot) ([]heatmapAttribute, error) {
	values, err := s.hrAttributeValues(ctx)
	if err != nil {
		return nil, err
	}
	var breakdowns []heatmapAttribute
	for _, value := range values {
		key := "hr:" + url.QueryEscape(value.Key)
		if len(breakdowns) == 0 || breakdowns[len(breakdowns)-1].Value != key {
			breakdowns = append(breakdowns, heatmapAttribute{
				FilterOption: FilterOption{Value: key, Label: value.Key}, hrKey: value.Key,
			})
		}
		b := &breakdowns[len(breakdowns)-1]
		b.choices = append(b.choices, heatmapAttributeValue{
			FilterOption: FilterOption{Value: value.filterValue(), Label: value.Value}, hrValue: value.Value,
		})
	}
	// The selected Snapshot determines which self-reported Attributes and
	// options were asked, including their labels and order.
	for _, q := range row.Questions {
		if q.Kind != "attribute" {
			continue
		}
		b := heatmapAttribute{FilterOption: FilterOption{Value: "self:" + q.Key, Label: q.Name + " (self-reported)"}, selfKey: q.Key}
		for _, option := range q.Options {
			value := int(option.Value)
			b.choices = append(b.choices, heatmapAttributeValue{
				FilterOption: FilterOption{Value: b.Value + ":" + strconv.Itoa(value), Label: option.Label},
				selfValue:    value,
			})
		}
		breakdowns = append(breakdowns, b)
	}
	return breakdowns, nil
}

type heatmapCohort struct {
	row       HeatmapRow
	responses []*ent.Response
	children  []int
}

func (s *Service) heatmapSnapshot(ctx context.Context, snap *ent.Snapshot, metric HeatmapMetric, kind string, teams []*ent.Team, attribute *heatmapAttribute) ([]schema.SnapshotQuestion, []HeatmapRow, error) {
	query := s.snapshotResponses(snap.ID, nil)
	byTeam := attribute == nil
	var fields []string
	if byTeam || kind == "driver" {
		fields = append(fields, response.FieldDriverRatings)
	}
	switch metric {
	case HeatmapVotes:
		fields = append(fields, response.FieldDriverVotes)
	case HeatmapWorkflowAverage, HeatmapWorkflowTarget:
		fields = append(fields, response.FieldWorkflowAnswers)
	case HeatmapCSAT:
		fields = append(fields, response.FieldCsatRatings)
	case HeatmapOutcomes:
		fields = append(fields, response.FieldOutcomeAnswers)
	}
	switch {
	case byTeam:
		query.WithRespondent(func(q *ent.RespondentQuery) { q.Select(respondent.FieldTeamID, respondent.FieldTeamName) })
	case attribute.hrKey != "":
		query.WithRespondent(func(q *ent.RespondentQuery) {
			q.Select(respondent.FieldPersonID).WithPerson(func(q *ent.PersonQuery) {
				q.WithHrAttributes(func(q *ent.HRAttributeQuery) {
					q.Where(hrattribute.KeyEQ(attribute.hrKey)).Select(hrattribute.FieldValue)
				})
			})
		})
	default:
		fields = append(fields, response.FieldAttributes)
	}
	query.Select(fields...)
	all, err := query.All(ctx)
	if err != nil {
		return nil, nil, err
	}
	var questions []schema.SnapshotQuestion
	if kind == "workflow" {
		questions = askedWorkflows(snap.Questions, all)
	} else {
		for _, q := range snap.Questions {
			if q.Kind == kind {
				questions = append(questions, q)
			}
		}
	}

	cohorts := []heatmapCohort{{row: HeatmapRow{Key: "organization", Name: "Organization"}, responses: all}}
	if byTeam {
		cohorts = heatmapTeamCohorts(cohorts, newTeamForest(teams, all), all)
	} else {
		cohorts = heatmapAttributeCohorts(cohorts, attribute, all)
	}

	if byTeam {
		publishHeatmapSummaries(cohorts, snap.Questions)
	}
	scores := make([]map[string]scoring.Score, len(cohorts))
	for i, cohort := range cohorts {
		scores[i] = heatmapScores(questions, metric, cohort.responses, i == 0)
	}
	for _, question := range questions {
		column := make([]scoring.Score, len(cohorts))
		for i := range cohorts {
			column[i] = scores[i][question.Key]
		}
		// Vote rank is ordinal and cannot be subtracted to recover a
		// smaller group's score. The cohort rules are applied to each rank.
		if metric != HeatmapVotes {
			suppressHeatmapColumn(cohorts, column)
		}
		for i, score := range column {
			var cell HeatmapCell
			if !score.Suppressed {
				cell.Value = &score.Value
			}
			cohorts[i].row.Cells = append(cohorts[i].row.Cells, cell)
		}
	}
	rows := make([]HeatmapRow, len(cohorts))
	for i, cohort := range cohorts {
		rows[i] = cohort.row
	}
	return questions, rows, nil
}

func heatmapTeamCohorts(cohorts []heatmapCohort, forest teamForest, responses []*ent.Response) []heatmapCohort {
	var walk func(id, parent, depth, parentIndex int)
	walk = func(id, parent, depth, parentIndex int) {
		node := forest.nodes[id]
		ids := forest.subtree(id)
		var selected []*ent.Response
		for _, resp := range responses {
			if ids[resp.Edges.Respondent.TeamID] {
				selected = append(selected, resp)
			}
		}
		i := len(cohorts)
		cohorts[parentIndex].children = append(cohorts[parentIndex].children, i)
		cohorts = append(cohorts, heatmapCohort{responses: selected, row: HeatmapRow{
			Key: "team:" + strconv.Itoa(id), Name: node.name, ID: id, ParentID: parent, Depth: depth,
			Expandable: len(node.children) > 0,
		}})
		for _, child := range node.children {
			walk(child, id, depth+1, i)
		}
	}
	for _, root := range forest.roots {
		walk(root, 0, 0, 0)
	}
	return cohorts
}

func heatmapAttributeCohorts(cohorts []heatmapCohort, attribute *heatmapAttribute, responses []*ent.Response) []heatmapCohort {
	byHRValue := make(map[string]int)
	bySelfValue := make(map[int]int)
	for _, choice := range attribute.choices {
		i := len(cohorts)
		byHRValue[choice.hrValue], bySelfValue[choice.selfValue] = i, i
		cohorts[0].children = append(cohorts[0].children, i)
		cohorts = append(cohorts, heatmapCohort{row: HeatmapRow{Key: choice.Value, Name: choice.Label}})
	}
	// Assign each Response at most once so the cohorts form a partition
	// even if an HR Attribute is edited while the report is being read.
	for _, resp := range responses {
		var i int
		if attribute.hrKey != "" {
			if attrs := resp.Edges.Respondent.Edges.Person.Edges.HrAttributes; len(attrs) > 0 {
				i = byHRValue[attrs[0].Value]
			}
		} else if value, answered := resp.Attributes[attribute.selfKey]; answered {
			i = bySelfValue[value]
		}
		if i != 0 {
			cohorts[i].responses = append(cohorts[i].responses, resp)
		}
	}
	return cohorts
}

func suppressHeatmapColumn(cohorts []heatmapCohort, column []scoring.Score) {
	children := make([][]int, len(cohorts))
	sizes := make([]int, len(cohorts))
	shown := make([]bool, len(cohorts))
	for i, cohort := range cohorts {
		children[i], sizes[i] = cohort.children, column[i].SampleSize
		shown[i] = i > 0 && !column[i].Suppressed
	}
	suppressDifferences(children[0], children, sizes, shown, sizes[0])
	for i := 1; i < len(column); i++ {
		column[i].Suppressed = !shown[i]
	}
}

func publishHeatmapSummaries(cohorts []heatmapCohort, questions []schema.SnapshotQuestion) {
	counts := make([]scoring.Score, len(cohorts))
	ratings := make([]map[string][]int, len(cohorts))
	driverScores := make([][]scoring.Score, len(cohorts))
	for i, cohort := range cohorts {
		n := len(cohort.responses)
		counts[i] = scoring.Score{SampleSize: n, Suppressed: n < scoring.MinimumGroupSize}
		ratings[i] = driverRatings(cohort.responses)
	}
	suppressHeatmapColumn(cohorts, counts)
	for _, question := range questions {
		if question.Kind != "driver" {
			continue
		}
		column := make([]scoring.Score, len(cohorts))
		for i := range cohorts {
			column[i] = scoring.Driver(ratings[i][question.Key])
		}
		suppressHeatmapColumn(cohorts, column)
		for i, score := range column {
			driverScores[i] = append(driverScores[i], score)
		}
	}
	for i := range cohorts {
		if !counts[i].Suppressed {
			cohorts[i].row.Responses = &counts[i].SampleSize
		}
		if value, ok := scoring.ExperienceIndex(driverScores[i]); ok {
			cohorts[i].row.ExperienceIndex = &value
		}
	}
}

func heatmapScores(questions []schema.SnapshotQuestion, metric HeatmapMetric, responses []*ent.Response, organization bool) map[string]scoring.Score {
	scores := make(map[string]scoring.Score, len(questions))
	switch metric {
	case HeatmapDrivers:
		ratings := driverRatings(responses)
		for _, q := range questions {
			scores[q.Key] = scoring.Driver(ratings[q.Key])
		}
	case HeatmapVotes:
		ranks := voteRanks(questions, responses)
		counts := make(map[string]int)
		for _, resp := range responses {
			for key := range resp.DriverVotes {
				counts[key]++
			}
		}
		for _, q := range questions {
			rank, ranked := ranks[q.Key]
			// A segmented rank based on one or two Votes could tie a
			// named Comment to an individual answer about their Attribute.
			scores[q.Key] = scoring.Score{Value: float64(rank),
				Suppressed: !ranked || (!organization && counts[q.Key] < scoring.MinimumGroupSize)}
		}
	case HeatmapWorkflowTarget, HeatmapWorkflowAverage:
		answers := workflowAnswers(responses)
		for _, q := range questions {
			workflow := scoring.Workflow(answers[q.Key], q.OptimalMin, q.OptimalMax)
			value := workflow.InTarget
			if metric == HeatmapWorkflowAverage {
				value = workflow.Average
			}
			scores[q.Key] = scoring.Score{Value: value, SampleSize: workflow.SampleSize, Suppressed: workflow.Suppressed}
		}
	case HeatmapCSAT:
		ratings := csatRatings(responses)
		for _, q := range questions {
			scores[q.Key] = scoring.CSAT(ratings[q.Key])
		}
	case HeatmapOutcomes:
		scores = scoreOutcomes(questions, responses)
	}
	return scores
}
