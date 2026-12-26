package results

import (
	"cmp"
	"context"
	"slices"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
)

// TimeLossOutcome is the key of the Outcome scored as a mean weekly
// percentage rather than percent favorable.
const TimeLossOutcome = "weekly_time_loss"

type OverviewReport struct {
	Selection
	ExperienceIndex     *float64
	IndexChange         *float64
	ParticipationChange *int
	Outcomes            []Outcome
	ResponseRate        ResponseRate
	// TopVotesHidden is set when the Snapshot has fewer Responses than the
	// Minimum group size.
	TopVotesHidden bool
	TopVotes       []VotedDriver
}

type Outcome struct {
	Name string
	// TimeLoss marks the mean weekly percentage. Every other Outcome is
	// percent favorable.
	TimeLoss   bool
	Score      *PublishedScore
	Comparison *DriverComparison
	// Trend runs from the oldest published Snapshot that asked the Outcome
	// to the selected one.
	Trend []TrendPoint
}

type TrendPoint struct {
	Snapshot Snapshot
	Value    *float64 // nil when hidden
}

type ResponseRate struct {
	// Available is false when the filter depends on an answer, so the
	// Respondents who didn't answer can't be counted.
	Available   bool
	Hidden      bool
	Responses   int
	Respondents int
}

// Known reports whether Participation can be shown for the selected cohort.
func (r ResponseRate) Known() bool {
	return r.Available && !r.Hidden && r.Respondents > 0
}

// Percent is Participation as a whole percent.
func (r ResponseRate) Percent() int {
	if !r.Known() {
		return 0
	}
	return 100 * r.Responses / r.Respondents
}

// ChangeFrom compares the two displayed percentages when both can be shown.
func (r ResponseRate) ChangeFrom(prior ResponseRate) *int {
	if !r.Known() || !prior.Known() {
		return nil
	}
	change := r.Percent() - prior.Percent()
	return &change
}

type VotedDriver struct {
	Name string
	Rank int
}

// Overview returns the headline results: the Experience Index, Outcomes with
// comparison and trend, Participation and the top voted Drivers.
func (s *Service) Overview(ctx context.Context, callerID, snapshotID, comparisonID int, filter string) (OverviewReport, error) {
	drivers, err := s.Drivers(ctx, callerID, snapshotID, comparisonID, filter)
	if err != nil {
		return OverviewReport{}, err
	}
	report := OverviewReport{Selection: drivers.Selection, ExperienceIndex: drivers.ExperienceIndex, IndexChange: drivers.IndexChange}
	if drivers.snapshot == nil {
		return report, nil
	}

	if err := s.topVotes(ctx, &report, drivers.snapshot.Questions); err != nil {
		return OverviewReport{}, err
	}

	if report.ResponseRate, err = s.responseRate(ctx, drivers.Selection); err != nil {
		return OverviewReport{}, err
	}

	if report.ComparisonID != 0 && report.ResponseRate.Known() {
		priorSelection := report.Selection
		priorSelection.SnapshotID = report.ComparisonID
		prior, err := s.responseRate(ctx, priorSelection)
		if err != nil {
			return OverviewReport{}, err
		}
		report.ParticipationChange = report.ResponseRate.ChangeFrom(prior)
	}

	// Snapshots are newest first, so the trend is the selected Snapshot and
	// every older one, reversed.
	var history []Snapshot
	for i, candidate := range report.Snapshots {
		if candidate.ID == report.SnapshotID {
			history = slices.Clone(report.Snapshots[i:])
			slices.Reverse(history)
			break
		}
	}
	scores := make(map[int]map[string]scoring.Score, len(history))
	for _, past := range history {
		if scores[past.ID], err = s.outcomeScores(ctx, past.ID, drivers.Selection); err != nil {
			return OverviewReport{}, err
		}
	}
	for _, question := range drivers.snapshot.Questions {
		if question.Kind != "outcome" {
			continue
		}
		outcome := Outcome{Name: question.Name, TimeLoss: question.Key == TimeLossOutcome}
		// A missing entry is never published: its zero value isn't suppressed.
		current, scored := scores[report.SnapshotID][question.Key]
		if scored && !current.Suppressed {
			outcome.Score = &PublishedScore{Value: current.Value, SampleSize: current.SampleSize}
		}
		if prior, ok := scores[report.ComparisonID][question.Key]; ok {
			outcome.Comparison = &DriverComparison{}
			if outcome.Score != nil && !prior.Suppressed {
				delta := current.Value - prior.Value
				outcome.Comparison.Delta = &delta
			}
		}
		for _, past := range history {
			score, ok := scores[past.ID][question.Key]
			if !ok {
				continue
			}
			point := TrendPoint{Snapshot: past}
			if !score.Suppressed {
				point.Value = &score.Value
			}
			outcome.Trend = append(outcome.Trend, point)
		}
		report.Outcomes = append(report.Outcomes, outcome)
	}
	return report, nil
}

