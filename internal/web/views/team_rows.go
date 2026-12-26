package views

import "github.com/devuo/opendx/internal/survey"

type TeamTree struct {
	Rows                     []TeamRow
	SnapshotDate             string
	ParticipationUnavailable bool
}

type TeamRow struct {
	ID    int
	Name  string
	Depth int
	// Members counts active People in the Team and its sub-Teams.
	Members int
	Lead    string
	// Responses holds the Snapshot's visible Participation.
	Responses *survey.ResponseCount
	// Hidden is set when the Team's participation is too small to show.
	Hidden      bool
	IndexHidden bool
	// Index is the Team's Experience Index in the latest published results,
	// and IndexDelta its change from the Snapshot before. Both are nil when
	// the Team is too small to show.
	Index, IndexDelta *float64
	// RateDelta is the change in participation, in percentage points.
	RateDelta *int
}
