package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/devuo/opendx/internal/notification"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/scoring"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

const (
	homeTrendLength                = 6
	homeActivityLimit              = 5
	participationBuildingThreshold = 80
)

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	// "/" is Overview signed in and the sign-in page signed out: no cache
	// may serve one in place of the other.
	w.Header().Set("Cache-Control", "no-store")
	page := views.HomePage{
		DevLogin: s.DevLogin,
		Outbox:   s.SlackOutbox != nil && !s.SecureCookies,
		Today:    s.Clock.Now(),
	}
	p := s.currentPerson(r)
	if p == nil {
		s.render(w, r, views.Home(page))
		return
	}
	ctx := r.Context()
	page.AdminRemoved = !p.Admin && r.URL.Query().Get("role") == "member"
	page.Shell = s.shell(r, p, views.SectionOverview)
	var err error
	page.Results, err = s.homeResults(ctx, p.ID, !p.Admin)
	page.ResultsUnavailable = s.homeUnavailable(ctx, "published results", err)
	if p.Admin {
		page.Admin = s.homeAdmin(ctx, p.ID, page.Today, page.Results)
	}
	s.render(w, r, views.Home(page))
}

func (s *server) homeUnavailable(ctx context.Context, data string, err error) bool {
	if err == nil {
		return false
	}
	s.Logger.ErrorContext(ctx, "load Overview", "data", data, "error", err)
	return true
}

func (s *server) homeResults(ctx context.Context, callerID int, includeVotes bool) (*views.HomeResults, error) {
	summary, err := s.Results.OverviewSummary(ctx, callerID, homeTrendLength, includeVotes)
	if err != nil || len(summary.History) == 0 {
		return nil, err
	}
	latest := summary.History[0]
	out := &views.HomeResults{
		SendDate: latest.SendDate, ExperienceIndex: latest.ExperienceIndex,
		ResponseRate: latest.Participation, TopVotes: summary.TopVotes, TopVotesHidden: summary.TopVotesHidden,
	}
	if len(summary.History) >= 2 {
		previous := summary.History[1]
		out.RateDelta = latest.Participation.ChangeFrom(previous.Participation)
		if latest.ExperienceIndex != nil && previous.ExperienceIndex != nil {
			change := *latest.ExperienceIndex - *previous.ExperienceIndex
			out.Delta = &change
		}
	}
	for i := len(summary.History) - 1; i >= 0; i-- {
		point := summary.History[i]
		out.Trend = append(out.Trend, views.HomeTrendPoint{SendDate: point.SendDate, ClosedOn: point.ClosedOn, Value: point.ExperienceIndex})
	}
	return out, nil
}

func (s *server) homeAdmin(ctx context.Context, callerID int, now time.Time, published *views.HomeResults) *views.HomeAdmin {
	out := &views.HomeAdmin{}
	latest, latestErr := s.Survey.LatestSnapshot(ctx, now)
	draft, draftErr := s.Survey.DraftTiming(ctx, now)
	out.Snapshot, out.Draft = latest, draft
	if latest != nil {
		counts, err := s.Survey.DeliverySummary(ctx, latest.ID)
		out.DeliveryUnavailable = s.homeUnavailable(ctx, "Slack delivery", err)
		out.Deliveries = counts
	}
	out.SnapshotUnavailable = s.homeUnavailable(ctx, "Snapshot", latestErr)
	out.DraftUnavailable = s.homeUnavailable(ctx, "scheduled Snapshot", draftErr)
	open := latest != nil && latest.State == "Open"
	switch {
	case open:
		out.Participation = &latest.Responses
	case published != nil:
		r := published.ResponseRate
		out.ParticipationHidden = r.Hidden
		if r.Known() {
			out.Participation = &survey.ResponseCount{Finished: r.Responses, Total: r.Respondents}
		}
		out.RateDelta = published.RateDelta
	}

	tree, treeErr := s.People.Tree(ctx)
	everyone, peopleErr := s.People.People(ctx)
	groupingUnavailable := s.homeUnavailable(ctx, "Team tree", errors.Join(treeErr, peopleErr))
	if !groupingUnavailable {
		out.Teams, out.Unassigned = teamRows(tree, everyone, latest)
	}
	teamResults, teamErr := s.Results.OverviewTeams(ctx, callerID)
	out.TeamsUnavailable = groupingUnavailable
	out.TeamResultsUnavailable = s.homeUnavailable(ctx, "Team results", teamErr)
	out.TeamParticipationUnavailable = out.SnapshotUnavailable || (!open && out.TeamResultsUnavailable)
	if teamErr == nil {
		applyHomeTeamResults(out, teamResults, open)
	}

	settings, settingsErr := s.Survey.ReminderSettings(ctx)
	out.AttentionUnavailable = s.homeUnavailable(ctx, "attention settings", settingsErr) || out.SnapshotUnavailable || out.DraftUnavailable || groupingUnavailable
	if open {
		nudges, err := s.Survey.NudgeSchedule(ctx)
		if s.homeUnavailable(ctx, "Nudges", err) {
			out.AttentionUnavailable = true
		} else if nudges != nil {
			today := now.UTC().Format(time.DateOnly)
			for _, n := range nudges.Nudges {
				if n.Day >= today {
					out.UpcomingNudges++
				}
			}
		}
	}
	out.Attention = homeAttention(now, latest, draft, out, settings.TeamFrequency != notification.Off && settingsErr == nil)
	if out.SnapshotUnavailable || out.DraftUnavailable {
		out.Attention = nil
	}

	entries, err := s.Audit.Page(ctx, 0, homeActivityLimit)
	out.ActivityUnavailable = s.homeUnavailable(ctx, "recent activity", err) || out.SnapshotUnavailable
	for _, e := range entries {
		out.Activity = append(out.Activity, views.HomeActivity{At: e.At, Who: e.Actor.Name, What: e.Action, Target: e.TargetLabel(), Source: string(e.Source)})
	}
	sends, err := s.Survey.RecentSends(ctx, homeActivityLimit)
	out.ActivityUnavailable = s.homeUnavailable(ctx, "recent sends", err) || out.ActivityUnavailable
	for _, send := range sends {
		out.Activity = append(out.Activity, homeSendActivity(send))
	}
	if latest != nil {
		out.Activity = append(out.Activity, views.HomeActivity{At: latest.Timing.SendDate, What: "Snapshot sent", Target: fmt.Sprintf("%d Respondents asked", len(latest.Population))})
		if latest.State == "Closed" {
			out.Activity = append(out.Activity, views.HomeActivity{At: latest.ClosedOn(), What: "Results published", Target: "Snapshot of " + views.ShortDate(latest.Timing.SendDate), Href: "/results/summary"})
		}
	}
	slices.SortStableFunc(out.Activity, func(a, b views.HomeActivity) int { return b.At.Compare(a.At) })
	out.Activity = out.Activity[:min(homeActivityLimit, len(out.Activity))]
	return out
}

