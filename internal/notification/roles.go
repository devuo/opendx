package notification

import (
	"fmt"
	"strings"
	"time"
)

type Participation struct {
	Name             string
	Total, Completed int
}

type RoleRecipient struct {
	Recipient, Timezone string
	Admin               bool
	Teams               []Participation
}

type RoleInput struct {
	PlanInput
	HasPrevious      bool
	OverdueAttempted map[string]bool
	Organization     Participation
	Recipients       []RoleRecipient
}

type RoleDelivery struct {
	Delivery
	Kind, RoleText, Reminder string
}

// Message keeps the role update intact when a Nudge replaces a reminder
// or a Response arrives while the DM is opening.
func (d RoleDelivery) Message() string {
	if d.RoleText == "" {
		return d.Reminder
	}
	if d.Reminder == "" {
		return d.RoleText
	}
	return d.RoleText + "\n\n" + d.Reminder
}

// PlanNotifications combines due role updates and survey reminders into one message per Person and local day.
func PlanNotifications(in RoleInput) []RoleDelivery {
	reminders := make(map[Delivery]bool)
	surveyReminders := PlanReminders(in.PlanInput)
	for _, reminder := range surveyReminders {
		reminders[reminder] = true
	}
	var due []RoleDelivery
	for _, recipient := range in.Recipients {
		day, eligible := deliveryDay(in.PlanInput, recipient.Recipient, recipient.Timezone)
		if !eligible {
			continue
		}
		kind, message := roleMessage(in, recipient, day)
		if message == "" {
			continue
		}
		delivery := Delivery{Recipient: recipient.Recipient, Day: day.Format(time.DateOnly)}
		update := RoleDelivery{Delivery: delivery, Kind: kind, RoleText: message}
		if reminders[delivery] {
			update.Reminder = delivery.reminderText(in.Deadline, true)
		}
		due = append(due, update)
		delete(reminders, delivery)
	}
	for _, reminder := range surveyReminders {
		if reminders[reminder] {
			due = append(due, RoleDelivery{Delivery: reminder, Kind: "reminder", Reminder: reminder.reminderText(in.Deadline, false)})
		}
	}
	return due
}

func roleMessage(in RoleInput, recipient RoleRecipient, day time.Time) (string, string) {
	var kind, message string
	switch {
	case !in.Open && day.Equal(in.SendDate.AddDate(0, 0, -7)):
		if recipient.Admin {
			kind, message = "admin", "The Snapshot opens on "+in.SendDate.Format("Monday, January 2")+". Review the questions and eligible Respondents in Snapshot settings."
		}
		if len(recipient.Teams) > 0 && in.HasPrevious && in.Settings.PreSnapshotEnabled {
			if message != "" {
				message += "\n\n"
			}
			message += in.Settings.PreSnapshotMessage
			if kind == "" {
				kind = "team_lead"
			}
		}
	case in.Open && day.Equal(in.SendDate):
		if recipient.Admin && in.KickoffAttempts[recipient.Recipient].IsZero() {
			kind, message = "admin", "The Snapshot is open. "+AdminKickoffText
		}
	case in.Open && day.After(in.SendDate):
		overdue := day.After(in.Deadline)
		if recipient.Admin {
			kind = "admin"
			if overdue {
				message = "The deadline has passed. Please close the Snapshot."
			} else {
				message = "Snapshot progress: " + in.Organization.progress(false)
			}
		}
		teamUpdate := in.Settings.TeamFrequency == Daily || (in.Settings.TeamFrequency == EveryOtherDay && alternateWeekday(in.SendDate, day))
		if (overdue && !in.OverdueAttempted[recipient.Recipient]) || (!overdue && teamUpdate) {
			for _, team := range recipient.Teams {
				if team.Completed >= team.Total {
					continue
				}
				if message != "" {
					message += "\n\n"
				}
				if overdue {
					if kind == "" {
						message += "The deadline has passed. "
					}
					message += team.progress(true)
					kind = "team_overdue"
				} else {
					label := "Team progress"
					if team.Name != "" {
						label = slackText.Replace(team.Name)
					}
					message += label + ": " + team.progress(false)
				}
				if kind == "" {
					kind = "team_lead"
				}
			}
		}
	}
	return kind, message
}

func (p Participation) progress(overdue bool) string {
	count, action := p.Completed, "answered"
	if overdue {
		count, action = p.Total-p.Completed, "yet to answer"
	}
	noun, verb := "Respondents", "have"
	if p.Total == 1 {
		noun = "Respondent"
	}
	if count == 1 {
		verb = "has"
	}
	return fmt.Sprintf("%d of %d %s %s %s.", count, p.Total, noun, verb, action)
}

const AdminKickoffText = "Track Participation in Snapshot settings."

var slackText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
