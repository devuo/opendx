package survey

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent/setting"
	"github.com/devuo/opendx/internal/notification"
)

var ErrReminderSettings = errors.New("Choose valid frequencies and a delivery time. An enabled pre-Snapshot message must contain 1–3,000 characters.")

func (s *Service) ReminderSettings(ctx context.Context) (notification.Settings, error) {
	set, err := settings(ctx, db.Client(ctx, s.ent))
	if err != nil {
		return notification.Settings{}, err
	}
	return notification.Settings{
		Frequency:          notification.Frequency(set.RespondentReminderFrequency),
		DeliveryTime:       set.NotificationDeliveryTime,
		TeamFrequency:      notification.Frequency(set.TeamProgressFrequency),
		PreSnapshotEnabled: set.PreSnapshotEnabled,
		PreSnapshotMessage: set.PreSnapshotMessage,
	}, nil
}

func (s *Service) SetReminderSettings(ctx context.Context, reminders notification.Settings) error {
	at, err := time.Parse(notification.TimeLayout, reminders.DeliveryTime)
	if err != nil || at.Format(notification.TimeLayout) != reminders.DeliveryTime || !reminders.Frequency.Valid() {
		return ErrReminderSettings
	}
	set, err := settings(ctx, db.Client(ctx, s.ent))
	if err != nil {
		return err
	}
	update := set.Update().
		SetRespondentReminderFrequency(setting.RespondentReminderFrequency(reminders.Frequency)).
		SetNotificationDeliveryTime(reminders.DeliveryTime)
	if reminders.TeamFrequency != "" {
		message := strings.TrimSpace(reminders.PreSnapshotMessage)
		if !reminders.TeamFrequency.Valid() || reminders.TeamFrequency == notification.DeadlineOnly ||
			utf8.RuneCountInString(message) > LifecycleMessageLimit || (reminders.PreSnapshotEnabled && message == "") {
			return ErrReminderSettings
		}
		update.SetTeamProgressFrequency(setting.TeamProgressFrequency(reminders.TeamFrequency)).
			SetPreSnapshotEnabled(reminders.PreSnapshotEnabled).SetPreSnapshotMessage(message)
	}
	return update.Exec(ctx)
}
