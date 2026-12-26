package notification_test

import (
	"slices"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/notification"
)

func TestPlanReminderFrequencies(t *testing.T) {
	send := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		frequency notification.Frequency
		days      []int
	}{
		{notification.Daily, []int{1, 2, 3, 4, 7, 8, 9}},
		{notification.EveryOtherDay, []int{1, 3, 7, 9}},
		{notification.DeadlineOnly, []int{4}},
		{notification.Off, nil},
	} {
		t.Run(string(tc.frequency), func(t *testing.T) {
			in := notification.PlanInput{
				Open: true, SendDate: send, Deadline: send.AddDate(0, 0, 4),
				Settings:    notification.Settings{Frequency: tc.frequency, DeliveryTime: "09:00"},
				Respondents: []notification.Respondent{{Recipient: "respondent", Timezone: "UTC"}},
			}
			var days []int
			for i := 0; i <= 9; i++ {
				in.Now = send.AddDate(0, 0, i).Add(9 * time.Hour)
				if len(notification.PlanReminders(in)) != 0 {
					days = append(days, i)
				}
			}
			if !slices.Equal(days, tc.days) {
				t.Errorf("reminder days = %v, want %v", days, tc.days)
			}
		})
	}
}

func TestPlanRemindersUsesRecipientLocalTime(t *testing.T) {
	// UTC is already Saturday as Los Angeles reaches Friday's delivery time.
	send := time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC)
	in := notification.PlanInput{
		Open: true, SendDate: send, Deadline: send.AddDate(0, 0, 4),
		Settings: notification.Settings{Frequency: notification.DeadlineOnly, DeliveryTime: "18:00"},
		Respondents: []notification.Respondent{
			{Recipient: "west", Timezone: "America/Los_Angeles"},
			{Recipient: "east", Timezone: "Asia/Tokyo"},
			{Recipient: "unknown", Timezone: "invalid"},
		},
	}
	for _, tc := range []struct {
		now  string
		want []notification.Delivery
	}{
		{"2027-03-19T08:59:00Z", nil},
		{"2027-03-19T09:00:00Z", []notification.Delivery{{Recipient: "east", Day: "2027-03-19"}}},
		{"2027-03-19T18:00:00Z", []notification.Delivery{{Recipient: "unknown", Day: "2027-03-19"}}},
		{"2027-03-20T00:59:00Z", nil},
		{"2027-03-20T01:00:00Z", []notification.Delivery{{Recipient: "west", Day: "2027-03-19"}}},
		{"2027-03-20T08:00:00Z", nil},
	} {
		t.Run(tc.now, func(t *testing.T) {
			in.Now, _ = time.Parse(time.RFC3339, tc.now)
			if got := notification.PlanReminders(in); !slices.Equal(got, tc.want) {
				t.Errorf("reminders = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPlanRemindersSkipsCompletedAndAlreadyMessagedRespondents(t *testing.T) {
	day := time.Date(2027, 1, 12, 9, 0, 0, 0, time.UTC)
	in := notification.PlanInput{
		Open: true, Now: day, SendDate: day.Truncate(24*time.Hour).AddDate(0, 0, -1),
		Settings: notification.Settings{Frequency: notification.Daily, DeliveryTime: "09:00"},
		Respondents: []notification.Respondent{
			{Recipient: "finished", Responded: true},
			{Recipient: "late kickoff"},
			{Recipient: "already reminded"},
			{Recipient: "due"},
		},
		KickoffAttempts:  map[string]time.Time{"late kickoff": day.Add(-time.Hour)},
		AlreadyAttempted: map[notification.Delivery]bool{{Recipient: "already reminded", Day: "2027-01-12"}: true},
	}
	want := []notification.Delivery{{Recipient: "due", Day: "2027-01-12"}}
	if got := notification.PlanReminders(in); !slices.Equal(got, want) {
		t.Errorf("reminders = %v, want %v", got, want)
	}
	in.Open = false
	if got := notification.PlanReminders(in); len(got) != 0 {
		t.Errorf("closed Snapshot has reminders: %v", got)
	}
}
