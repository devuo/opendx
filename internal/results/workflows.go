package results

import (
	"context"
	"errors"
	"slices"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
)

var ErrWorkflowNotFound = errors.New("Workflow not in this Snapshot")

// Workflow is one Workflow's results in a published Snapshot, with the
// definition frozen when the Snapshot opened.
type Workflow struct {
	Key, Name, SurveyItem, Unit string
	OptimalMin, OptimalMax      *float64
	LowerIsBetter, TimeLoss     bool
	Score                       *WorkflowScore    // nil when hidden
	Comparison                  *DriverComparison // nil when the older Snapshot didn't ask it
}

// WorkflowScore is the average representative number and the share of
// answers inside the Optimal range.
type WorkflowScore struct {
	Average, InTarget float64
	SampleSize        int
	// AnnualizedCost is the average weekly hours × 48, for time loss
	// Workflows only.
	AnnualizedCost *float64
}

type WorkflowsReport struct {
	Selection
	Workflows []Workflow
}

// WorkflowDetail covers one Workflow in one published Snapshot. The trend
// covers the published Snapshots up to and including it, matched by key.
type WorkflowDetail struct {
	Snapshot Snapshot
	Workflow
	Distribution   []OptionShare // nil when hidden
	Trend          []WorkflowTrendPoint
	Breakdowns     []WorkflowBreakdown
	RelatedDrivers []RelatedDriver
	// Comments are the visible Vote Comments on the related Drivers.
	Comments []Comment
}

// OptionShare is the percentage of answers that chose an option.
type OptionShare struct {
	Label   string
	Percent float64
}

// A nil Average on an asked point means it was hidden.
type WorkflowTrendPoint struct {
	Snapshot Snapshot
	Asked    bool
	Average  *float64
}

// WorkflowBreakdown covers a Team and its sub-Teams. Teams with fewer answers
// than the Minimum group size are left out.
type WorkflowBreakdown struct {
	Name   string
	Depth  int
	Score  *WorkflowScore // nil when hidden
	teamID int
}

type RelatedDriver struct {
	Key, Name string
	Score     *PublishedScore
}

func workflowAnswers(responses []*ent.Response) map[string][]float64 {
	answers := make(map[string][]float64)
	for _, resp := range responses {
		for key, value := range resp.WorkflowAnswers {
			answers[key] = append(answers[key], value)
		}
	}
	return answers
}

// askedWorkflows returns the Workflows the Snapshot asked. Snapshots opened
// before the survey asked Workflows froze them anyway; they have Responses
// but none with Workflow answers, so they asked none. A Snapshot with no
// Responses lists its frozen Workflows, all hidden.
func askedWorkflows(questions []schema.SnapshotQuestion, responses []*ent.Response) []schema.SnapshotQuestion {
	if len(responses) > 0 && !slices.ContainsFunc(responses, func(r *ent.Response) bool { return r.WorkflowAnswers != nil }) {
		return nil
	}
	var asked []schema.SnapshotQuestion
	for _, q := range questions {
		if q.Kind == "workflow" {
			asked = append(asked, q)
		}
	}
	return asked
}

func workflowScore(q schema.SnapshotQuestion, answers []float64) *WorkflowScore {
	score := scoring.Workflow(answers, q.OptimalMin, q.OptimalMax)
	if score.Suppressed {
		return nil
	}
	published := &WorkflowScore{Average: score.Average, InTarget: score.InTarget, SampleSize: score.SampleSize}
	if q.TimeLoss {
		cost := scoring.AnnualizedCost(score.Average)
		published.AnnualizedCost = &cost
	}
	return published
}

func newWorkflow(q schema.SnapshotQuestion, score *WorkflowScore) Workflow {
	return Workflow{
		Key: q.Key, Name: q.Name, SurveyItem: q.SurveyItem, Unit: q.Unit,
		OptimalMin: q.OptimalMin, OptimalMax: q.OptimalMax, LowerIsBetter: q.LowerIsBetter, TimeLoss: q.TimeLoss,
		Score: score,
	}
}