var sendLabels = map[survey.SendKind]string{
	survey.SendKickoff:  "Kickoff",
	survey.SendReminder: "Reminder",
	survey.SendNudge:    "Nudge",
	survey.SendClose:    "Close message",
}

// homeSendActivity describes a mass send by its size and sender, never by
// its recipients.
func homeSendActivity(send survey.Send) views.HomeActivity {
	what := fmt.Sprintf("%s sent to %s", sendLabels[send.Kind], plural(send.Recipients, "Person"))
	if len(send.Senders) > 0 {
		what += ", on behalf of " + views.JoinNames(send.Senders)
	}
	return views.HomeActivity{At: send.At, What: what, Target: "Snapshot of " + views.ShortDate(send.SnapshotSendDate)}
}

func teamRows(tree []*people.Team, everyone []people.Person, latest *survey.FrozenSnapshot) ([]views.TeamRow, []string) {
	var rows []views.TeamRow
	var unassigned []string
	direct := make(map[int]int)
	for _, p := range everyone {
		if p.Deactivated {
			continue
		}
		if p.Team == nil {
			unassigned = append(unassigned, p.Name)
			continue
		}
		direct[p.Team.ID]++
	}
	byID := make(map[int]survey.ResponseCount)
	if latest != nil {
		for _, t := range latest.ByTeam {
			byID[t.ID] = t.ResponseCount
		}
	}
	var walk func(*people.Team, int) (int, survey.ResponseCount)
	walk = func(t *people.Team, depth int) (int, survey.ResponseCount) {
		row := views.TeamRow{ID: t.ID, Name: t.Name, Depth: depth}
		if t.Lead != nil {
			row.Lead = t.Lead.Name
		}
		i := len(rows)
		rows = append(rows, row)
		count, responses := direct[t.ID], byID[t.ID]
		for _, child := range t.Children {
			members, rc := walk(child, depth+1)
			count += members
			responses.Finished += rc.Finished
			responses.Total += rc.Total
		}
		row.Members = count
		if responses.Total > 0 {
			row.Responses = &responses
		}
		rows[i] = row
		return count, responses
	}
	for _, t := range tree {
		walk(t, 0)
	}
	return rows, unassigned
}

func applyHomeTeamResults(out *views.HomeAdmin, report results.TeamOverview, open bool) {
	out.PreviousSnapshot = report.PreviousDate
	for i := range out.Teams {
		t := &out.Teams[i]
		current, previous := report.Current[t.ID], report.Previous[t.ID]
		t.Index = current.ExperienceIndex
		t.IndexHidden = current.Participation.Hidden || (current.Participation.Available && t.Index == nil)
		if current.ExperienceIndex != nil && previous.ExperienceIndex != nil {
			change := *current.ExperienceIndex - *previous.ExperienceIndex
			t.IndexDelta = &change
		}
		if !open && !out.SnapshotUnavailable && out.Snapshot != nil && out.Snapshot.ID == report.CurrentID {
			applyTeamParticipation(t, current.Participation, previous.Participation)
		}
	}
}

func applyTeamParticipation(row *views.TeamRow, current, previous results.ResponseRate) {
	row.Hidden = current.Hidden
	if current.Known() {
		row.Responses = &survey.ResponseCount{Finished: current.Responses, Total: current.Respondents}
		row.RateDelta = current.ChangeFrom(previous)
	}
}

