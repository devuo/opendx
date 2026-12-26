package results

import (
	"cmp"
	"context"
	"slices"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/predicate"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
)

type AllocationReport struct {
	Selection
	Questions []AllocationQuestion
}

type AllocationQuestion struct {
	Key, Name, SurveyItem string
	Categories            []string
	// Split is nil when publishing it could expose fewer than the Minimum
	// group size of answers.
	Split *AllocationSplit
	// ComparisonAsked is false when the comparison Snapshot didn't ask the
	// question with the same categories.
	ComparisonAsked bool
	Comparison      *AllocationSplit
	// Teams lists only the Teams with at least the Minimum group size of
	// applicable answers, by the Team each Respondent had when the Snapshot
	// opened. Complementary suppression can hide additional Teams.
	Teams []TeamSplit
}

type AllocationSplit struct {
	Shares     []float64
	SampleSize int
}

type TeamSplit struct {
	Team string
	AllocationSplit
	id int
}

// Allocation returns each Allocation question's average split for the
// selected Snapshot and filter, the comparison Snapshot's split, and a
// breakdown by Team. Not applicable answers are left out.
func (s *Service) Allocation(ctx context.Context, callerID, snapshotID, comparisonID int, filter string) (AllocationReport, error) {
	sel, err := s.selectResults(ctx, callerID, snapshotID, comparisonID, filter)
	if err != nil {
		return AllocationReport{}, err
	}
	report := AllocationReport{Selection: sel}
	if sel.snapshot == nil {
		return report, nil
	}
	current, err := s.allocationSamples(ctx, sel.SnapshotID, sel.match)
	if err != nil {
		return AllocationReport{}, err
	}
	var older *ent.Snapshot
	var prior allocationSamples
	if sel.ComparisonID != 0 {
		older, err = s.client.Snapshot.Query().
			Where(snapshot.IDEQ(sel.ComparisonID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
		if err != nil {
			return AllocationReport{}, err
		}
		if prior, err = s.allocationSamples(ctx, older.ID, sel.match); err != nil {
			return AllocationReport{}, err
		}
	}
	for _, question := range sel.snapshot.Questions {
		if question.Kind != "allocation" {
			continue
		}
		result := AllocationQuestion{Key: question.Key, Name: question.Name, SurveyItem: question.SurveyItem}
		for _, option := range question.Options {
			result.Categories = append(result.Categories, option.Label)
		}
		n := len(result.Categories)
		result.Split, result.Teams = current.results(question.Key, n)
		if older != nil && askedAllocation(older.Questions, question.Key, n) {
			result.ComparisonAsked = true
			result.Comparison, _ = prior.results(question.Key, n)
		}
		report.Questions = append(report.Questions, result)
	}
	return report, nil
}

type allocationSamples struct {
	all      []allocationResponse
	filtered []allocationResponse
}

func (s *Service) allocationSamples(ctx context.Context, snapshotID int, filter predicate.Response) (allocationSamples, error) {
	all, err := s.allocationAnswers(ctx, snapshotID, nil)
	if err != nil || filter == nil {
		return allocationSamples{all: all}, err
	}
	filtered, err := s.allocationAnswers(ctx, snapshotID, filter)
	return allocationSamples{all: all, filtered: filtered}, err
}

type allocationResponse struct {
	team    int
	name    string
	answers map[string]schema.AllocationAnswer
}

func (s *Service) allocationAnswers(ctx context.Context, snapshotID int, filter predicate.Response) ([]allocationResponse, error) {
	rows, err := s.snapshotResponses(snapshotID, filter).Select(response.FieldAllocationAnswers).
		WithRespondent(func(q *ent.RespondentQuery) { q.Select(respondent.FieldTeamID, respondent.FieldTeamName) }).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]allocationResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, allocationResponse{
			team: row.Edges.Respondent.TeamID, name: row.Edges.Respondent.TeamName, answers: row.AllocationAnswers,
		})
	}
	return out, nil
}