// Workflows returns the Workflows table: aggregates only, for the selected
// filter, compared with the older Snapshot.
func (s *Service) Workflows(ctx context.Context, callerID, snapshotID, comparisonID int, filter string) (WorkflowsReport, error) {
	sel, err := s.selectResults(ctx, callerID, snapshotID, comparisonID, filter)
	if err != nil {
		return WorkflowsReport{}, err
	}
	report := WorkflowsReport{Selection: sel}
	if sel.snapshot == nil {
		return report, nil
	}
	var teams []*ent.Team
	if sel.teamID != nil {
		teams, err = s.client.Team.Query().All(ctx)
		if err != nil {
			return WorkflowsReport{}, err
		}
	}
	report.Workflows, err = s.filteredWorkflows(ctx, sel.snapshot, sel, teams)
	if err != nil {
		return WorkflowsReport{}, err
	}
	if sel.ComparisonID == 0 {
		return report, nil
	}
	older, err := s.client.Snapshot.Query().
		Where(snapshot.IDEQ(sel.ComparisonID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
	if err != nil {
		return WorkflowsReport{}, err
	}
	baseline, err := s.filteredWorkflows(ctx, older, sel, teams)
	if err != nil {
		return WorkflowsReport{}, err
	}
	prior := make(map[string]*WorkflowScore, len(baseline))
	for _, w := range baseline {
		prior[w.Key] = w.Score
	}
	for i := range report.Workflows {
		w := &report.Workflows[i]
		if before, asked := prior[w.Key]; asked {
			w.Comparison = &DriverComparison{}
			if w.Score != nil && before != nil {
				delta := w.Score.Average - before.Average
				w.Comparison.Delta = &delta
			}
		}
	}
	return report, nil
}

func (s *Service) filteredWorkflows(ctx context.Context, row *ent.Snapshot, sel Selection, teams []*ent.Team) ([]Workflow, error) {
	query := s.snapshotResponses(row.ID, nil).Select(response.FieldWorkflowAnswers)
	if sel.teamID != nil {
		query.WithRespondent(func(q *ent.RespondentQuery) {
			q.Select(respondent.FieldTeamID, respondent.FieldTeamName)
		})
	}
	all, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	asked := askedWorkflows(row.Questions, all)
	var out []Workflow
	if sel.teamID != nil {
		// A Team filter must publish the same scores as Breakdowns so the
		// table and its comparison deltas cannot reveal a hidden score.
		forest := newTeamForest(teams, all)
		for _, q := range asked {
			var score *WorkflowScore
			for _, breakdown := range workflowBreakdowns(q, all, forest) {
				if breakdown.teamID == *sel.teamID {
					score = breakdown.Score
					break
				}
			}
			out = append(out, newWorkflow(q, score))
		}
		return out, nil
	}
	selected := all
	if sel.match != nil {
		selected, err = s.snapshotResponses(row.ID, sel.match).Select(response.FieldWorkflowAnswers).All(ctx)
		if err != nil {
			return nil, err
		}
	}
	answers := workflowAnswers(selected)
	for _, q := range asked {
		out = append(out, newWorkflow(q, workflowScore(q, answers[q.Key])))
	}
	return out, nil
}

// publishedHistory returns the published Snapshots up to and including the
// selected one, oldest first, with their Responses and the caller's Team.
func (s *Service) publishedHistory(ctx context.Context, callerID, snapshotID int) ([]publishedSnapshot, *int, error) {
	caller, err := s.client.Person.Query().Where(person.IDEQ(callerID), person.Deactivated(false)).
		Select(person.FieldTeamID).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil, ErrSignInRequired
	}
	if err != nil {
		return nil, nil, err
	}
	selected, err := s.client.Snapshot.Query().
		Where(snapshot.IDEQ(snapshotID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil, ErrNotPublished
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.client.Snapshot.Query().Where(
		snapshot.StateEQ(snapshot.StateClosed),
		snapshot.Or(
			snapshot.SendDateLT(selected.SendDate),
			snapshot.And(snapshot.SendDateEQ(selected.SendDate), snapshot.IDLTE(selected.ID)),
		),
	).Order(ent.Asc(snapshot.FieldSendDate, snapshot.FieldID)).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	history := make([]publishedSnapshot, 0, len(rows))
	for _, row := range rows {
		responses, err := s.snapshotResponses(row.ID, nil).
			Select(response.FieldDriverRatings, response.FieldDriverVotes, response.FieldWorkflowAnswers).
			WithRespondent(func(q *ent.RespondentQuery) {
				q.Select(respondent.FieldPersonName, respondent.FieldTeamID, respondent.FieldTeamName)
			}).
			Order(ent.Asc(response.FieldID)).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		history = append(history, publishedSnapshot{row: row, responses: responses})
	}
	return history, caller.TeamID, nil
}

func (p publishedSnapshot) workflow(key string) (schema.SnapshotQuestion, bool) {
	for _, q := range askedWorkflows(p.row.Questions, p.responses) {
		if q.Key == key {
			return q, true
		}
	}
	return schema.SnapshotQuestion{}, false
}

// relatedWorkflows returns the asked Workflows a Driver relates to, scored
// over the whole Snapshot.
func (p publishedSnapshot) relatedWorkflows(driver schema.SnapshotQuestion) []Workflow {
	answers := workflowAnswers(p.responses)
	var out []Workflow
	for _, q := range askedWorkflows(p.row.Questions, p.responses) {
		if slices.Contains(driver.WorkflowKeys, q.Key) {
			out = append(out, newWorkflow(q, workflowScore(q, answers[q.Key])))
		}
	}
	return out
}

// Workflow returns the detail view of one Workflow.
func (s *Service) Workflow(ctx context.Context, callerID, snapshotID int, key string) (WorkflowDetail, error) {
	var detail WorkflowDetail
	history, callerTeam, err := s.publishedHistory(ctx, callerID, snapshotID)
	if err != nil {
		return detail, err
	}
	current := history[len(history)-1]
	question, ok := current.workflow(key)
	if !ok {
		return detail, ErrWorkflowNotFound
	}
	detail.Snapshot = Snapshot{ID: current.row.ID, SendDate: current.row.SendDate}
	answers := workflowAnswers(current.responses)[key]
	detail.Workflow = newWorkflow(question, workflowScore(question, answers))
	if detail.Score != nil {
		for _, option := range question.Options {
			n := 0
			for _, answer := range answers {
				if answer == option.Value {
					n++
				}
			}
			detail.Distribution = append(detail.Distribution, OptionShare{
				Label: option.Label, Percent: 100 * float64(n) / float64(len(answers)),
			})
		}
	}
	for _, past := range history {
		point := WorkflowTrendPoint{Snapshot: Snapshot{ID: past.row.ID, SendDate: past.row.SendDate}}
		if q, ok := past.workflow(key); ok {
			point.Asked = true
			if score := workflowScore(q, workflowAnswers(past.responses)[key]); score != nil {
				point.Average = &score.Average
			}
		}
		detail.Trend = append(detail.Trend, point)
	}

	teams, err := s.client.Team.Query().All(ctx)
	if err != nil {
		return detail, err
	}
	detail.Breakdowns = workflowBreakdowns(question, current.responses, newTeamForest(teams, current.responses))

	visibleTeams, err := s.limitedCommentTeams(ctx, callerTeam)
	if err != nil {
		return detail, err
	}
	ratings := driverRatings(current.responses)
	for _, q := range current.row.Questions {
		if q.Kind != "driver" || !slices.Contains(q.WorkflowKeys, key) {
			continue
		}
		related := RelatedDriver{Key: q.Key, Name: q.Name}
		if score := scoring.Driver(ratings[q.Key]); !score.Suppressed {
			related.Score = &PublishedScore{Value: score.Value, SampleSize: score.SampleSize}
		}
		detail.RelatedDrivers = append(detail.RelatedDrivers, related)
		for _, resp := range current.responses {
			vote, ok := resp.DriverVotes[q.Key]
			author := resp.Edges.Respondent
			if ok && (vote.Visibility == schema.CommentGlobal ||
				(vote.Visibility == schema.CommentLimited && visibleTeams[author.TeamID])) {
				detail.Comments = append(detail.Comments, Comment{Key: q.Key, Question: q.Name, Author: author.PersonName, Text: vote.Comment})
			}
		}
	}
	return detail, nil
}

// workflowBreakdowns lists each Team, with its sub-Teams, in tree order. A
// score is hidden when subtracting published scores could reveal fewer
// answers than the Minimum group size.
func workflowBreakdowns(q schema.SnapshotQuestion, responses []*ent.Response, forest teamForest) []WorkflowBreakdown {
	type node struct {
		row      WorkflowBreakdown
		score    *WorkflowScore
		size     int
		children []int
	}
	var listed []node
	total := 0
	for _, resp := range responses {
		if _, ok := resp.WorkflowAnswers[q.Key]; ok {
			total++
		}
	}
	var walk func(id, depth int) int
	walk = func(id, depth int) int {
		ids := forest.subtree(id)
		var answers []float64
		for _, resp := range responses {
			if value, ok := resp.WorkflowAnswers[q.Key]; ok && ids[resp.Edges.Respondent.TeamID] {
				answers = append(answers, value)
			}
		}
		if len(answers) < scoring.MinimumGroupSize {
			return -1 // its sub-Teams are smaller still
		}
		index := len(listed)
		listed = append(listed, node{
			row:   WorkflowBreakdown{Name: forest.nodes[id].name, Depth: depth, teamID: id},
			score: workflowScore(q, answers), size: len(answers),
		})
		for _, child := range forest.nodes[id].children {
			if c := walk(child, depth+1); c >= 0 {
				listed[index].children = append(listed[index].children, c)
			}
		}
		return index
	}
	var top []int
	for _, root := range forest.roots {
		if i := walk(root, 0); i >= 0 {
			top = append(top, i)
		}
	}
	children := make([][]int, len(listed))
	sizes := make([]int, len(listed))
	shown := make([]bool, len(listed))
	for i, n := range listed {
		children[i], sizes[i], shown[i] = n.children, n.size, true
	}
	suppressDifferences(top, children, sizes, shown, total)
	out := make([]WorkflowBreakdown, len(listed))
	for i, n := range listed {
		if shown[i] {
			n.row.Score = n.score
		}
		out[i] = n.row
	}
	return out
}
