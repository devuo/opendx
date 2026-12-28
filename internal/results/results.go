// Package results is the read path for published Snapshot results.
package results

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/predicate"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/ent/team"
	"github.com/devuo/opendx/internal/scoring"
)

var (
	ErrSignInRequired = errors.New("sign in to view results")
	ErrNotPublished   = errors.New("Snapshot results unavailable")
)

type Service struct {
	client *ent.Client
}

func New(client *ent.Client) *Service {
	return &Service{client: client}
}

type Snapshot struct {
	ID       int
	SendDate time.Time
}

type Driver struct {
	Key, Name, SurveyItem string
	Score                 *PublishedScore
	Comparison            *DriverComparison
	Votes                 *PublishedVotes
}

// A nil comparison means the Driver was absent from the older Snapshot.
type DriverComparison struct {
	Delta *float64 // nil when either score is hidden
}

type PublishedVotes struct {
	Rank         int
	CommentCount int
}

// Comment is a named Comment; Question is the Driver or CSAT item it is on.
type Comment struct {
	Key, Question, Author, Text string
}

type PublishedScore struct {
	Value      float64
	SampleSize int
}

// Selection is the Snapshot, comparison and filter a results page shows,
// with the choices available for each.
type Selection struct {
	Snapshots    []Snapshot
	SnapshotID   int
	Comparisons  []Snapshot
	ComparisonID int
	Filter       string
	Teams        []FilterOption
	Attributes   []FilterOption

	callerTeam  *int
	snapshot    *ent.Snapshot
	match       predicate.Response
	respondents predicate.Respondent
	teamID      *int
}

type DriversReport struct {
	Selection
	Drivers         []Driver
	ExperienceIndex *float64
	IndexChange     *float64
	Comments        []Comment
}

// Snapshots returns the published (closed) Snapshots, newest first.
func (s *Service) Snapshots(ctx context.Context, callerID int) ([]Snapshot, error) {
	if err := s.checkCaller(ctx, callerID); err != nil {
		return nil, err
	}
	return s.snapshots(ctx)
}

func (s *Service) checkCaller(ctx context.Context, callerID int) error {
	active, err := s.client.Person.Query().Where(person.IDEQ(callerID), person.Deactivated(false)).Exist(ctx)
	if err != nil {
		return err
	}
	if !active {
		return ErrSignInRequired
	}
	return nil
}

func (s *Service) snapshots(ctx context.Context) ([]Snapshot, error) {
	rows, err := s.client.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateClosed)).
		Select(snapshot.FieldSendDate).
		Order(ent.Desc(snapshot.FieldSendDate, snapshot.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, 0, len(rows))
	for _, row := range rows {
		out = append(out, Snapshot{ID: row.ID, SendDate: row.SendDate})
	}
	return out, nil
}