// splits returns each Response's percentages for the question, with nil for
// Not applicable or unanswered.
func splits(responses []allocationResponse, key string) [][]int {
	out := make([][]int, 0, len(responses))
	for _, r := range responses {
		answer := r.answers[key]
		if answer.NotApplicable {
			out = append(out, nil)
			continue
		}
		out = append(out, answer.Percents)
	}
	return out
}

func published(split scoring.Split) *AllocationSplit {
	if split.Suppressed {
		return nil
	}
	return &AllocationSplit{Shares: split.Shares, SampleSize: split.SampleSize}
}

func askedAllocation(questions []schema.SnapshotQuestion, key string, categories int) bool {
	for _, question := range questions {
		if question.Kind == "allocation" && question.Key == key {
			return len(question.Options) == categories
		}
	}
	return false
}

func (samples allocationSamples) results(key string, categories int) (*AllocationSplit, []TeamSplit) {
	overall := scoring.Allocation(splits(samples.all, key), categories)
	if overall.Suppressed {
		return nil, nil
	}
	teams, _ := teamSplits(samples.all, key, categories)
	teams = complementarySuppression(teams, overall.SampleSize)
	if samples.filtered == nil {
		return published(overall), teams
	}

	filtered := scoring.Allocation(splits(samples.filtered, key), categories)
	if filtered.Suppressed {
		return nil, nil
	}
	filteredTeams, filteredCounts := teamSplits(samples.filtered, key, categories)
	// The unfiltered view reveals each shown Team and, by subtraction, all
	// other Teams together. Check both sides of the filter in each of those
	// cohorts. Keep the hidden Teams together in the filtered breakdown too.
	overallRest, filteredRest := overall.SampleSize, filtered.SampleSize
	shown := make(map[int]bool, len(teams))
	for _, team := range teams {
		count := filteredCounts[team.id]
		if smallAllocationGroup(count) || smallAllocationGroup(team.SampleSize-count) {
			return nil, nil
		}
		overallRest -= team.SampleSize
		filteredRest -= count
		shown[team.id] = true
	}
	if smallAllocationGroup(filteredRest) || smallAllocationGroup(overallRest-filteredRest) {
		return nil, nil
	}
	filteredTeams = slices.DeleteFunc(filteredTeams, func(team TeamSplit) bool { return !shown[team.id] })
	return published(filtered), filteredTeams
}

func teamSplits(responses []allocationResponse, key string, categories int) ([]TeamSplit, map[int]int) {
	byTeam := make(map[int][]allocationResponse)
	names := make(map[int]string)
	for _, r := range responses {
		byTeam[r.team] = append(byTeam[r.team], r)
		names[r.team] = r.name
	}
	var out []TeamSplit
	counts := make(map[int]int, len(byTeam))
	for team, members := range byTeam {
		score := scoring.Allocation(splits(members, key), categories)
		counts[team] = score.SampleSize
		if split := published(score); split != nil {
			out = append(out, TeamSplit{Team: names[team], AllocationSplit: *split, id: team})
		}
	}
	slices.SortFunc(out, func(a, b TeamSplit) int { return cmp.Or(cmp.Compare(a.Team, b.Team), cmp.Compare(a.id, b.id)) })
	return out, counts
}

func smallAllocationGroup(n int) bool { return n > 0 && n < scoring.MinimumGroupSize }

// complementarySuppression hides one more Team row when the Responses outside
// the shown rows are fewer than the Minimum group size but not zero. Otherwise
// subtracting the shown rows from the overall split would reveal them.
// Hiding the smallest row adds at least the Minimum group size to the rest.
func complementarySuppression(teams []TeamSplit, total int) []TeamSplit {
	rest := total
	for _, team := range teams {
		rest -= team.SampleSize
	}
	if !smallAllocationGroup(rest) || len(teams) == 0 {
		return teams
	}
	smallest := 0
	for i, team := range teams {
		if team.SampleSize < teams[smallest].SampleSize ||
			(team.SampleSize == teams[smallest].SampleSize && team.id < teams[smallest].id) {
			smallest = i
		}
	}
	return slices.Delete(teams, smallest, smallest+1)
}
