package results

import (
	"context"
	"errors"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/predicate"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
)

var ErrCSATItemNotFound = errors.New("CSAT item not in this Snapshot")

// CSATItem is one row of the CSAT table.
type CSATItem struct {
	Key, Name, Description string
	Score                  *PublishedScore   // nil when suppressed
	Comparison             *DriverComparison // nil when the item was absent from the older Snapshot
	// CommentCount counts the Comments the caller can see, across the whole
	// Snapshot.
	CommentCount int
}

type CSATReport struct {
	Selection
	Items []CSATItem
}

// CSATDetail covers one CSAT item in one published Snapshot.
type CSATDetail struct {
	Snapshot               Snapshot
	Key, Name, Description string
	Score                  *PublishedScore
	Distribution           *Distribution
	NotApplicable          *float64 // percent of Responses covering the item; nil when hidden
	BreakdownBaseline      *Snapshot
	Breakdowns             []TeamBreakdown
	Comments               []Comment
}

// CSAT returns the CSAT table of a published Snapshot. Scores follow the
// filter; Comment counts cover the whole Snapshot, like Driver Comments.
func (s *Service) CSAT(ctx context.Context, callerID, snapshotID, comparisonID int, filter string) (CSATReport, error) {
	sel, err := s.selectResults(ctx, callerID, snapshotID, comparisonID, filter)
	if err != nil {
		return CSATReport{}, err
	}
	report := CSATReport{Selection: sel}
	if sel.snapshot == nil {
		return report, nil
	}
	var comparison map[string]scoring.Score
	if sel.ComparisonID != 0 {
		older, err := s.client.Snapshot.Query().
			Where(snapshot.IDEQ(sel.ComparisonID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
		if err != nil {
			return CSATReport{}, err
		}
		comparison, err = s.csatScores(ctx, older, sel.match)
		if err != nil {
			return CSATReport{}, err
		}
	}
	scores, err := s.csatScores(ctx, sel.snapshot, sel.match)
	if err != nil {
		return CSATReport{}, err
	}
	responses, err := s.csatResponses(ctx, sel.snapshot.ID)
	if err != nil {
		return CSATReport{}, err
	}
	visible, err := s.csatCommentVisibility(ctx, sel.callerTeam)
	if err != nil {
		return CSATReport{}, err
	}
	for _, question := range sel.snapshot.Questions {
		if question.Kind != "csat" {
			continue
		}
		item := CSATItem{Key: question.Key, Name: question.Name, Description: question.SurveyItem}
		score := scores[question.Key]
		if !score.Suppressed {
			item.Score = &PublishedScore{Value: score.Value, SampleSize: score.SampleSize}
		}
		if prior, ok := comparison[question.Key]; ok {
			item.Comparison = &DriverComparison{}
			if !score.Suppressed && !prior.Suppressed {
				delta := score.Value - prior.Value
				item.Comparison.Delta = &delta
			}
		}
		for _, resp := range responses {
			if _, ok := visible(resp, question.Key); ok {
				item.CommentCount++
			}
		}
		report.Items = append(report.Items, item)
	}
	return report, nil
}

func (s *Service) csatScores(ctx context.Context, row *ent.Snapshot, filter predicate.Response) (map[string]scoring.Score, error) {
	responses, err := s.snapshotResponses(row.ID, filter).Select(response.FieldCsatRatings).All(ctx)
	if err != nil {
		return nil, err
	}
	ratings := csatRatings(responses)
	scores := make(map[string]scoring.Score)
	for _, question := range row.Questions {
		if question.Kind == "csat" {
			scores[question.Key] = scoring.CSAT(ratings[question.Key])
		}
	}
	return scores, nil
}

func (s *Service) csatResponses(ctx context.Context, snapshotID int) ([]*ent.Response, error) {
	return s.snapshotResponses(snapshotID, nil).
		Select(response.FieldCsatRatings, response.FieldCsatComments).
		WithRespondent(func(q *ent.RespondentQuery) {
			q.Select(respondent.FieldPersonName, respondent.FieldTeamID, respondent.FieldTeamName)
		}).
		Order(ent.Asc(response.FieldID)).All(ctx)
}

// csatCommentVisibility returns whether the caller can see a Response's
// Comment on a CSAT item.
func (s *Service) csatCommentVisibility(ctx context.Context, callerTeam *int) (func(*ent.Response, string) (schema.CSATComment, bool), error) {
	teams, err := s.limitedCommentTeams(ctx, callerTeam)
	if err != nil {
		return nil, err
	}
	return func(resp *ent.Response, key string) (schema.CSATComment, bool) {
		comment, ok := resp.CsatComments[key]
		return comment, ok && (comment.Visibility == schema.CommentGlobal ||
			(comment.Visibility == schema.CommentLimited && teams[resp.Edges.Respondent.TeamID]))
	}, nil
}

func csatRatings(responses []*ent.Response) map[string][]int {
	ratings := make(map[string][]int)
	for _, resp := range responses {
		for key, rating := range resp.CsatRatings {
			ratings[key] = append(ratings[key], rating)
		}
	}
	return ratings
}

func csatQuestion(row *ent.Snapshot, key string) (schema.SnapshotQuestion, bool) {
	for _, q := range row.Questions {
		if q.Kind == "csat" && q.Key == key {
			return q, true
		}
	}
	return schema.SnapshotQuestion{}, false
}

// CSATItem returns the detail view of one CSAT item. Breakdowns compare
// against the latest older published Snapshot that asked the item.
func (s *Service) CSATItem(ctx context.Context, callerID, snapshotID int, key string) (CSATDetail, error) {
	var detail CSATDetail
	caller, err := s.client.Person.Query().Where(person.IDEQ(callerID), person.Deactivated(false)).
		Select(person.FieldTeamID).Only(ctx)
	if ent.IsNotFound(err) {
		return detail, ErrSignInRequired
	}
	if err != nil {
		return detail, err
	}
	row, err := s.client.Snapshot.Query().
		Where(snapshot.IDEQ(snapshotID), snapshot.StateEQ(snapshot.StateClosed)).Only(ctx)
	if ent.IsNotFound(err) {
		return detail, ErrNotPublished
	}
	if err != nil {
		return detail, err
	}
	question, ok := csatQuestion(row, key)
	if !ok {
		return detail, ErrCSATItemNotFound
	}
	responses, err := s.csatResponses(ctx, row.ID)
	if err != nil {
		return detail, err
	}
	current := publishedSnapshot{row: row, responses: responses}
	detail.Snapshot = Snapshot{ID: row.ID, SendDate: row.SendDate}
	detail.Key, detail.Name, detail.Description = key, question.Name, question.SurveyItem

	ratings := csatRatings(responses)[key]
	if score := scoring.CSAT(ratings); !score.Suppressed {
		detail.Score = &PublishedScore{Value: score.Value, SampleSize: score.SampleSize}
	}
	detail.Distribution = distribution(ratings)
	if share, ok := scoring.NotApplicableShare(ratings); ok {
		detail.NotApplicable = &share
	}

	older, err := s.client.Snapshot.Query().Where(
		snapshot.StateEQ(snapshot.StateClosed),
		snapshot.Or(
			snapshot.SendDateLT(row.SendDate),
			snapshot.And(snapshot.SendDateEQ(row.SendDate), snapshot.IDLT(row.ID)),
		),
	).Order(ent.Desc(snapshot.FieldSendDate, snapshot.FieldID)).All(ctx)
	if err != nil {
		return detail, err
	}
	var baseline *publishedSnapshot
	for _, candidate := range older {
		if _, ok := csatQuestion(candidate, key); !ok {
			continue
		}
		previous, err := s.csatResponses(ctx, candidate.ID)
		if err != nil {
			return detail, err
		}
		baseline = &publishedSnapshot{row: candidate, responses: previous}
		detail.BreakdownBaseline = &Snapshot{ID: candidate.ID, SendDate: candidate.SendDate}
		break
	}
	rating := func(resp *ent.Response) (int, bool) {
		value, ok := resp.CsatRatings[key]
		return value, ok
	}
	if detail.Breakdowns, err = s.breakdowns(ctx, current, baseline, rating, nil); err != nil {
		return detail, err
	}

	visible, err := s.csatCommentVisibility(ctx, caller.TeamID)
	if err != nil {
		return detail, err
	}
	for _, resp := range responses {
		if comment, ok := visible(resp, key); ok {
			detail.Comments = append(detail.Comments, Comment{Key: question.Key, Question: question.Name, Author: resp.Edges.Respondent.PersonName, Text: comment.Comment})
		}
	}
	return detail, nil
}
