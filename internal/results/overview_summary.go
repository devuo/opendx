package results

import (
	"context"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
	"github.com/devuo/opendx/internal/survey"
)

type SnapshotSummary struct {
	Snapshot
	ClosedOn        time.Time
	ExperienceIndex *float64
	Participation   ResponseRate
}

type OverviewSummary struct {
	// History is newest first.
	History        []SnapshotSummary
	TopVotes       []VotedDriver
	TopVotesHidden bool
}

type TeamSummary struct {
	ExperienceIndex *float64
	Participation   ResponseRate
}

type TeamOverview struct {
	CurrentID         int
	PreviousDate      time.Time
	Current, Previous map[int]TeamSummary
}

// OverviewSummary reads the headline results and their bounded history.
func (s *Service) OverviewSummary(ctx context.Context, callerID, limit int, includeVotes bool) (OverviewSummary, error) {
	if err := s.checkCaller(ctx, callerID); err != nil {
		return OverviewSummary{}, err
	}
	rows, err := s.summarySnapshots(ctx, limit, includeVotes)
	if err != nil {
		return OverviewSummary{}, err
	}
	var out OverviewSummary
	for _, row := range rows {
		var responses []*ent.Response
		for _, r := range row.Edges.Respondents {
			if r.Edges.Response != nil {
				responses = append(responses, r.Edges.Response)
			}
		}
		point := SnapshotSummary{
			Snapshot:        Snapshot{ID: row.ID, SendDate: row.SendDate},
			ExperienceIndex: summaryIndex(row.Questions, responses),
			Participation:   publishedParticipation(len(responses), len(row.Edges.Respondents)),
		}
		if row.ClosedAt != nil {
			point.ClosedOn = *row.ClosedAt
		} else {
			point.ClosedOn = survey.SnapshotDeadline(row.SendDate, row.Weeks)
		}
		out.History = append(out.History, point)
		if len(out.History) == 1 && includeVotes {
			out.TopVotes, out.TopVotesHidden = publishedTopVotes(row.Questions, responses)
		}
	}
	return out, nil
}

// OverviewTeams batches published Participation and Experience Index by Team
// for the two newest closed Snapshots. Team membership comes from the
// Respondents frozen at send time, aggregated over the current Team tree.
func (s *Service) OverviewTeams(ctx context.Context, callerID int) (TeamOverview, error) {
	if err := s.checkCaller(ctx, callerID); err != nil {
		return TeamOverview{}, err
	}
	rows, err := s.summarySnapshots(ctx, 2, false)
	if err != nil || len(rows) == 0 {
		return TeamOverview{}, err
	}
	teams, err := s.client.Team.Query().All(ctx)
	if err != nil {
		return TeamOverview{}, err
	}
	out := TeamOverview{CurrentID: rows[0].ID, Current: summarizeTeams(rows[0], teams)}
	if len(rows) == 2 {
		out.PreviousDate = rows[1].SendDate
		out.Previous = summarizeTeams(rows[1], teams)
	}
	return out, nil
}

func (s *Service) summarySnapshots(ctx context.Context, limit int, votes bool) ([]*ent.Snapshot, error) {
	fields := []string{response.FieldDriverRatings}
	if votes {
		fields = append(fields, response.FieldDriverVotes)
	}
	return s.client.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateClosed)).
		Order(ent.Desc(snapshot.FieldSendDate, snapshot.FieldID)).Limit(limit).
		WithRespondents(func(q *ent.RespondentQuery) {
			q.Select(respondent.FieldTeamID).
				WithResponse(func(q *ent.ResponseQuery) { q.Select(fields...) })
		}).All(ctx)
}

func summarizeTeams(row *ent.Snapshot, teams []*ent.Team) map[int]TeamSummary {
	type cohort struct {
		total     int
		responses []*ent.Response
	}
	parents := make(map[int]int, len(teams))
	for _, team := range teams {
		parents[team.ID] = 0
		if team.ParentID != nil {
			parents[team.ID] = *team.ParentID
		}
	}
	cohorts := make(map[int]*cohort)
	for _, r := range row.Edges.Respondents {
		for id := r.TeamID; id != 0; id = parents[id] {
			if _, exists := parents[id]; !exists {
				break
			}
			c := cohorts[id]
			if c == nil {
				c = &cohort{}
				cohorts[id] = c
			}
			c.total++
			if resp := r.Edges.Response; resp != nil {
				c.responses = append(c.responses, resp)
			}
		}
	}
	out := make(map[int]TeamSummary, len(cohorts))
	for id, c := range cohorts {
		summary := TeamSummary{Participation: publishedParticipation(len(c.responses), c.total)}
		if !summary.Participation.Hidden {
			summary.ExperienceIndex = summaryIndex(row.Questions, c.responses)
		}
		out[id] = summary
	}
	return out
}

func summaryIndex(questions []schema.SnapshotQuestion, responses []*ent.Response) *float64 {
	ratings := driverRatings(responses)
	var scores []scoring.Score
	for _, question := range questions {
		if question.Kind == "driver" {
			scores = append(scores, scoring.Driver(ratings[question.Key]))
		}
	}
	if value, ok := scoring.ExperienceIndex(scores); ok {
		return &value
	}
	return nil
}
