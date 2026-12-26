package survey

import (
	"context"
	"slices"
	"time"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/snapshot"
)

// SendKind is a mass send: a message every Respondent, or every Person,
// gets in the same pass. Role-targeted Notifications are not mass sends.
type SendKind string

const (
	SendKickoff  SendKind = "kickoff"
	SendReminder SendKind = "reminder"
	SendNudge    SendKind = "nudge"
	SendClose    SendKind = "close"
)

// Send is one mass send: the confirmed messages of one kind for one Snapshot
// on one day. It never says who the recipients were, because a reminder's or
// a Nudge's recipients are the People who haven't answered.
type Send struct {
	Kind             SendKind
	SnapshotSendDate time.Time
	Recipients       int
	// Senders are the People the messages were sent on behalf of, if any.
	Senders []string
	// At is the latest attempt.
	At time.Time
}

// RecentSends returns the latest limit mass sends, newest first.
func (s *Service) RecentSends(ctx context.Context, limit int) ([]Send, error) {
	client := db.Client(ctx, s.ent)
	// Read timestamps through the driver's datetime decoder so Go can
	// compare instants even when their UTC offsets differ.
	rows, err := client.NotificationDelivery.Query().
		Where(
			notificationdelivery.StatusEQ("sent"), notificationdelivery.AttemptedAtNotNil(),
			notificationdelivery.KindIn(notificationdelivery.KindKickoff, notificationdelivery.KindReminder,
				notificationdelivery.KindNudge, notificationdelivery.KindClose),
		).
		Select(notificationdelivery.FieldSnapshotID, notificationdelivery.FieldKind,
			notificationdelivery.FieldLocalDay, notificationdelivery.FieldSenderName, notificationdelivery.FieldAttemptedAt).
		Order(ent.Asc(notificationdelivery.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	type key struct {
		snapshot int
		kind     notificationdelivery.Kind
		day      string
	}
	groups := make(map[key]*Send)
	var order []key
	sendDates := make(map[int]time.Time)
	for _, row := range rows {
		// Reminders and Nudges have a scheduled local day. Kickoff and
		// close use the date at the attempt's recorded offset.
		day := row.LocalDay
		if day == "" {
			day = row.AttemptedAt.Format(time.DateOnly)
		}
		k := key{row.SnapshotID, row.Kind, day}
		send, ok := groups[k]
		if !ok {
			send = &Send{Kind: SendKind(row.Kind)}
			groups[k] = send
			order = append(order, k)
			sendDates[row.SnapshotID] = time.Time{}
		}
		send.Recipients++
		if row.SenderName != "" && !slices.Contains(send.Senders, row.SenderName) {
			send.Senders = append(send.Senders, row.SenderName)
		}
		if row.AttemptedAt.After(send.At) {
			send.At = row.AttemptedAt.UTC()
		}
	}
	snapshotIDs := make([]int, 0, len(sendDates))
	for id := range sendDates {
		snapshotIDs = append(snapshotIDs, id)
	}
	snapshots, err := client.Snapshot.Query().Where(snapshot.IDIn(snapshotIDs...)).
		Select(snapshot.FieldSendDate).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, snap := range snapshots {
		sendDates[snap.ID] = snap.SendDate
	}

	out := make([]Send, 0, len(order))
	for _, k := range order {
		send := groups[k]
		send.SnapshotSendDate = sendDates[k.snapshot]
		slices.Sort(send.Senders)
		out = append(out, *send)
	}
	slices.SortStableFunc(out, func(a, b Send) int { return b.At.Compare(a.At) })
	return out[:min(limit, len(out))], nil
}

// DeliverySummary counts invitations and results DMs for one Snapshot. No
// recipient identities or survey data leave the database in this query.
type DeliverySummary struct {
	Invites, Results DeliveryCounts
}

type DeliveryCounts struct {
	Confirmed, Pending, Failed, Uncertain, Expired int
}

func (d DeliveryCounts) Total() int {
	return d.Confirmed + d.Pending + d.Failed + d.Uncertain + d.Expired
}

func (s *Service) DeliverySummary(ctx context.Context, id int) (DeliverySummary, error) {
	var summary DeliverySummary
	var rows []struct {
		Kind      notificationdelivery.Kind
		Status    string
		Attempted bool
		Count     int
	}
	err := db.Client(ctx, s.ent).NotificationDelivery.Query().
		Where(notificationdelivery.SnapshotIDEQ(id), notificationdelivery.KindIn(notificationdelivery.KindKickoff, notificationdelivery.KindClose)).
		GroupBy(notificationdelivery.FieldKind, notificationdelivery.FieldStatus, notificationdelivery.FieldAttempted).
		Aggregate(ent.Count()).Scan(ctx, &rows)
	if err != nil {
		return summary, err
	}
	for _, row := range rows {
		counts := &summary.Invites
		if row.Kind == notificationdelivery.KindClose {
			counts = &summary.Results
		}
		switch {
		case row.Status == "sent":
			counts.Confirmed += row.Count
		case row.Status == "expired":
			counts.Expired += row.Count
		case row.Status == "failed":
			counts.Failed += row.Count
		case row.Status == "" && !row.Attempted:
			counts.Pending += row.Count
		default:
			// Includes attempts from before delivery status was persisted.
			counts.Uncertain += row.Count
		}
	}
	return summary, nil
}