// homeAttention lists what an Admin should look at, most pressing first.
func homeAttention(now time.Time, latest *survey.FrozenSnapshot, draft *survey.SnapshotTiming, admin *views.HomeAdmin, leadProgress bool) []views.Attention {
	var items []views.Attention
	open := latest != nil && latest.State == "Open"
	switch {
	case open && latest.CanClose():
		items = append(items, views.Attention{
			Tone: views.ToneUrgent, Title: "Close the Snapshot",
			Detail: "Closing publishes the results.",
			Href:   snapshotSettingsPath + "#close", Action: "Close Snapshot",
		})
	case open:
		rate := 0
		if latest.Responses.Total > 0 {
			rate = 100 * latest.Responses.Finished / latest.Responses.Total
		}
		days := max(0, int(latest.Timing.Deadline.Sub(now.UTC().Truncate(24*time.Hour)).Hours()/24))
		var low []string
		for _, t := range admin.Teams {
			if r := t.Responses; r != nil && r.Total > 0 && share(r.Finished, r.Total) < views.UnderHalfParticipation {
				low = append(low, t.Name)
			}
		}
		if rate < participationBuildingThreshold {
			detail := fmt.Sprintf("%d%% have responded, %s left.", rate, plural(days, "day"))
			if len(low) > 0 {
				detail += " Under half responded in " + views.JoinNames(low) + "."
			}
			action := "Schedule a Nudge"
			if admin.UpcomingNudges > 0 {
				detail += fmt.Sprintf(" %s already scheduled.", plural(admin.UpcomingNudges, "Nudge"))
				action = "Review Nudges"
			}
			items = append(items, views.Attention{Tone: views.ToneWarn, Title: "Participation is still building", Detail: detail, Href: nudgesPath, Action: action})
		}
	case draft != nil && draft.RescheduleRequired:
		items = append(items, views.Attention{
			Tone: views.ToneUrgent, Title: "Reschedule required",
			Detail: "The response window elapsed or fewer than 3 People were eligible. Choose a new Monday to send it.",
			Href:   snapshotSettingsPath + "#schedule", Action: "Review schedule",
		})
	case draft != nil:
		items = append(items, views.Attention{
			Tone: views.ToneInfo, Title: nextSnapshotTitle(latest, draft),
			Detail: "Check its questions and preview the survey before it goes out.",
			Href:   views.PreviewSnapshotURL, Action: "Preview Snapshot",
		})
	default:
		detail := "Nothing is scheduled, so no one will be asked for feedback."
		title := "Schedule the first Snapshot"
		if latest != nil {
			title = "Schedule the next Snapshot"
			detail = fmt.Sprintf("The last Snapshot sent on %s. Nothing is scheduled after it.", views.ShortDate(latest.Timing.SendDate))
		}
		items = append(items, views.Attention{Tone: views.ToneWarn, Title: title, Detail: detail, Href: snapshotSettingsPath + "#schedule", Action: "Schedule"})
	}
	if n := len(admin.Unassigned); n > 0 {
		verb := "have"
		if n == 1 {
			verb = "has"
		}
		items = append(items, views.Attention{
			Tone: views.ToneWarn, Title: fmt.Sprintf("%s %s no Team", plural(n, "Person"), verb),
			Detail: views.JoinNames(admin.Unassigned) + " won't be asked in the next Snapshot until they join a Team.",
			Href:   views.PeopleWithoutTeamURL, Action: "Assign Teams",
		})
	}
	var small, leaderless []string
	for _, t := range admin.Teams {
		if t.Members > 0 && t.Members < scoring.MinimumGroupSize {
			small = append(small, t.Name)
		}
		if t.Lead == "" {
			leaderless = append(leaderless, t.Name)
		}
	}
	if len(small) > 0 {
		items = append(items, views.Attention{
			Tone: views.ToneInfo, Title: "Some Teams are too small to show results",
			Detail: views.JoinNames(small) + fmt.Sprintf(" need at least %d Responses for results to be shown.", scoring.MinimumGroupSize),
			Href:   "/admin/teams", Action: "Review Teams",
		})
	}
	if len(leaderless) > 0 {
		detail := views.JoinNames(leaderless) + "."
		if leadProgress {
			detail = views.JoinNames(leaderless) + " won't get Team progress updates in Slack."
		}
		items = append(items, views.Attention{
			Tone: views.ToneInfo, Title: "Teams without a lead",
			Detail: detail, Href: "/admin/teams", Action: "Set leads",
		})
	}
	slices.SortStableFunc(items, func(a, b views.Attention) int { return cmp.Compare(a.Tone.Rank(), b.Tone.Rank()) })
	return items
}

func nextSnapshotTitle(latest *survey.FrozenSnapshot, draft *survey.SnapshotTiming) string {
	name := "First Snapshot"
	if latest != nil {
		name = "Next Snapshot"
	}
	return name + " sends on " + views.ShortDate(draft.SendDate)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if word == "Person" {
		return fmt.Sprintf("%d People", n)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func share(done, total int) int {
	if total == 0 {
		return 0
	}
	return 100 * done / total
}
