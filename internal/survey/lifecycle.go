package survey

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/notificationdelivery"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/notification"
)

type LifecycleMessages struct {
	Sender, Begins, Closes string
}

const LifecycleMessageLimit = 3000

var (
	ErrLifecycleMessageText = errors.New("Enter both lifecycle messages, up to 3,000 characters each.")
	ErrLifecycleSender      = errors.New("Choose an active Person as the sender.")
)

func (s *Service) LifecycleMessages(ctx context.Context) (LifecycleMessages, error) {
	set, err := settings(ctx, db.Client(ctx, s.ent))
	if err != nil {
		return LifecycleMessages{}, err
	}
	return LifecycleMessages{Sender: set.LifecycleSender, Begins: set.LifecycleBegins, Closes: set.LifecycleCloses}, nil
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
	text := set.LifecycleCloses
	if kind == notificationdelivery.KindKickoff {
		text = set.LifecycleBegins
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
