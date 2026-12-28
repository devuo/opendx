package survey

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/scoring"
)

var ErrSnapshotSchedule = errors.New("Choose a Monday send date on or after today (UTC) and a window of 1 or 2 weeks.")

const SnapshotDateLayout = time.DateOnly

type SnapshotTiming struct {
	SendDate, Deadline   time.Time
	Weeks, DaysRemaining int
	RescheduleRequired   bool
}

func snapshotTiming(row *ent.Snapshot, now time.Time) SnapshotTiming {
	days := int(row.SendDate.Sub(calendarDay(now)).Hours() / 24)
	return SnapshotTiming{
		SendDate:           row.SendDate,
		RescheduleRequired: row.RescheduleRequired,
		Deadline:           SnapshotDeadline(row.SendDate, row.Weeks),
		Weeks:              row.Weeks,
		DaysRemaining:      max(0, days),
	}
}

func SnapshotDeadline(sendDate time.Time, weeks int) time.Time {
	return sendDate.AddDate(0, 0, weeks*7-3)
}

func calendarDay(now time.Time) time.Time { return now.UTC().Truncate(24 * time.Hour) }

func (s *Service) DraftTiming(ctx context.Context, now time.Time) (*SnapshotTiming, error) {
	row, err := db.Client(ctx, s.ent).Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateDraft)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	timing := snapshotTiming(row, now)
	return &timing, nil
}

func (s *Service) ScheduleSnapshot(ctx context.Context, date string, weeks int, now time.Time) error {
	sendDate, err := time.Parse(SnapshotDateLayout, date)
	if err != nil || sendDate.Weekday() != time.Monday || sendDate.Before(calendarDay(now)) || weeks < 1 || weeks > 2 {
		return ErrSnapshotSchedule
	}
	return s.withTx(ctx, func(tx *ent.Tx) error {
		n, err := eligiblePeople(tx.Client()).Count(ctx)
		if err != nil {
			return err
		}
		if n < scoring.MinimumGroupSize {
			return ErrInsufficientPopulation
		}
		draft, err := tx.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateDraft)).Only(ctx)
		if ent.IsNotFound(err) {
			return tx.Snapshot.Create().SetSendDate(sendDate).SetWeeks(weeks).Exec(ctx)
		}
		if err != nil {
			return err
		}
		return draft.Update().SetRescheduleRequired(false).SetSendDate(sendDate).SetWeeks(weeks).Exec(ctx)
	})
}

// OpenDueSnapshot freezes the due Draft and opens it in a single transaction.
// A due Draft stays scheduled until the current Open Snapshot closes.
func (s *Service) OpenDueSnapshot(ctx context.Context, now time.Time) error {
	due := db.Client(ctx, s.ent).Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateDraft), snapshot.RescheduleRequired(false), snapshot.SendDateLTE(calendarDay(now)))
	exists, err := due.Exist(ctx)
	if err != nil || !exists {
		return err
	}
	return s.withTx(ctx, func(tx *ent.Tx) error {
		open, err := tx.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateOpen)).Exist(ctx)
		if err != nil || open {
			return err
		}
		row, err := tx.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateDraft), snapshot.RescheduleRequired(false), snapshot.SendDateLTE(calendarDay(now))).Only(ctx)
		if ent.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		// Downtime or an earlier Open Snapshot can consume the whole window.
		// Never invite Respondents to a Snapshot whose deadline has passed.
		if calendarDay(now).After(SnapshotDeadline(row.SendDate, row.Weeks)) {
			return row.Update().SetRescheduleRequired(true).Exec(ctx)
		}
		population, err := snapshotPopulation(ctx, tx.Client())
		if err != nil {
			return err
		}
		if len(population) < scoring.MinimumGroupSize {
			// Persist the pause so a later Slack sync cannot trigger an unexpected kickoff.
			return row.Update().SetRescheduleRequired(true).Exec(ctx)
		}
		questions, err := SnapshotQuestions(ctx, tx.Client())
		if err != nil {
			return err
		}
		for _, p := range population {
			err := tx.Respondent.Create().SetSnapshotID(row.ID).SetPersonID(p.PersonID).
				SetPersonName(p.PersonName).SetTeamID(p.TeamID).SetTeamName(p.TeamName).Exec(ctx)
			if err != nil {
				return err
			}
		}
		if err := queueLifecycleNotifications(ctx, tx, row.ID, notificationdelivery.KindKickoff); err != nil {
			return err
		}
		return row.Update().SetQuestions(questions).SetState(snapshot.StateOpen).Exec(ctx)
	})
}

type FrozenSnapshot struct {
	ID          int
	State       string
	CloseReason CloseReason
	ClosedAt    *time.Time
	Timing      SnapshotTiming
	Questions   []schema.SnapshotQuestion
	Population  []PopulationEntry
	Responses   ResponseCount
	ByTeam      []TeamResponseCount
}

func (s FrozenSnapshot) CanClose() bool { return s.CloseReason != "" }

type ResponseCount struct {
	Finished int
	Total    int
}

type TeamResponseCount struct {
	ID   int
	Name string
	ResponseCount
}

