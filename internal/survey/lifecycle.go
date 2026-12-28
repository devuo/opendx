package survey

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/setting"
	"github.com/devuo/opendx/internal/notification"
)

type LifecycleMessages struct {
	Sender, Begins, Closes string
}

const LifecycleMessageLimit = 3000

const (
	DefaultBegins = "What helps you do your best work? Tell us what slows you down and what we should improve next."
	DefaultCloses = "Thanks to everyone who shared feedback. See what’s working well and what’s slowing us down."
	CloseTitle    = "Developer experience survey results"
	CloseContext  = "Review the results with your Team and choose one thing to improve."
)

func KickoffTitle(name string) string {
	// Slack headers are limited to 150 characters. Never split a long name.
	if parts := strings.Fields(name); len(parts) > 0 && utf8.RuneCountInString(parts[0]) <= 80 {
		return "👋 " + parts[0] + ", the developer experience survey is open"
	}
	return "👋 The developer experience survey is open"
}

func KickoffContext(deadline time.Time) string {
	date := "on the survey deadline"
	if !deadline.IsZero() {
		date = deadline.Format("Monday, January 2")
	}
	return "Due " + date + " · Ratings appear in groups. Comments show your name."
}

// Upgrade the original built-in copy without rewriting saved custom messages
// or text already queued for delivery.
func lifecycleMessages(set *ent.Setting) LifecycleMessages {
	m := LifecycleMessages{Sender: set.LifecycleSender, Begins: set.LifecycleBegins, Closes: set.LifecycleCloses}
	if m.Begins == setting.DefaultLifecycleBegins {
		m.Begins = DefaultBegins
	}
	if m.Closes == setting.DefaultLifecycleCloses || m.Closes == "Thank you for sharing your feedback. See what’s working well and where people are running into friction." {
		m.Closes = DefaultCloses
	}
	return m
}

var (
	ErrLifecycleMessageText = errors.New("Enter both lifecycle messages, up to 3,000 characters each.")
	ErrLifecycleSender      = errors.New("Choose an active Person as the sender.")
)

func (s *Service) LifecycleMessages(ctx context.Context) (LifecycleMessages, error) {
	set, err := settings(ctx, db.Client(ctx, s.ent))
	if err != nil {
		return LifecycleMessages{}, err
	}
	return lifecycleMessages(set), nil
}

func (s *Service) SetLifecycleMessages(ctx context.Context, messages LifecycleMessages) error {
	messages.Begins = strings.TrimSpace(messages.Begins)
	messages.Closes = strings.TrimSpace(messages.Closes)
	for _, text := range []string{messages.Begins, messages.Closes} {
		if text == "" || utf8.RuneCountInString(text) > LifecycleMessageLimit {
			return ErrLifecycleMessageText
		}
	}
	return s.withTx(ctx, func(tx *ent.Tx) error {
		if messages.Sender != "" {
			exists, err := tx.Person.Query().Where(person.SlackUserIDEQ(messages.Sender), person.DeactivatedEQ(false)).Exist(ctx)
			if err != nil {
				return err
			}
			if !exists {
				return ErrLifecycleSender
			}
		}
		set, err := settings(ctx, tx.Client())
		if err != nil {
			return err
		}
		return set.Update().SetLifecycleSender(messages.Sender).
			SetLifecycleBegins(messages.Begins).SetLifecycleCloses(messages.Closes).Exec(ctx)
	})
}

func queueLifecycleNotifications(ctx context.Context, tx *ent.Tx, snapshotID int, kind notificationdelivery.Kind) error {
	set, err := settings(ctx, tx.Client())
	if err != nil {
		return err
	}
	var senderName, senderAvatar string
	if set.LifecycleSender != "" {
		sender, err := tx.Person.Query().Where(person.SlackUserIDEQ(set.LifecycleSender), person.DeactivatedEQ(false)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		if sender != nil {
			senderName, senderAvatar = sender.Name, sender.AvatarURL
		}
	}

	query := tx.Person.Query().Where(person.DeactivatedEQ(false))
	messages := lifecycleMessages(set)
	text := messages.Closes
	if kind == notificationdelivery.KindKickoff {
		text = messages.Begins
		query = tx.Respondent.Query().Where(respondent.SnapshotIDEQ(snapshotID)).QueryPerson()
	}
	recipients, err := query.Select(person.FieldSlackUserID, person.FieldAdmin).All(ctx)
	if err != nil {
		return err
	}
	for _, recipient := range recipients {
		message := text
		if kind == notificationdelivery.KindKickoff && recipient.Admin {
			message += "\n\n" + notification.AdminKickoffText
		}
		if err := tx.NotificationDelivery.Create().
			SetSnapshotID(snapshotID).SetKind(kind).SetRecipient(recipient.SlackUserID).
			SetText(message).SetSenderName(senderName).SetSenderAvatarURL(senderAvatar).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}
