package notification

import (
	"strings"
	"testing"
	"time"
)

func TestRoleNotifications(t *testing.T) {
	send := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		offset      int
		open, prior bool
		admin       bool
		frequency   Frequency
		pre         string
		completed   int
		want        string
	}{
		{"Admin review", -7, false, false, true, Off, "", 0, "Review"},
		{"Admin kickoff", 0, true, true, true, Off, "", 0, "open"},
		{"Admin progress", 1, true, true, true, Off, "", 1, "1 of 3"},
		{"Admin deadline", 4, true, true, true, Off, "", 1, "1 of 3"},
		{"Admin overdue", 7, true, true, true, Off, "", 1, "close"},
		{"Team lead review", -7, false, true, false, Off, "Check your Team", 0, "Check your Team"},
		{"First Snapshot", -7, false, false, false, Off, "Check your Team", 0, ""},
		{"Review turned off", -7, false, true, false, Off, "", 0, ""},
		{"Team progress", 1, true, true, false, Daily, "", 1, "1 of 3"},
		{"Every other weekday due", 1, true, true, false, EveryOtherDay, "", 1, "1 of 3"},
		{"Every other weekday skipped", 2, true, true, false, EveryOtherDay, "", 1, ""},
		{"Progress off", 1, true, true, false, Off, "", 1, ""},
		{"Team complete", 1, true, true, false, Daily, "", 3, ""},
		{"Team overdue", 7, true, true, false, Off, "", 1, "2 of 3 Respondents"},
		{"Weekend", 5, true, true, true, Daily, "", 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := PlanInput{Now: send.AddDate(0, 0, tc.offset).Add(12 * time.Hour), SendDate: send, Deadline: send.AddDate(0, 0, 4),
				Open: tc.open, Settings: Settings{DeliveryTime: "09:00", TeamFrequency: tc.frequency, PreSnapshotEnabled: tc.pre != "", PreSnapshotMessage: "Check your Team"}}
			roles := RoleInput{PlanInput: input, HasPrevious: tc.prior,
				Recipients:   []RoleRecipient{{Recipient: "lead", Admin: tc.admin, Teams: []Participation{{Name: "Platform", Total: 3, Completed: tc.completed}}}},
				Organization: Participation{Total: 3, Completed: tc.completed}}
			got := PlanNotifications(roles)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected messages: %v", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0].Message(), tc.want) {
				t.Fatalf("want one message containing %q, got %v", tc.want, got)
			}
			if tc.name == "Team overdue" {
				if got[0].Message() != "The deadline has passed. 2 of 3 Respondents have yet to answer." {
					t.Fatalf("want counts only, got %q", got[0].Message())
				}
				roles.OverdueAttempted = map[string]bool{"lead": true}
				roles.Now = roles.Now.AddDate(0, 0, 1)
				if got := PlanNotifications(roles); len(got) != 0 {
					t.Fatalf("replanned overdue alert: %v", got)
				}
			}
		})
	}
}

func TestTeamLeadRespondentGetsCombinedNotification(t *testing.T) {
	send := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	in := PlanInput{Now: send.Add(36 * time.Hour), SendDate: send, Deadline: send.AddDate(0, 0, 4), Open: true,
		Settings: Settings{Frequency: Daily, TeamFrequency: Daily, DeliveryTime: "09:00"}, Respondents: []Respondent{{Recipient: "lead"}}}
	roles := RoleInput{PlanInput: in, Recipients: []RoleRecipient{{Recipient: "lead", Teams: []Participation{{Total: 4, Completed: 1}}}}}
	got := PlanNotifications(roles)
	if len(got) != 1 || !strings.Contains(got[0].Message(), "1 of 4") || !strings.Contains(got[0].Message(), "Please take the developer experience survey") || got[0].Reminder == "" {
		t.Fatalf("want a single combined message with survey link, got %v", got)
	}
	roles.AlreadyAttempted = map[Delivery]bool{got[0].Delivery: true}
	if got := PlanNotifications(roles); len(got) != 0 {
		t.Fatalf("replanned delivery: %v", got)
	}
}

func TestReminderUsesLocalDeadline(t *testing.T) {
	send := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ at, want string }{
		{"2027-01-13T02:00:00Z", "Please take the developer experience survey by Friday, January 15."},
		{"2027-01-15T02:00:00Z", "Please take the developer experience survey by tomorrow, Friday, January 15."},
		{"2027-01-16T02:00:00Z", "Please take the developer experience survey today, Friday, January 15."},
		{"2027-01-19T02:00:00Z", "The developer experience survey was due Friday, January 15. You can still respond while it’s open."},
	} {
		now, _ := time.Parse(time.RFC3339, tc.at)
		got := PlanNotifications(RoleInput{PlanInput: PlanInput{Now: now, SendDate: send, Deadline: send.AddDate(0, 0, 4), Open: true,
			Settings: Settings{Frequency: Daily, DeliveryTime: "18:00"}, Respondents: []Respondent{{Recipient: "west", Timezone: "America/Los_Angeles"}}}})
		if len(got) != 1 || got[0].Message() != tc.want {
			t.Errorf("%s: want %q, got %+v", tc.at, tc.want, got)
		}
	}
}

func TestCombinedOverdueHasOneNotice(t *testing.T) {
	send := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	got := PlanNotifications(RoleInput{PlanInput: PlanInput{Now: send.AddDate(0, 0, 7), SendDate: send, Deadline: send.AddDate(0, 0, 4), Open: true,
		Settings: Settings{Frequency: Daily}, Respondents: []Respondent{{Recipient: "lead"}}},
		Organization: Participation{Total: 10, Completed: 6},
		Recipients:   []RoleRecipient{{Recipient: "lead", Admin: true, Teams: []Participation{{Name: "Private", Total: 3, Completed: 2}}}}})
	if len(got) != 1 {
		t.Fatal(got)
	}
	text := got[0].Message()
	if strings.Count(text, "deadline") != 1 || strings.Count(text, "Friday, January 15") != 1 || !strings.Contains(text, "1 of 3 Respondents has yet to answer") || strings.Contains(text, "Private") || !strings.Contains(text, "still take the developer experience survey") {
		t.Fatal(text)
	}
}