// selectResults checks the caller and resolves the requested Snapshot,
// comparison and filter. Only closed Snapshots are published. A zero Snapshot
// ID selects the latest published Snapshot, if one exists.
func (s *Service) selectResults(ctx context.Context, callerID, snapshotID, comparisonID int, filter string) (Selection, error) {
	var sel Selection
	caller, err := s.client.Person.Query().Where(person.IDEQ(callerID), person.Deactivated(false)).
		Select(person.FieldTeamID).Only(ctx)
	if ent.IsNotFound(err) {
		return sel, ErrSignInRequired
	}
	if err != nil {
		return sel, err
	}
	sel.callerTeam = caller.TeamID

	if sel.Snapshots, err = s.snapshots(ctx); err != nil {
		return sel, err
	}
	if snapshotID == 0 {
		if len(sel.Snapshots) == 0 {
			return sel, nil
		}
		snapshotID = sel.Snapshots[0].ID
	}
	row, err := s.client.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateClosed)).Where(snapshot.IDEQ(snapshotID)).Only(ctx)
	if ent.IsNotFound(err) {
		return Selection{}, ErrNotPublished
	}
	if err != nil {
		return Selection{}, err
	}
	sel.SnapshotID = row.ID
	sel.snapshot = row

	listed := false
	for i, candidate := range sel.Snapshots {
		if candidate.ID == row.ID {
			sel.Comparisons = sel.Snapshots[i+1:]
			listed = true
			break
		}
	}
	// A Snapshot that closed after the list was read isn't in it. Treat it
	// as unpublished so every tab reads a consistent list.
	if !listed {
		return Selection{}, ErrNotPublished
	}
	if len(sel.Comparisons) > 0 {
		sel.ComparisonID = sel.Comparisons[0].ID
		for _, candidate := range sel.Comparisons {
			if candidate.ID == comparisonID {
				sel.ComparisonID = comparisonID
				break
			}
		}
	}

	teams, err := s.teamFilters(ctx, row.ID)
	if err != nil {
		return Selection{}, err
	}
	attributes, err := s.attributeFilters(ctx)
	if err != nil {
		return Selection{}, err
	}
	addOptions := func(choices []filterChoice) []FilterOption {
		options := make([]FilterOption, 0, len(choices))
		for _, choice := range choices {
			options = append(options, choice.FilterOption)
			if choice.Value == filter {
				sel.match, sel.respondents = choice.match, choice.respondents
				sel.teamID = choice.teamID
			}
		}
		return options
	}
	sel.Teams = addOptions(teams)
	sel.Attributes = addOptions(attributes)
	if filter != "" && sel.match == nil {
		return Selection{}, ErrInvalidFilter
	}
	sel.Filter = filter
	return sel, nil
}

