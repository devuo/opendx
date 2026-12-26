package people

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/deactivation"
)

type AttritionReport struct {
	Periods []string
	Teams   []TeamAttrition
}

type TeamAttrition struct {
	Name   string
	Counts []int
}

// Attrition counts Slack deactivations by Team over a rolling window.
// Columns are calendar months or quarters in UTC, including partial periods.
func (s *Service) Attrition(ctx context.Context, months int, quarterly bool) (AttritionReport, error) {
	if months != 3 && months != 6 && months != 12 {
		return AttritionReport{}, fmt.Errorf("invalid Attrition window: %d months", months)
	}

	now := s.clock.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	firstMonth := monthStart.AddDate(0, -months, 0)
	daysInFirstMonth := firstMonth.AddDate(0, 1, -1).Day()
	first := time.Date(firstMonth.Year(), firstMonth.Month(), min(now.Day(), daysInFirstMonth),
		now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC)

	events, err := s.ent.Deactivation.Query().
		Where(deactivation.RecordedAtGTE(first), deactivation.RecordedAtLTE(now)).
		Order(ent.Asc(deactivation.FieldRecordedAt), ent.Asc(deactivation.FieldID)).All(ctx)
	if err != nil {
		return AttritionReport{}, err
	}

	step := 1
	periodStart := firstMonth
	if quarterly {
		step = 3
		periodStart = firstMonth.AddDate(0, -int((firstMonth.Month()-1)%3), 0)
	}

	var report AttritionReport
	for period := periodStart; !period.After(now); period = period.AddDate(0, step, 0) {
		label := period.Format("Jan 2006")
		if quarterly {
			label = fmt.Sprintf("Q%d %d", (period.Month()-1)/3+1, period.Year())
		}
		report.Periods = append(report.Periods, label)
	}

	rowByTeam := make(map[int]int)
	for _, event := range events {
		row, exists := rowByTeam[event.TeamID]
		if !exists {
			row = len(report.Teams)
			rowByTeam[event.TeamID] = row
			report.Teams = append(report.Teams, TeamAttrition{Counts: make([]int, len(report.Periods))})
		}
		when := event.RecordedAt.UTC()
		column := ((when.Year()-periodStart.Year())*12 + int(when.Month()-periodStart.Month())) / step
		report.Teams[row].Counts[column]++
		report.Teams[row].Name = event.TeamName
	}
	sort.SliceStable(report.Teams, func(i, j int) bool {
		return report.Teams[i].Name < report.Teams[j].Name
	})
	return report, nil
}