// topVotes ranks Drivers by Votes across the whole Snapshot, ignoring the
// filter. Votes carry named Comments, so a filtered rank could reveal a
// named author's answers. The Drivers tab does the same.
func (s *Service) topVotes(ctx context.Context, report *OverviewReport, questions []schema.SnapshotQuestion) error {
	responses, err := s.snapshotResponses(report.SnapshotID, nil).
		Select(response.FieldDriverRatings, response.FieldDriverVotes).All(ctx)
	if err != nil {
		return err
	}
	report.TopVotes, report.TopVotesHidden = publishedTopVotes(questions, responses)
	return nil
}

func publishedTopVotes(questions []schema.SnapshotQuestion, responses []*ent.Response) ([]VotedDriver, bool) {
	if len(responses) < scoring.MinimumGroupSize {
		return nil, true
	}
	var votes []VotedDriver
	ranks := voteRanks(questions, responses)
	for _, question := range questions {
		if rank := ranks[question.Key]; question.Kind == "driver" && rank > 0 {
			votes = append(votes, VotedDriver{Name: question.Name, Rank: rank})
		}
	}
	slices.SortStableFunc(votes, func(a, b VotedDriver) int {
		return cmp.Or(cmp.Compare(a.Rank, b.Rank), cmp.Compare(a.Name, b.Name))
	})
	return votes[:min(3, len(votes))], false
}

// outcomeScores scores each Outcome the Snapshot asked, for the selected filter.
func (s *Service) outcomeScores(ctx context.Context, snapshotID int, sel Selection) (map[string]scoring.Score, error) {
	row, err := s.client.Snapshot.Query().
		Where(snapshot.IDEQ(snapshotID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
	if err != nil {
		return nil, err
	}
	responses, err := s.snapshotResponses(snapshotID, sel.match).Select(response.FieldOutcomeAnswers).All(ctx)
	if err != nil {
		return nil, err
	}
	return scoreOutcomes(row.Questions, responses), nil
}

func scoreOutcomes(questions []schema.SnapshotQuestion, responses []*ent.Response) map[string]scoring.Score {
	answers := make(map[string][]float64)
	for _, resp := range responses {
		for key, value := range resp.OutcomeAnswers {
			answers[key] = append(answers[key], value)
		}
	}
	scores := make(map[string]scoring.Score)
	for _, question := range questions {
		switch {
		case question.Kind != "outcome":
		case question.Key == TimeLossOutcome:
			scores[question.Key] = scoring.TimeLoss(answers[question.Key])
		default:
			scores[question.Key] = scoring.Outcome(answers[question.Key])
		}
	}
	return scores
}

func (s *Service) responseRate(ctx context.Context, sel Selection) (ResponseRate, error) {
	if sel.match != nil && sel.respondents == nil {
		return ResponseRate{}, nil
	}
	respondents := s.client.Respondent.Query().Where(respondent.SnapshotIDEQ(sel.SnapshotID))
	if sel.respondents != nil {
		respondents.Where(sel.respondents)
	}
	total, err := respondents.Clone().Count(ctx)
	if err != nil {
		return ResponseRate{}, err
	}
	answered, err := respondents.Where(respondent.HasResponse()).Count(ctx)
	if err != nil {
		return ResponseRate{}, err
	}
	return publishedParticipation(answered, total), nil
}

func publishedParticipation(answered, total int) ResponseRate {
	if answered < scoring.MinimumGroupSize {
		return ResponseRate{Available: true, Hidden: true}
	}
	return ResponseRate{Available: true, Responses: answered, Respondents: total}
}
