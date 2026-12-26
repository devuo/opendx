package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/nudge"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/notification"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/survey"
	"github.com/prometheus/client_golang/prometheus"
)

func deliverScheduledNotifications(ctx context.Context, client *ent.Client, surveys *survey.Service, workspace slack.Client, baseURL string, clk clock.Clock, sent *prometheus.CounterVec, log *slog.Logger) error {
	// The pass plans for the moment it starts. Each attempt is stamped when it
	// is claimed, since Slack calls can make a pass run long.
	now := clk.Now()
	settings, err := surveys.ReminderSettings(ctx)
	if err != nil {
		return err
	}
	// Plan Open first so the current Snapshot supplies the survey link and
	// any Nudge sender when both Snapshots have something due for a Person.
	snapshots, err := client.Snapshot.Query().Where(snapshot.StateIn(snapshot.StateOpen, snapshot.StateDraft), snapshot.RescheduleRequired(false)).
		Order(ent.Desc(snapshot.FieldState)).All(ctx)
	if err != nil {
		return err
	}
	var groups [][]scheduledNotification
	groupByDelivery := make(map[notification.Delivery]int)

	for _, active := range snapshots {
		planned, err := planSnapshotNotifications(ctx, client, active, settings, now)
		if err != nil {
			return err
		}
		for _, item := range planned {
			index, exists := groupByDelivery[item.due.Delivery]
			if !exists {
				index = len(groups)
				groupByDelivery[item.due.Delivery] = index
				groups = append(groups, nil)
			}
			groups[index] = append(groups[index], item)
		}
	}
	for _, group := range groups {
		// Once a claim sees a closed or rescheduled Snapshot, avoid opening
		// the remaining DMs for it. Keep any valid part of a shared DM.
		group = slices.DeleteFunc(group, func(item scheduledNotification) bool { return item.snapshot.stale })
		if len(group) == 0 {
			continue
		}
		channel, err := workspace.OpenDM(ctx, group[0].due.Recipient)
		if errors.Is(err, slack.ErrRateLimited) {
			return err
		}
		if err != nil {
			log.ErrorContext(ctx, "opening scheduled Notification DM failed", "error", err)
			continue
		}
		err = surveys.WithCloseGuard(ctx, func(ctx context.Context) error {
			deliveries, surveyLink, err := claimScheduledDeliveries(ctx, client, surveys, settings, group, clk.Now())
			if err != nil {
				return err
			}
			if len(deliveries) == 0 {
				return nil
			}
			first := deliveries[0]
			message := notificationMessage(first, baseURL)
			if !surveyLink {
				message.Action = nil
			}
			if len(deliveries) > 1 {
				if first.Kind == notificationdelivery.KindReminder {
					message.SenderName = deliveries[1].SenderName
					message.SenderAvatarURL = deliveries[1].SenderAvatarURL
				}
				for _, delivery := range deliveries[1:] {
					message.Text += "\n\n" + delivery.Text
				}
			}
			return postClaimed(ctx, client, workspace, channel, message, deliveries, sent, log)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Shared across the Notifications planned for this Snapshot in one pass.
type scheduledSnapshot struct {
	*ent.Snapshot
	stale bool
}

type scheduledNotification struct {
	snapshot     *scheduledSnapshot
	due          notification.RoleDelivery
	plannedNudge bool
	role         *ent.Person
}

func planSnapshotNotifications(ctx context.Context, client *ent.Client, active *ent.Snapshot, settings notification.Settings, now time.Time) ([]scheduledNotification, error) {
	isOpen := active.State == snapshot.StateOpen
	deliveries, err := client.NotificationDelivery.Query().Where(notificationdelivery.SnapshotIDEQ(active.ID)).All(ctx)
	if err != nil {
		return nil, err
	}
	input := notification.RoleInput{
		PlanInput: notification.PlanInput{
			Now: now, Open: isOpen, SendDate: active.SendDate, Deadline: survey.SnapshotDeadline(active.SendDate, active.Weeks),
			Settings: settings, KickoffAttempts: make(map[string]time.Time),
			AlreadyAttempted: make(map[notification.Delivery]bool),
		},
		OverdueAttempted: make(map[string]bool),
	}
	if !isOpen && settings.PreSnapshotEnabled {
		input.HasPrevious, err = client.Snapshot.Query().Where(snapshot.StateIn(snapshot.StateOpen, snapshot.StateClosed),
			snapshot.SendDateLT(active.SendDate)).Exist(ctx)
		if err != nil {
			return nil, err
		}
	}
	pendingKickoffs := make(map[string]bool)
	for _, delivery := range deliveries {
		if delivery.TeamOverdue {
			input.OverdueAttempted[delivery.Recipient] = true
		}
		if delivery.LocalDay != "" {
			input.AlreadyAttempted[notification.Delivery{Recipient: delivery.Recipient, Day: delivery.LocalDay}] = true
		} else if !delivery.Attempted {
			pendingKickoffs[delivery.Recipient] = true
		} else if delivery.AttemptedAt != nil {
			input.KickoffAttempts[delivery.Recipient] = *delivery.AttemptedAt
		}
	}
	teamCounts := make(map[int]notification.Participation)
	if isOpen {
		rows, err := client.Nudge.Query().Where(nudge.SnapshotIDEQ(active.ID)).All(ctx)
		if err != nil {
			return nil, err
		}
		input.NudgeDays = make(map[string]bool, len(rows))
		for _, row := range rows {
			input.NudgeDays[row.Day] = true
		}
		respondents, err := active.QueryRespondents().WithPerson().WithResponse().
			Order(ent.Asc(respondent.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range respondents {
			p := r.Edges.Person
			finished := r.Edges.Response != nil
			count := teamCounts[r.TeamID]
			count.Total++
			input.Organization.Total++
			if finished {
				count.Completed++
				input.Organization.Completed++
			}
			teamCounts[r.TeamID] = count
			if !p.Deactivated && !pendingKickoffs[p.SlackUserID] {
				input.Respondents = append(input.Respondents, notification.Respondent{
					Recipient: p.SlackUserID, Timezone: p.Timezone, Responded: finished,
				})
			}
		}
	}
	roles := make(map[string]*ent.Person)
	recipients, err := client.Person.Query().Where(person.DeactivatedEQ(false),
		person.Or(person.AdminEQ(true), person.HasLedTeams())).WithLedTeams(orderLedTeams).Order(ent.Asc(person.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range recipients {
		if pendingKickoffs[p.SlackUserID] {
			continue
		}
		roles[p.SlackUserID] = p
		recipient := notification.RoleRecipient{Recipient: p.SlackUserID, Timezone: p.Timezone, Admin: p.Admin}
		for _, team := range p.Edges.LedTeams {
			count := teamCounts[team.ID]
			count.Name = team.Name
			recipient.Teams = append(recipient.Teams, count)
		}
		input.Recipients = append(input.Recipients, recipient)
	}
	plan := &scheduledSnapshot{Snapshot: active}
	var planned []scheduledNotification
	for _, due := range notification.PlanNotifications(input) {
		planned = append(planned, scheduledNotification{snapshot: plan, due: due, role: roles[due.Recipient], plannedNudge: input.NudgeDays[due.Day]})
	}
	return planned, nil
}

func orderLedTeams(q *ent.TeamQuery) { q.Order(ent.Asc("id")) }

func sameRole(planned, current *ent.Person) bool {
	return planned.Admin == current.Admin && slices.EqualFunc(planned.Edges.LedTeams, current.Edges.LedTeams, func(a, b *ent.Team) bool {
		return a.ID == b.ID && a.Name == b.Name
	})
}

var errReplanScheduledNotification = errors.New("scheduled Notification changed during delivery")

// Claim after opening the DM. Cancellation, Responses and Snapshot close
// can race with planning while the scheduler waits on Slack.
func claimScheduledDeliveries(ctx context.Context, client *ent.Client, surveys *survey.Service, settings notification.Settings, group []scheduledNotification, now time.Time) ([]*ent.NotificationDelivery, bool, error) {
	tx, err := client.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	ctx = ent.NewTxContext(ctx, tx)
	// Never send stale progress to a former Team lead or Admin. Recheck
	// the entire combined DM, even if it carries no survey link.
	first := group[0].due
	q := tx.Person.Query().Where(person.SlackUserIDEQ(first.Recipient), person.DeactivatedEQ(false))
	if slices.ContainsFunc(group, func(item scheduledNotification) bool { return item.role != nil }) {
		q.WithLedTeams(orderLedTeams)
	}
	recipient, err := q.Only(ctx)
	if ent.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !first.InDeliveryWindow(now, recipient.Timezone, settings) {
		return nil, false, nil
	}
	for _, item := range group {
		if item.role != nil && !sameRole(item.role, recipient) {
			return nil, false, nil
		}
	}
	current, err := surveys.ReminderSettings(ctx)
	if err != nil || current != settings {
		return nil, false, err
	}

	var name, avatar string
	if slices.ContainsFunc(group, func(item scheduledNotification) bool {
		return item.due.Kind != string(notificationdelivery.KindReminder)
	}) {
		messages, err := surveys.LifecycleMessages(ctx)
		if err != nil {
			return nil, false, err
		}
		if messages.Sender != "" {
			sender, err := tx.Person.Query().Where(person.SlackUserIDEQ(messages.Sender), person.DeactivatedEQ(false)).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return nil, false, err
			}
			if sender != nil {
				name, avatar = sender.Name, sender.AvatarURL
			}
		}
	}

	var deliveries []*ent.NotificationDelivery
	var surveyLink bool
	for _, item := range group {
		delivery, link, err := claimScheduledDelivery(ctx, tx, item, name, avatar, now)
		if errors.Is(err, errReplanScheduledNotification) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if delivery != nil {
			deliveries = append(deliveries, delivery)
			surveyLink = surveyLink || link
		}
	}
	// Record both Snapshots' delivery attempts before posting the shared DM.
	return deliveries, surveyLink, tx.Commit()
}

func claimScheduledDelivery(ctx context.Context, tx *ent.Tx, item scheduledNotification, name, avatar string, now time.Time) (*ent.NotificationDelivery, bool, error) {
	active, due := item.snapshot, item.due
	current, err := tx.Snapshot.Query().Where(snapshot.IDEQ(active.ID), snapshot.StateEQ(active.State),
		snapshot.SendDateEQ(active.SendDate), snapshot.WeeksEQ(active.Weeks), snapshot.RescheduleRequired(false)).Exist(ctx)
	if err != nil {
		return nil, false, err
	}
	if !current {
		active.stale = true
		return nil, false, nil
	}
	kind := notificationdelivery.Kind(due.Kind)
	message := due.Text
	teamOverdue := kind == notificationdelivery.KindTeamOverdue
	if kind == notificationdelivery.KindReminder {
		name, avatar = "", ""
	}
	if due.Survey {
		r, err := tx.Respondent.Query().Where(respondent.SnapshotIDEQ(active.ID),
			respondent.HasPersonWith(person.SlackUserIDEQ(due.Recipient), person.DeactivatedEQ(false)),
			respondent.Not(respondent.HasResponse())).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			due.Survey = false
		case err != nil:
			return nil, false, err
		default:
			n, err := tx.Nudge.Query().Where(nudge.SnapshotIDEQ(active.ID), nudge.DayEQ(due.Day)).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return nil, false, err
			}
			if n == nil && item.plannedNudge {
				// Replan the whole DM after cancellation so its Notifications
				// still travel together on the next tick.
				return nil, false, errReplanScheduledNotification
			}
			if n != nil {
				senderID, text, err := nudgeMessage(ctx, r, n)
				if err != nil {
					return nil, false, err
				}
				sender, err := tx.Person.Query().Where(person.SlackUserIDEQ(senderID), person.DeactivatedEQ(false)).Only(ctx)
				switch {
				case ent.IsNotFound(err):
					// An inactive sender invalidates the Nudge only.
					due.Survey = false
				case err != nil:
					return nil, false, err
				default:
					message = strings.TrimSuffix(message, notification.ReminderText) + text
					kind = notificationdelivery.KindNudge
					name, avatar = sender.Name, sender.AvatarURL
				}
			}
		}
		if !due.Survey {
			if kind == notificationdelivery.KindReminder {
				return nil, false, nil
			}
			message = strings.TrimSuffix(message, "\n\n"+notification.ReminderText)
		}
	}
	// Claim before posting so a restart or an ambiguous Slack response
	// can't result in a second post for the same recipient and local day.
	delivery, err := tx.NotificationDelivery.Create().SetSnapshotID(active.ID).
		SetKind(kind).SetRecipient(due.Recipient).SetLocalDay(due.Day).SetTeamOverdue(teamOverdue).
		SetText(message).SetSenderName(name).SetSenderAvatarURL(avatar).SetAttempted(true).SetAttemptedAt(now).SetStatus("uncertain").Save(ctx)
	if err != nil {
		return nil, false, err
	}
	return delivery, due.Survey, nil
}

func nudgeMessage(ctx context.Context, r *ent.Respondent, n *ent.Nudge) (sender, message string, err error) {
	var attributes map[string]string
	for _, rule := range n.Overrides {
		if rule.TeamID != 0 {
			if r.TeamID == rule.TeamID {
				return rule.Sender, rule.Message, nil
			}
			continue
		}
		if attributes == nil {
			rows, err := r.QueryPerson().QueryHrAttributes().All(ctx)
			if err != nil {
				return "", "", err
			}
			attributes = make(map[string]string, len(rows))
			for _, row := range rows {
				attributes[row.Key] = row.Value
			}
		}
		if attributes[rule.Key] == rule.Value {
			return rule.Sender, rule.Message, nil
		}
	}
	return n.Sender, n.Message, nil
}
