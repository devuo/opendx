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
			if len(got) != 1 || !strings.Contains(got[0].Text, tc.want) {
				t.Fatalf("want one message containing %q, got %v", tc.want, got)
			}
			if tc.name == "Team overdue" {
				if got[0].Text != "The deadline has passed. 2 of 3 Respondents have yet to answer." {
					t.Fatalf("want counts only, got %q", got[0].Text)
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
	if len(got) != 1 || !strings.Contains(got[0].Text, "1 of 4") || !strings.Contains(got[0].Text, "Please take the survey") || !got[0].Survey {
		t.Fatalf("want a single combined message with survey link, got %v", got)
	}
	roles.AlreadyAttempted = map[Delivery]bool{got[0].Delivery: true}
	if got := PlanNotifications(roles); len(got) != 0 {
		t.Fatalf("replanned delivery: %v", got)
	}
}
