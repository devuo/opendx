package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/survey"
	"github.com/prometheus/client_golang/prometheus"
)

// Older releases left pending kickoffs behind when closing a Snapshot.
// Reconcile before starting the scheduler so even a failed OpenDM cannot
// keep those kickoffs in the queue.
func expireOldKickoffs(ctx context.Context, client *ent.Client) error {
	open, err := client.Snapshot.Query().Where(snapshot.StateEQ(snapshot.StateOpen)).IDs(ctx)
	if err != nil {
		return err
	}
	expire := client.NotificationDelivery.Update().Where(
		notificationdelivery.KindEQ(notificationdelivery.KindKickoff),
		notificationdelivery.AttemptedEQ(false), notificationdelivery.StatusEQ(""),
	)
	if len(open) > 0 {
		expire.Where(notificationdelivery.SnapshotIDNotIn(open...))
	}
	return expire.SetStatus("expired").Exec(ctx)
}

func deliverLifecycleNotifications(ctx context.Context, client *ent.Client, surveys *survey.Service, workspace slack.Client, baseURL string, clk clock.Clock, sent *prometheus.CounterVec, log *slog.Logger) error {
	pending, err := client.NotificationDelivery.Query().
		Where(notificationdelivery.AttemptedEQ(false), notificationdelivery.StatusEQ("")).Order(ent.Asc(notificationdelivery.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	// Resolve presentation data before claiming a delivery. A lookup failure
	// must leave it safe to retry. Only one Snapshot can be open at a time.
	var current *ent.Snapshot
	var deadline string
	names := make(map[string]string)
	var expiredSnapshot int
	for _, delivery := range pending {
		if delivery.Kind == notificationdelivery.KindKickoff && delivery.SnapshotID == expiredSnapshot {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		message := notificationMessage(delivery, baseURL)
		if current == nil || delivery.SnapshotID != current.ID {
			current, err = client.Snapshot.Get(ctx, delivery.SnapshotID)
			if err != nil {
				return err
			}
			if delivery.Kind == notificationdelivery.KindKickoff {
				people, err := client.Respondent.Query().Where(respondent.SnapshotIDEQ(current.ID)).QueryPerson().Select(person.FieldSlackUserID, person.FieldName).All(ctx)
				if err != nil {
					return err
				}
				for _, p := range people {
					names[p.SlackUserID] = p.Name
				}
				deadline = survey.KickoffContext(survey.SnapshotDeadline(current.SendDate, current.Weeks))
			}
		}
		if delivery.Kind == notificationdelivery.KindClose {
			message.Title = survey.CloseTitle + " · " + current.SendDate.Format("January 2, 2006")
		} else {
			message.Title = survey.KickoffTitle(names[delivery.Recipient])
			message.Context = deadline
		}
		channel, err := workspace.OpenDM(ctx, delivery.Recipient)
		if errors.Is(err, slack.ErrRateLimited) {
			return err
		}
		if err != nil {
			log.ErrorContext(ctx, "opening Notification DM failed", "delivery_id", delivery.ID, "error", err)
			continue
		}
		post := func(ctx context.Context) error {
			// Closing expires pending kickoffs atomically. Claim only if this
			// row is still pending after the DM opened. A crash or lost response
			// leaves the durable attempt uncertain and must not trigger a retry.
			n, err := client.NotificationDelivery.Update().Where(
				notificationdelivery.IDEQ(delivery.ID), notificationdelivery.AttemptedEQ(false),
				notificationdelivery.StatusEQ(""),
			).SetAttempted(true).SetAttemptedAt(clk.Now()).SetStatus("uncertain").Save(ctx)
			if err != nil {
				return err
			}
			if n == 0 {
				expiredSnapshot = delivery.SnapshotID
				return nil
			}
			return postClaimed(ctx, client, workspace, channel, message, []*ent.NotificationDelivery{delivery}, sent, log)
		}
		if delivery.Kind == notificationdelivery.KindKickoff {
			err = surveys.WithCloseGuard(ctx, post)
		} else {
			err = post(ctx)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// postClaimed sends one DM for one or more already committed attempts.
// A definite rate limit permits retry. A scheduled DM must be replanned,
// whereas a lifecycle DM already has a durable queue entry.
func postClaimed(ctx context.Context, client *ent.Client, workspace slack.Client, channel string, message slack.Message, deliveries []*ent.NotificationDelivery, sent *prometheus.CounterVec, log *slog.Logger) error {
	first := deliveries[0]
	ids := make([]int, 0, len(deliveries))
	for _, d := range deliveries {
		ids = append(ids, d.ID)
	}
	err := workspace.PostMessage(ctx, channel, message)
	if errors.Is(err, slack.ErrRateLimited) {
		if first.Kind == notificationdelivery.KindKickoff || first.Kind == notificationdelivery.KindClose {
			return errors.Join(err, first.Update().SetAttempted(false).ClearAttemptedAt().SetStatus("").Exec(ctx))
		}
		_, claimErr := client.NotificationDelivery.Delete().Where(notificationdelivery.IDIn(ids...)).Exec(ctx)
		return errors.Join(err, claimErr)
	}
	status := "sent"
	if err != nil {
		log.ErrorContext(ctx, "posting Notification failed", "delivery_id", first.ID, "error", err)
		if !errors.Is(err, slack.ErrRejected) {
			return nil // Ambiguous. Keep the uncertain state recorded at claim.
		}
		status = "failed"
	}
	if err := client.NotificationDelivery.Update().Where(notificationdelivery.IDIn(ids...)).SetStatus(status).Exec(ctx); err != nil {
		return err
	}
	if err == nil {
		sent.WithLabelValues(string(first.Kind)).Inc()
	}
	return nil
}

func notificationMessage(delivery *ent.NotificationDelivery, baseURL string) slack.Message {
	message := slack.Message{
		Text: delivery.Text, SenderName: delivery.SenderName, SenderAvatarURL: delivery.SenderAvatarURL,
		Action: &slack.LinkButton{Label: "Take survey", URL: fmt.Sprintf("%s/survey/%d", baseURL, delivery.SnapshotID)},
	}
	if delivery.Kind == notificationdelivery.KindClose {
		message.Context = survey.CloseContext
		message.Action = &slack.LinkButton{Label: "View results", URL: fmt.Sprintf("%s/results/%d", baseURL, delivery.SnapshotID)}
	}
	return message
}
