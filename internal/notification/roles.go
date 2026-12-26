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
	Kind, Text string
	Survey     bool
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
		if reminders[delivery] {
			message += "\n\n" + ReminderText
		}
		due = append(due, RoleDelivery{Delivery: delivery, Kind: kind, Text: message, Survey: reminders[delivery]})
		delete(reminders, delivery)
	}
	for _, reminder := range surveyReminders {
		if reminders[reminder] {
			due = append(due, RoleDelivery{Delivery: reminder, Kind: "reminder", Text: ReminderText, Survey: true})
		}
	}
	return due
}

func roleMessage(in RoleInput, recipient RoleRecipient, day time.Time) (string, string) {
	var kind, message string
	switch {
	case !in.Open && day.Equal(in.SendDate.AddDate(0, 0, -7)):
		if recipient.Admin {
			kind, message = "admin", "The Snapshot opens in 7 days. Review its settings before kickoff."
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
			kind, message = "admin", AdminKickoffText
		}
	case in.Open && day.After(in.SendDate):
		overdue := day.After(in.Deadline)
		if recipient.Admin {
			kind = "admin"
			if overdue {
				message = "The deadline has passed. Please close the Snapshot."
			} else {
				message = fmt.Sprintf("Snapshot progress: %d of %d Respondents have answered.", in.Organization.Completed, in.Organization.Total)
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
					message += fmt.Sprintf("The deadline has passed. %d of %d Respondents have yet to answer.", team.Total-team.Completed, team.Total)
					kind = "team_overdue"
				} else {
					label := "Team progress"
					if team.Name != "" {
						label = slackText.Replace(team.Name)
					}
					message += fmt.Sprintf("%s: %d of %d Respondents have answered.", label, team.Completed, team.Total)
				}
				if kind == "" {
					kind = "team_lead"
				}
			}
		}
	}
	return kind, message
}

const AdminKickoffText = "The Snapshot is open. You can track participation in Snapshot settings."

var slackText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