// LatestSnapshot returns the latest Snapshot that has opened and its frozen configuration.
func (s *Service) LatestSnapshot(ctx context.Context, now time.Time) (*FrozenSnapshot, error) {
	row, err := db.Client(ctx, s.ent).Snapshot.Query().Where(snapshot.StateNEQ(snapshot.StateDraft)).
		Order(ent.Desc(snapshot.FieldID)).
		WithRespondents(func(q *ent.RespondentQuery) {
			q.Order(ent.Asc(respondent.FieldPersonName, respondent.FieldPersonID)).
				WithResponse(func(q *ent.ResponseQuery) { q.Select(response.FieldID) })
		}).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	timing := snapshotTiming(row, now)
	result := &FrozenSnapshot{
		ID: row.ID, ClosedAt: row.ClosedAt, State: string(row.State), Timing: timing, Questions: row.Questions,
	}
	teamIndexes := make(map[int]int)
	for _, r := range row.Edges.Respondents {
		result.Population = append(result.Population, PopulationEntry{
			PersonID: r.PersonID, TeamID: r.TeamID, PersonName: r.PersonName, TeamName: r.TeamName,
		})
		if row.State != snapshot.StateOpen {
			continue
		}
		index, exists := teamIndexes[r.TeamID]
		if !exists {
			index = len(result.ByTeam)
			teamIndexes[r.TeamID] = index
			result.ByTeam = append(result.ByTeam, TeamResponseCount{ID: r.TeamID, Name: r.TeamName})
		}
		team := &result.ByTeam[index]
		team.Total++
		result.Responses.Total++
		if r.Edges.Response != nil {
			team.Finished++
			result.Responses.Finished++
		}
	}
	if row.State == snapshot.StateOpen {
		result.CloseReason = timing.closeReason(now, result.Responses)
	}
	slices.SortStableFunc(result.ByTeam, func(a, b TeamResponseCount) int { return cmp.Compare(a.Name, b.Name) })
	return result, nil
}

var (
	ErrSnapshotNotOpen = errors.New("Only an Open Snapshot can be closed.")
	ErrSnapshotTooSoon = errors.New("The Snapshot can be closed after 5 working days or when Participation reaches 90%.")
)

func (s FrozenSnapshot) ClosedOn() time.Time {
	if s.ClosedAt != nil {
		return *s.ClosedAt
	}
	return s.Timing.Deadline
}

// EarliestCloseDate is the Saturday after the Monday send date.
func (t SnapshotTiming) EarliestCloseDate() time.Time {
	return t.SendDate.AddDate(0, 0, earliestCloseWorkingDays)
}

type CloseReason string

const (
	closeAfterFiveWorkingDays  CloseReason = "5 working days have passed."
	closeAtNinetyPercent       CloseReason = "Participation has reached 90%."
	earliestCloseWorkingDays               = 5
	earliestCloseParticipation             = 90
)

func (t SnapshotTiming) closeReason(now time.Time, responses ResponseCount) CloseReason {
	if !calendarDay(now).Before(t.EarliestCloseDate()) {
		return closeAfterFiveWorkingDays
	}
	if responses.Total > 0 && 100*responses.Finished >= earliestCloseParticipation*responses.Total {
		return closeAtNinetyPercent
	}
	return ""
}

type closeGuardKey struct{}

// WithCloseGuard serializes the final delivery check and post of one message
// with Snapshot close in our single process. Acquire it before opening any
// transaction, including web and MCP audit transactions. OpenDM runs outside
// the guard, and the delivery claim must commit before contacting Slack.
func (s *Service) WithCloseGuard(ctx context.Context, work func(context.Context) error) error {
	if ctx.Value(closeGuardKey{}) == s {
		return work(ctx)
	}
	if ent.TxFromContext(ctx) != nil {
		return errors.New("acquire the Snapshot close guard before starting the transaction")
	}
	select {
	case s.closeGuard <- struct{}{}:
		defer func() { <-s.closeGuard }()
		return work(context.WithValue(ctx, closeGuardKey{}, s))
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) withClosingTx(ctx context.Context, work func(*ent.Tx) error) error {
	return s.WithCloseGuard(ctx, func(ctx context.Context) error {
		return s.withTx(ctx, work)
	})
}

// CloseSnapshot closes the specified Open Snapshot once it is eligible.
func (s *Service) CloseSnapshot(ctx context.Context, id int, now time.Time) error {
	return s.withClosingTx(ctx, func(tx *ent.Tx) error {
		row, err := tx.Snapshot.Query().Where(snapshot.IDEQ(id), snapshot.StateEQ(snapshot.StateOpen)).Only(ctx)
		if ent.IsNotFound(err) {
			return ErrSnapshotNotOpen
		}
		if err != nil {
			return err
		}
		timing := snapshotTiming(row, now)
		if timing.closeReason(now, ResponseCount{}) == "" {
			respondents := tx.Respondent.Query().Where(respondent.SnapshotIDEQ(row.ID))
			total, err := respondents.Clone().Count(ctx)
			if err != nil {
				return err
			}
			finished, err := respondents.Where(respondent.HasResponse()).Count(ctx)
			if err != nil {
				return err
			}
			if timing.closeReason(now, ResponseCount{Finished: finished, Total: total}) == "" {
				return ErrSnapshotTooSoon
			}
		}
		return closeSnapshot(ctx, tx, row.ID, now)
	})
}

func closeSnapshot(ctx context.Context, tx *ent.Tx, id int, now time.Time) error {
	// Expire pending kickoffs in the same commit that publishes results.
	if _, err := tx.NotificationDelivery.Update().Where(
		notificationdelivery.SnapshotIDEQ(id), notificationdelivery.KindEQ(notificationdelivery.KindKickoff),
		notificationdelivery.AttemptedEQ(false), notificationdelivery.StatusEQ(""),
	).SetStatus("expired").Save(ctx); err != nil {
		return err
	}
	if err := queueLifecycleNotifications(ctx, tx, id, notificationdelivery.KindClose); err != nil {
		return err
	}
	return tx.Snapshot.UpdateOneID(id).SetState(snapshot.StateClosed).SetClosedAt(now.UTC()).Exec(ctx)
}
