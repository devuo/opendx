package views

import (
	"fmt"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/survey"
)

func TestOverviewTimelineGolden(t *testing.T) {
	start := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		n           int
		open, draft bool
	}{
		{name: "one", n: 1},
		{name: "two", n: 2, draft: true},
		{name: "six", n: 6, open: true, draft: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := HomePage{Admin: &HomeAdmin{}, Results: &HomeResults{}}
			for i := range tc.n {
				day := start.AddDate(0, 0, i*7)
				value := float64(54 + (i*13)%31)
				page.Results.Trend = append(page.Results.Trend, HomeTrendPoint{
					SendDate: day, ClosedOn: day.AddDate(0, 0, 5), Value: &value,
				})
			}
			page.Today = start.AddDate(0, 0, tc.n*7+1)
			if tc.open {
				send := start.AddDate(0, 0, tc.n*7)
				page.Admin.Snapshot = &survey.FrozenSnapshot{
					State: "Open", Timing: survey.SnapshotTiming{SendDate: send, Deadline: survey.SnapshotDeadline(send, 1)},
				}
			}
			if tc.draft {
				send := start.AddDate(0, 0, (tc.n+1)*7)
				page.Admin.Draft = &survey.SnapshotTiming{SendDate: send}
			}
			assertGolden(t, fmt.Sprintf("overview_timeline_%s.svg", tc.name), timelineSVG(buildTimeline(page)))
		})
	}
}
