package views

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/survey"
)

func firstName(name string) string {
	if i := strings.IndexByte(name, ' '); i > 0 {
		return name[:i]
	}
	return name
}

func peopleCount(n int) string {
	if n == 1 {
		return "1 Person"
	}
	return fmt.Sprintf("%d People", n)
}

func timelineLine(a *HomeAdmin, now time.Time) string {
	switch {
	case a.Snapshot != nil && a.Snapshot.State == "Open":
		s := a.Snapshot
		if !now.Before(s.Timing.Deadline.AddDate(0, 0, 1)) {
			return fmt.Sprintf("The Snapshot of %s is still open. The deadline passed on %s.", dayMonth(s.Timing.SendDate), dayMonth(s.Timing.Deadline))
		}
		return fmt.Sprintf("The Snapshot of %s is open. Responses are due by %s (UTC).", dayMonth(s.Timing.SendDate), dayMonth(s.Timing.Deadline))
	case a.Snapshot != nil:
		s := a.Snapshot
		line := fmt.Sprintf("The Snapshot of %s closed on %s.", dayMonth(s.Timing.SendDate), dayMonth(s.ClosedOn()))
		if a.Draft == nil {
			return line + " Nothing is scheduled yet."
		}
		return line
	default:
		return "No Snapshot has been sent yet."
	}
}

func closeAvailability(s *survey.FrozenSnapshot) string {
	if s.CanClose() {
		return "You can close this Snapshot now. " + string(s.CloseReason)
	}
	return "You can close this Snapshot on " + ShortDate(s.Timing.EarliestCloseDate()) +
		", after 5 working days, or sooner if Participation reaches 90%."
}

func trendIndex(value *float64) string {
	if value == nil {
		return "Hidden"
	}
	return indexValue(value)
}

func homeTrendLabel(points []HomeTrendPoint) string {
	var parts []string
	for _, p := range points {
		parts = append(parts, fmt.Sprintf("%s: %s", ShortDate(p.SendDate), trendIndex(p.Value)))
	}
	return "Experience Index trend. " + strings.Join(parts, ", ")
}

func leftStyle(x float64) string { return fmt.Sprintf("left: %.2f%%", x) }

// edgeAlign keeps a label near the chart's edges inside the chart.
func edgeAlign(x float64) string {
	switch {
	case x < 8:
		return ""
	case x > 92:
		return "-translate-x-full"
	}
	return "-translate-x-1/2"
}

type timelinePoint struct {
	X, Y                    float64
	Value, Date, ClosedDate string
	Latest                  bool
	Move                    *movement
	Hidden                  bool
}

// timelineMove is the change between two neighbouring Snapshots on the
// timeline, drawn at the middle of the line between them.
type timelineMove struct {
	X, Y float64
	Move movement
}

type timelineSpan struct {
	From, To    float64
	Label, Date string
}

type timelineMark struct {
	X    float64
	Date string
}

// timeline positions use percentages of the plot area.
type timeline struct {
	Points                   []timelinePoint
	Moves                    []timelineMove
	IndexMove, RateMove      *movement
	Line                     string
	StackMobile, StackLabels bool
	Today                    float64
	Open                     *timelineSpan
	Gap                      *timelineSpan
	Next                     *timelineMark
	Summary                  string
	Participation            string
	ParticipationNote        string
	NextValue, NextNote      string
}

func (c timeline) labelClass() string {
	if c.StackLabels {
		return "hidden"
	}
	if c.StackMobile {
		return "hidden md:block"
	}
	return ""
}

