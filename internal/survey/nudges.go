package survey

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/nudge"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
)

var (
	ErrNudgeSnapshot        = errors.New("Nudges require an open Snapshot.")
	ErrNudgeDay             = errors.New("Choose a future weekday.")
	ErrNudgeSender          = errors.New("Choose an active Person as the sender.")
	ErrNudgeMessage         = errors.New("Enter a Nudge message.")
	ErrNudgeOverride        = errors.New("Choose a Team or enter an Attribute name and value for each override.")
	ErrNudgeDeliveryStarted = errors.New("Respondent messages have already started for that date.")
	ErrNudgeDuplicate       = errors.New("A Nudge is already scheduled for that date.")
)

func (s *Service) ScheduleNudge(ctx context.Context, now time.Time, day, sender, message string, overrides []schema.NudgeOverride) error {
	date, err := time.Parse(time.DateOnly, day)
	if err != nil || day <= now.UTC().Format(time.DateOnly) || date.Weekday() == time.Saturday || date.Weekday() == time.Sunday {
		return ErrNudgeDay
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return ErrNudgeMessage
	}
	return s.withTx(ctx, func(tx *ent.Tx) error {
		open, err := tx.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateOpen)).Only(ctx)
		if ent.IsNotFound(err) {
			return ErrNudgeSnapshot
		}
		if err != nil {
			return err
		}
		if !date.After(open.SendDate) {
			return ErrNudgeDay
		}
		senders := map[string]bool{sender: true}
		for i := range overrides {
			rule := &overrides[i]
			rule.Key = strings.TrimSpace(rule.Key)
			rule.Value = strings.TrimSpace(rule.Value)
			rule.Message = strings.TrimSpace(rule.Message)
			if rule.Message == "" {
				return ErrNudgeMessage
			}
			if rule.TeamID != 0 {
				if rule.Key != "" || rule.Value != "" {
					return ErrNudgeOverride
				}
				exists, err := open.QueryRespondents().Where(respondent.TeamIDEQ(rule.TeamID)).Exist(ctx)
				if err != nil {
					return err
				}
				if !exists {
					return ErrNudgeOverride
				}
			} else if rule.Key == "" || rule.Value == "" {
				return ErrNudgeOverride
			}
			senders[rule.Sender] = true
		}
		for id := range senders {
			active, err := tx.Person.Query().Where(person.SlackUserIDEQ(id), person.DeactivatedEQ(false)).Exist(ctx)
			if err != nil {
				return err
			}
			if !active {
				return ErrNudgeSender
			}
		}
		exists, err := tx.Nudge.Query().Where(nudge.SnapshotIDEQ(open.ID), nudge.DayEQ(day)).Exist(ctx)
		if err != nil {
			return err
		}
		if exists {
			return ErrNudgeDuplicate
		}
		// The planner reserves a single local-day slot for every scheduled DM,
		// including reminders combined with Admin or Team lead updates.
		started, err := tx.NotificationDelivery.Query().Where(
			notificationdelivery.SnapshotIDEQ(open.ID), notificationdelivery.LocalDayEQ(day)).Exist(ctx)
		if err != nil {
			return err
		}
		if started {
			return ErrNudgeDeliveryStarted
		}
		return tx.Nudge.Create().SetSnapshotID(open.ID).SetDay(day).SetSender(sender).SetMessage(message).SetOverrides(overrides).Exec(ctx)
	})
}

type NudgeTeam struct {
	ID   int
	Name string
}

type NudgeSchedule struct {
	Deadline time.Time
	Teams    []NudgeTeam
	Nudges   []*ent.Nudge
}

// NudgeSchedule returns the open Snapshot's scheduled Nudges and frozen Teams.
func (s *Service) NudgeSchedule(ctx context.Context) (*NudgeSchedule, error) {
	open, err := db.Client(ctx, s.ent).Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateOpen)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	nudges, err := db.Client(ctx, s.ent).Nudge.Query().Where(nudge.SnapshotIDEQ(open.ID)).Order(ent.Asc(nudge.FieldDay)).All(ctx)
	if err != nil {
		return nil, err
	}
	respondents, err := open.QueryRespondents().Select(respondent.FieldTeamID, respondent.FieldTeamName).All(ctx)
	if err != nil {
		return nil, err
	}
	teamNames := make(map[int]string)
	for _, r := range respondents {
		teamNames[r.TeamID] = r.TeamName
	}
	teams := make([]NudgeTeam, 0, len(teamNames))
	for id, name := range teamNames {
		teams = append(teams, NudgeTeam{ID: id, Name: name})
	}
	slices.SortFunc(teams, func(a, b NudgeTeam) int {
		if order := cmp.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return &NudgeSchedule{Deadline: SnapshotDeadline(open.SendDate, open.Weeks), Teams: teams, Nudges: nudges}, nil
}

// CancelNudge stops future deliveries for a Nudge on the open Snapshot.
func (s *Service) CancelNudge(ctx context.Context, id int) (bool, error) {
	count, err := db.Client(ctx, s.ent).Nudge.Delete().Where(nudge.IDEQ(id),
		nudge.HasSnapshotWith(snapshot.StateEQ(snapshot.StateOpen))).Exec(ctx)
	return count != 0, err
}
