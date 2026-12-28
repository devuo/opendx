// Package notification plans automatic Notifications from Snapshot and delivery state.
package notification

import (
	"time"
	_ "time/tzdata"
)

type Frequency string

const (
	Off           Frequency = "off"
	Daily         Frequency = "daily"
	EveryOtherDay Frequency = "every_other_day"
	DeadlineOnly  Frequency = "deadline_only"

	TimeLayout = "15:04"
)

func (f Frequency) Valid() bool {
	switch f {
	case Off, Daily, EveryOtherDay, DeadlineOnly:
		return true
	default:
		return false
	}
}

type Settings struct {
	Frequency          Frequency
	DeliveryTime       string
	TeamFrequency      Frequency
	PreSnapshotEnabled bool
	PreSnapshotMessage string
}

type Respondent struct {
	Recipient, Timezone string
	Responded           bool
}

type Delivery struct {
	Recipient, Day string
}

type PlanInput struct {
	Now, SendDate, Deadline time.Time
	Open                    bool
	Settings                Settings
	Respondents             []Respondent
	KickoffAttempts         map[string]time.Time
	AlreadyAttempted        map[Delivery]bool
	NudgeDays               map[string]bool
}

// PlanReminders returns today's due Respondent messages, including Nudges. The delivery time is the earliest
// send time so a delayed tick or restart can still deliver before midnight.
func PlanReminders(in PlanInput) []Delivery {
	if !in.Open {
		return nil
	}
	var due []Delivery
	for _, respondent := range in.Respondents {
		if respondent.Responded {
			continue
		}
		day, eligible := deliveryDay(in, respondent.Recipient, respondent.Timezone)
		if !eligible || !day.After(in.SendDate) {
			continue
		}
		delivery := Delivery{Recipient: respondent.Recipient, Day: day.Format(time.DateOnly)}
		if in.NudgeDays[delivery.Day] || reminderDue(in, day) {
			due = append(due, delivery)
		}
	}
	return due
}

// Day is the recipient's local calendar date, which can differ from UTC.
func (d Delivery) reminderText(deadline time.Time, hasRoleUpdate bool) string {
	date := deadline.Format("Monday, January 2")
	switch {
	case d.Day > deadline.Format(time.DateOnly):
		if hasRoleUpdate {
			return "You can still take the developer experience survey that was due " + date + "."
		}
		return "The developer experience survey was due " + date + ". You can still respond while it’s open."
	case d.Day == deadline.Format(time.DateOnly):
		return "Please take the developer experience survey today, " + date + "."
	case d.Day == deadline.AddDate(0, 0, -1).Format(time.DateOnly):
		return "Please take the developer experience survey by tomorrow, " + date + "."
	default:
		return "Please take the developer experience survey by " + date + "."
	}
}

func alternateWeekday(sendDate, day time.Time) bool {
	// Snapshot send dates are Mondays. Count weekdays starting on Tuesday.
	elapsed := int(day.Sub(sendDate).Hours() / 24)
	return (elapsed/7*5+elapsed%7)%2 == 1
}

// InDeliveryWindow rechecks the local calendar after a slow Slack call.
// A message planned yesterday cannot be delivered on today's schedule.
func (d Delivery) InDeliveryWindow(now time.Time, timezone string, settings Settings) bool {
	day, ok := deliveryDay(PlanInput{Now: now, Settings: settings}, d.Recipient, timezone)
	return ok && day.Format(time.DateOnly) == d.Day
}

func deliveryDay(in PlanInput, recipient, timezone string) (time.Time, bool) {
	location, err := time.LoadLocation(timezone)
	if err != nil || timezone == "Local" {
		location = time.UTC
	}
	local := in.Now.In(location)
	year, month, dayOfMonth := local.Date()
	day := time.Date(year, month, dayOfMonth, 0, 0, 0, 0, time.UTC)
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday ||
		local.Format(TimeLayout) < in.Settings.DeliveryTime {
		return day, false
	}
	kickoff := in.KickoffAttempts[recipient]
	return day, (kickoff.IsZero() || kickoff.In(location).Format(time.DateOnly) != day.Format(time.DateOnly)) &&
		!in.AlreadyAttempted[Delivery{Recipient: recipient, Day: day.Format(time.DateOnly)}]
}

func reminderDue(in PlanInput, day time.Time) bool {
	switch in.Settings.Frequency {
	case Daily:
		return true
	case DeadlineOnly:
		return day.Equal(in.Deadline)
	case EveryOtherDay:
		return alternateWeekday(in.SendDate, day)
	default:
		return false
	}
}