// Drivers returns only closed Snapshots and aggregates.
func (s *Service) Drivers(ctx context.Context, callerID, snapshotID, comparisonID int, filter string) (DriversReport, error) {
	sel, err := s.selectResults(ctx, callerID, snapshotID, comparisonID, filter)
	if err != nil {
		return DriversReport{}, err
	}
	report := DriversReport{Selection: sel}
	if sel.snapshot == nil {
		return report, nil
	}
	row, match := sel.snapshot, sel.match

	var comparison map[string]scoring.Score
	var priorScores []scoring.Score
	if report.ComparisonID != 0 {
		older, err := s.client.Snapshot.Query().
			Where(snapshot.IDEQ(report.ComparisonID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
		if err != nil {
			return DriversReport{}, err
		}
		comparison, err = s.comparisonScores(ctx, older, match)
		if err != nil {
			return DriversReport{}, err
		}
		for _, question := range older.Questions {
			if score, ok := comparison[question.Key]; ok {
				priorScores = append(priorScores, score)
			}
		}
	}

	// Named Comments and their Vote summaries cover the whole Snapshot.
	// Applying a results filter here could link authors to individual answers.
	responses, err := s.snapshotResponses(row.ID, nil).
		Select(response.FieldDriverRatings, response.FieldDriverVotes).
		WithRespondent(func(q *ent.RespondentQuery) { q.Select(respondent.FieldPersonName, respondent.FieldTeamID) }).
		Order(ent.Asc(response.FieldID)).All(ctx)
	if err != nil {
		return DriversReport{}, err
	}
	visibleTeams, err := s.limitedCommentTeams(ctx, sel.callerTeam)
	if err != nil {
		return DriversReport{}, err
	}
	ratings := driverRatings(responses)
	if match != nil {
		filtered, err := s.snapshotResponses(row.ID, match).Select(response.FieldDriverRatings).All(ctx)
		if err != nil {
			return DriversReport{}, err
		}
		ratings = driverRatings(filtered)
	}
	ranks := voteRanks(row.Questions, responses)
	comments := make(map[string][]Comment)
	for _, resp := range responses {
		author := resp.Edges.Respondent
		for key, vote := range resp.DriverVotes {
			if vote.Visibility == schema.CommentGlobal || (vote.Visibility == schema.CommentLimited && visibleTeams[author.TeamID]) {
				comments[key] = append(comments[key], Comment{Author: author.PersonName, Text: vote.Comment})
			}
		}
	}
	var scores []scoring.Score
	for _, question := range row.Questions {
		if question.Kind != "driver" {
			continue
		}
		score := scoring.Driver(ratings[question.Key])
		scores = append(scores, score)
		driver := Driver{Key: question.Key, Name: question.Name, SurveyItem: question.SurveyItem}
		if !score.Suppressed {
			driver.Score = &PublishedScore{Value: score.Value, SampleSize: score.SampleSize}
		}
		if prior, ok := comparison[question.Key]; ok {
			driver.Comparison = &DriverComparison{}
			if !score.Suppressed && !prior.Suppressed {
				delta := score.Value - prior.Value
				driver.Comparison.Delta = &delta
			}
		}
		for _, comment := range comments[question.Key] {
			comment.Key, comment.Question = question.Key, question.Name
			report.Comments = append(report.Comments, comment)
		}
		if rank, ok := ranks[question.Key]; ok {
			driver.Votes = &PublishedVotes{Rank: rank, CommentCount: len(comments[question.Key])}
		}
		report.Drivers = append(report.Drivers, driver)
	}
	if value, ok := scoring.ExperienceIndex(scores); ok {
		report.ExperienceIndex = &value
		if prior, ok := scoring.ExperienceIndex(priorScores); ok {
			change := value - prior
			report.IndexChange = &change
		}
	}
	return report, nil
}

func (s *Service) snapshotResponses(snapshotID int, filter predicate.Response) *ent.ResponseQuery {
	query := s.client.Response.Query().Where(response.HasRespondentWith(respondent.SnapshotIDEQ(snapshotID)))
	if filter != nil {
		query.Where(filter)
	}
	return query
}

func (s *Service) comparisonScores(ctx context.Context, row *ent.Snapshot, filter predicate.Response) (map[string]scoring.Score, error) {
	responses, err := s.snapshotResponses(row.ID, filter).Select(response.FieldDriverRatings).All(ctx)
	if err != nil {
		return nil, err
	}
	ratings := driverRatings(responses)
	scores := make(map[string]scoring.Score)
	for _, question := range row.Questions {
		if question.Kind == "driver" {
			scores[question.Key] = scoring.Driver(ratings[question.Key])
		}
	}
	return scores, nil
}

// voteRanks orders Drivers by their Vote count among the Responses. A Driver
// is ranked only if at least the Minimum group size of the Responses rated
// it; the vote cohort includes Respondents who chose Not applicable. Ranked
// Drivers map to their rank, or to 0 when nobody voted for them; others are
// absent.
func voteRanks(questions []schema.SnapshotQuestion, responses []*ent.Response) map[string]int {
	ratings := driverRatings(responses)
	counts := make(map[string]int)
	for _, resp := range responses {
		for key := range resp.DriverVotes {
			counts[key]++
		}
	}
	ranks := make(map[string]int)
	var ranked []int
	for _, question := range questions {
		if question.Kind == "driver" && len(ratings[question.Key]) >= scoring.MinimumGroupSize {
			ranks[question.Key] = 0
			if counts[question.Key] > 0 {
				ranked = append(ranked, counts[question.Key])
			}
		}
	}
	slices.Sort(ranked)
	slices.Reverse(ranked)
	for key := range ranks {
		if count := counts[key]; count > 0 {
			ranks[key] = slices.Index(ranked, count) + 1
		}
	}
	return ranks
}

func driverRatings(responses []*ent.Response) map[string][]int {
	ratings := make(map[string][]int)
	for _, resp := range responses {
		for key, rating := range resp.DriverRatings {
			ratings[key] = append(ratings[key], rating)
		}
	}
	return ratings
}

// The viewer must belong to the author's Snapshot Team or its direct parent.
func (s *Service) limitedCommentTeams(ctx context.Context, viewerTeam *int) (map[int]bool, error) {
	if viewerTeam == nil {
		return nil, nil
	}
	children, err := s.client.Team.Query().Where(team.ParentIDEQ(*viewerTeam)).IDs(ctx)
	if err != nil {
		return nil, err
	}
	allowed := map[int]bool{*viewerTeam: true}
	for _, child := range children {
		allowed[child] = true
	}
	return allowed, nil
}

// HasCSAT checks the frozen questions, independent of answers or suppression.
func (sel Selection) HasCSAT() bool {
	if sel.snapshot != nil {
		for _, q := range sel.snapshot.Questions {
			if q.Kind == "csat" {
				return true
			}
		}
	}
	return false
}