func buildTimeline(p HomePage) timeline {
	a, r := p.Admin, p.Results
	day := func(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }
	today := day(p.Today)
	var c timeline

	start, end := today, today
	if r != nil && len(r.Trend) > 0 {
		start = day(r.Trend[0].SendDate)
	}
	open := a.Snapshot != nil && a.Snapshot.State == "Open"
	if a.Snapshot != nil {
		if day(a.Snapshot.Timing.SendDate).Before(start) {
			start = day(a.Snapshot.Timing.SendDate)
		}
		if open && day(a.Snapshot.Timing.Deadline).After(end) {
			end = day(a.Snapshot.Timing.Deadline)
		}
	}
	if a.Draft != nil && !a.Draft.RescheduleRequired && day(a.Draft.SendDate).After(end) {
		end = day(a.Draft.SendDate)
	}
	// Leave room after the last mark, and show at least a few weeks.
	span := end.Sub(start)
	span += span / 8
	if span < 21*24*time.Hour {
		span = 21 * 24 * time.Hour
	}
	const lo, hi = 3.0, 97.0
	x := func(t time.Time) float64 {
		return lo + (hi-lo)*float64(day(t).Sub(start))/float64(span)
	}
	c.Today = x(today)

	if r != nil {
		vlo, vhi := 100.0, 0.0
		for _, pt := range r.Trend {
			if pt.Value != nil {
				vlo, vhi = min(vlo, *pt.Value), max(vhi, *pt.Value)
			}
		}
		pad := max(5, (vhi-vlo)*0.3)
		vlo, vhi = vlo-pad, vhi+pad
		line := make([]*marker, len(r.Trend))
		var summary []string
		for i, pt := range r.Trend {
			dot := timelinePoint{X: x(pt.SendDate), Value: trendIndex(pt.Value), Date: dayMonth(pt.SendDate), ClosedDate: ShortDate(pt.ClosedOn), Latest: i == len(r.Trend)-1, Hidden: pt.Value == nil}
			label := fmt.Sprintf("Snapshot of %s closed on %s: %s", ShortDate(pt.SendDate), dot.ClosedDate, dot.Value)
			if dot.Hidden {
				// Show the date in the key without plotting a suppressed value.
				c.StackLabels = true
			} else {
				dot.Y = 22 + 70*(1-(*pt.Value-vlo)/(vhi-vlo))
				line[i] = &marker{X: dot.X, Y: dot.Y}
				if i > 0 && line[i-1] != nil {
					prev := line[i-1]
					m := moveOf(*pt.Value-*r.Trend[i-1].Value, "")
					c.Moves = append(c.Moves, timelineMove{X: (prev.X + dot.X) / 2, Y: (prev.Y + dot.Y) / 2, Move: m})
					dot.Move = &m
					label += ", " + m.Label
				}
			}
			c.Points = append(c.Points, dot)
			summary = append(summary, label)
		}
		if r.Delta != nil {
			m := moveOf(*r.Delta, "")
			c.IndexMove = &m
		}
		c.Line = polyline(line)
		if len(summary) > 0 {
			c.Summary = "Experience Index by Snapshot: " + strings.Join(summary, "; ") + "."
		}
	}

	if open {
		s := a.Snapshot
		c.Open = &timelineSpan{From: x(s.Timing.SendDate), To: x(s.Timing.Deadline), Date: dayMonth(s.Timing.SendDate),
			Label: fmt.Sprintf("Open · %d%%", share(s.Responses.Finished, s.Responses.Total))}
		c.Summary += fmt.Sprintf(" Open Snapshot sent %s, ends %s.", dayMonth(s.Timing.SendDate), dayMonth(s.Timing.Deadline))
	}
	switch {
	case a.Draft != nil && a.Draft.RescheduleRequired:
		c.NextValue, c.NextNote = "Paused", "Reschedule required"
		c.Summary += " The next Snapshot is paused."
	case a.Draft != nil:
		c.Next = &timelineMark{X: x(a.Draft.SendDate), Date: dayMonth(a.Draft.SendDate)}
		c.NextValue = dayMonth(a.Draft.SendDate)
		c.NextNote = "Sends " + ago(p.Today, a.Draft.SendDate)
		c.Summary += " Next Snapshot sends on " + ShortDate(a.Draft.SendDate) + "."
	case open:
		c.NextValue, c.NextNote = "—", "After this one closes"
	default:
		from := c.Today
		if n := len(c.Points); n > 0 {
			from = c.Points[n-1].X
		}
		c.Gap = &timelineSpan{From: from, To: hi}
		c.NextValue, c.NextNote = "Not scheduled", "Nothing will be sent"
	}

	c.Participation, c.ParticipationNote = "—", "No Snapshot yet"
	if a.SnapshotUnavailable || (a.Snapshot != nil && a.Participation == nil && !a.ParticipationHidden) {
		c.ParticipationNote = "Participation unavailable"
	}
	if a.ParticipationHidden {
		c.Participation, c.ParticipationNote = "Hidden", "Too few Responses"
	}
	if s, rc := a.Snapshot, a.Participation; s != nil && rc != nil && rc.Total > 0 {
		c.Participation = fmt.Sprintf("%d%%", share(rc.Finished, rc.Total))
		c.ParticipationNote = fmt.Sprintf("%d of %d · %s", rc.Finished, rc.Total, dayMonth(s.Timing.SendDate))
	}
	if a.RateDelta != nil {
		m := moveOf(float64(*a.RateDelta), "pts")
		c.RateMove = &m
	}
	var positions []float64
	for _, pt := range c.Points {
		positions = append(positions, pt.X)
	}
	if c.Open != nil {
		positions = append(positions, c.Open.From)
	}
	if c.Next != nil {
		positions = append(positions, c.Next.X)
	}
	slices.Sort(positions)
	for i := 1; i < len(positions); i++ {
		gap := positions[i] - positions[i-1]
		c.StackLabels = c.StackLabels || gap < 12
		c.StackMobile = c.StackMobile || gap < 22
	}
	return c
}

// teamsSince names the Snapshot the Team badges compare against, or "" when
// no Team has a change to show.
func teamsSince(a *HomeAdmin) string {
	for _, t := range a.Teams {
		if !a.PreviousSnapshot.IsZero() && (t.IndexDelta != nil || t.RateDelta != nil) {
			return dayMonth(a.PreviousSnapshot)
		}
	}
	return ""
}
