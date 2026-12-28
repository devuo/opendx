package views

import (
	"fmt"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/survey"
)

// HomePage is everything Overview shows. Admin is nil for everyone else.
type HomePage struct {
	// Shell is the app shell around Overview. Its Viewer is nil when
	// signed out.
	Shell
	AdminRemoved       bool
	DevLogin           bool
	Outbox             bool
	Today              time.Time
	Results            *HomeResults
	ResultsUnavailable bool
	Admin              *HomeAdmin
}

// HomeResults are the latest published results, read through the results
// query service.
type HomeResults struct {
	SendDate        time.Time
	ExperienceIndex *float64
	// Delta is the change from the previous published Snapshot, when both
	// are shown.
	Delta *float64

	// RateDelta is the change in participation, in percentage points, from
	// the previous published Snapshot.
	RateDelta      *int
	Trend          []HomeTrendPoint
	ResponseRate   results.ResponseRate
	TopVotes       []results.VotedDriver
	TopVotesHidden bool
}

type HomeTrendPoint struct {
	SendDate, ClosedOn time.Time
	Value              *float64
}

// HomeAdmin is what only Admins see on Home.
type HomeAdmin struct {
	Deliveries                                                             survey.DeliverySummary
	DeliveryUnavailable                                                    bool
	SnapshotUnavailable, DraftUnavailable                                  bool
	ActivityUnavailable, AttentionUnavailable                              bool
	TeamsUnavailable, TeamResultsUnavailable, TeamParticipationUnavailable bool
	ParticipationHidden                                                    bool
	// Snapshot is the latest Snapshot that has opened, or nil.
	Snapshot *survey.FrozenSnapshot
	// Draft is the next scheduled Snapshot, or nil.
	Draft          *survey.SnapshotTiming
	UpcomingNudges int
	// Participation is the latest Snapshot's, live while it is open.
	Participation *survey.ResponseCount
	// RateDelta is the latest Snapshot's change in participation from the
	// one before, once its results are published.
	RateDelta *int
	// PreviousSnapshot is when the published Snapshot before the latest one
	// was sent, or zero.
	PreviousSnapshot time.Time
	Teams            []TeamRow
	Unassigned       []string
	Activity         []HomeActivity
	Attention        []Attention
}

type HomeActivity struct {
	At                time.Time
	Who, What, Target string
	Source            string
	Href              string
}

type Tone string

const (
	ToneUrgent Tone = "urgent"
	ToneWarn   Tone = "warn"
	ToneInfo   Tone = "info"
	ToneDone   Tone = "done"
)

// Rank orders tones from most to least pressing.
func (t Tone) Rank() int {
	switch t {
	case ToneUrgent:
		return 0
	case ToneWarn:
		return 1
	case ToneInfo:
		return 2
	}
	return 3
}

// Attention is one thing on Home that an Admin should look at.
type Attention struct {
	Tone                        Tone
	Title, Detail, Href, Action string
}

// sparkline draws the Experience Index trend as an SVG path in a 0..w, 0..h box.
func sparkline(points []HomeTrendPoint, w, h float64) (line, area string, dots [][2]float64) {
	if len(points) == 0 {
		return "", "", nil
	}
	lo, hi := 100.0, 0.0
	for _, p := range points {
		if p.Value != nil {
			lo, hi = min(lo, *p.Value), max(hi, *p.Value)
		}
	}
	if hi < lo {
		return "", "", nil
	}
	pad := max(4, (hi-lo)*0.25)
	lo, hi = max(0, lo-pad), min(100, hi+pad)
	step := w
	if len(points) > 1 {
		step = w / float64(len(points)-1)
	}
	markers := make([]*marker, len(points))
	var fill strings.Builder
	start := 0
	for i, p := range points {
		if p.Value == nil {
			start = i + 1
			continue
		}
		x := float64(i) * step
		if len(points) == 1 {
			x = w / 2
		}
		y := h - (*p.Value-lo)/(hi-lo)*h
		markers[i] = &marker{X: x, Y: y}
		dots = append(dots, [2]float64{x, y})
		// Close each run independently, so the shaded area also has gaps.
		if i > start && (i+1 == len(points) || points[i+1].Value == nil) {
			fmt.Fprintf(&fill, "%s L%.1f %.1f L%.1f %.1f Z ", polyline(markers[start:i+1]), x, h, markers[start].X, h)
		}
	}
	line, area = polyline(markers), strings.TrimSpace(fill.String())
	return line, area, dots
}

func indexValueFor(r *HomeResults) string {
	if r == nil {
		return "—"
	}
	return indexValue(r.ExperienceIndex)
}

func glanceNote(r *HomeResults, unavailable bool) string {
	switch {
	case unavailable:
		return "Results unavailable"
	case r == nil:
		return "No results yet"
	case r.Delta != nil && len(r.Trend) >= 2:
		return "Change since " + dayMonth(r.Trend[len(r.Trend)-2].SendDate)
	}
	return "Snapshot of " + dayMonth(r.SendDate)
}
