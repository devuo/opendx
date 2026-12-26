//go:build tlacheck

package survey

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/scoring"
)

// Read only tuples deliberately printed by the case exporters. Count distinct
// inputs so a missing export or a change to TLC formatting fails visibly.
func modelCases(t *testing.T, model string, want int, check func(string) string) {
	t.Helper()
	f, err := os.Open("../../bin/" + model + ".log")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seen := map[string]bool{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		row := strings.TrimSpace(s.Text())
		if !strings.HasPrefix(row, `<<"opendx",`) {
			continue
		}
		key := check(row)
		if seen[key] {
			t.Fatalf("duplicate input: %s", row)
		}
		seen[key] = true
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != want {
		t.Fatalf("%s emitted %d distinct cases, want %d", model, len(seen), want)
	}
	t.Logf("%d distinct inputs matched %s", want, model)
}

func TestModelClosePolicy(t *testing.T) {
	// Monday at midnight UTC. A full roster of completed surveys would
	// already have closed automatically, so that state never reaches CanClose.
	monday := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	modelCases(t, "CloseCases", 756, func(row string) string {
		var total, finished, weeks, day int
		var eligible, overdue bool
		if _, err := fmt.Sscanf(row, `<<"opendx", %d, %d, %d, %d, %t, %t>>`, &total, &finished, &weeks, &day, &eligible, &overdue); err != nil {
			t.Fatalf("%s: %v", row, err)
		}
		timing := SnapshotTiming{SendDate: monday, Weeks: weeks, Deadline: SnapshotDeadline(monday, weeks)}
		now := monday.AddDate(0, 0, day)
		count := ResponseCount{Total: total, Finished: finished}
		if (timing.closeReason(now, count) != "") != eligible || now.After(timing.Deadline) != overdue {
			t.Errorf("Go close or deadline differs from TLC: %s", row)
		}
		return fmt.Sprint(total, finished, weeks, day)
	})
}

func TestModelDriverPublication(t *testing.T) {
	// All assignments of pending, N/A, unfavorable and favorable to four People.
	modelCases(t, "DriverCases", 256, func(row string) string {
		var answers [4]int
		var count, positive int
		var visible bool
		if _, err := fmt.Sscanf(row, `<<"opendx", %d, %d, %d, %d, %t, %d, %d>>`, &answers[0], &answers[1], &answers[2], &answers[3], &visible, &count, &positive); err != nil {
			t.Fatalf("%s: %v", row, err)
		}
		var submitted []int
		for _, answer := range answers {
			if answer != 9 {
				submitted = append(submitted, answer)
			}
		}
		got := scoring.Driver(submitted)
		if got.Suppressed == visible || (visible && (got.SampleSize != count || got.Value != 100*float64(positive)/float64(count))) {
			t.Errorf("Go score %+v differs from TLC: %s", got, row)
		}
		return fmt.Sprint(answers)
	})
}
