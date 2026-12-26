package views

import (
	"bytes"
	"context"
	"flag"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/devuo/opendx/internal/results"
)

// updating reports the -update flag, which trend_test.go registers for the
// whole test binary.
func updating() bool {
	f := flag.Lookup("update")
	return f != nil && f.Value.String() == "true"
}

func assertGolden(t *testing.T, name string, component templ.Component) {
	t.Helper()
	var buf bytes.Buffer
	if err := component.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	buf.WriteByte('\n')
	path := filepath.Join("testdata", name)
	if updating() {
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("%s differs from its golden file (run go test -update after checking the change):\n got: %s\nwant: %s", path, buf.Bytes(), want)
	}
}

func snapshotOn(id int, month time.Month, day int) results.Snapshot {
	return results.Snapshot{ID: id, SendDate: time.Date(2026, month, day, 0, 0, 0, 0, time.UTC)}
}

// The trend covers every case: published, suppressed and not asked.
var trend = []results.DriverTrendPoint{
	{Snapshot: snapshotOn(1, 6, 1), Asked: true, Distribution: &results.Distribution{Bad: 50, SoSo: 25, Good: 25, Average: 2.5}},
	{Snapshot: snapshotOn(2, 7, 6), Asked: true},
	{Snapshot: snapshotOn(3, 8, 3), Asked: true, Distribution: &results.Distribution{Bad: 20, SoSo: 30, Good: 50, Average: 3.4}},
	{Snapshot: snapshotOn(4, 9, 7)},
	{Snapshot: snapshotOn(5, 10, 5), Asked: true, Distribution: &results.Distribution{Bad: 10, SoSo: 20, Good: 70, Average: 4.1}},
}

func TestDistributionChartGolden(t *testing.T) {
	assertGolden(t, "distribution.svg", distributionSVG(newDistributionChart(results.Distribution{Bad: 22.2, SoSo: 22.2, Good: 55.6})))
}

func TestAverageTrendChartGolden(t *testing.T) {
	assertGolden(t, "average_trend.svg", averageTrendSVG(newAverageTrendChart(trend)))
}

func TestDistributionTrendChartGolden(t *testing.T) {
	assertGolden(t, "distribution_trend.svg", distributionTrendSVG(newDistributionTrendChart(trend)))
}

func TestBumpChartGolden(t *testing.T) {
	snapshots := []results.Snapshot{snapshotOn(1, 6, 1), snapshotOn(2, 7, 6), snapshotOn(3, 8, 3)}
	drivers := []results.RankedDriver{
		{Key: "documentation", Name: "Documentation", Ranks: []int{1, 0, 2}},
		{Key: "focus_time", Name: "Focus time", Ranks: []int{2, 1, 1}},
		{Key: "build_speed", Name: "Build speed", Ranks: []int{3, 2, 3}},
	}
	assertGolden(t, "bump.svg", bumpSVG(newBumpChart(snapshots, drivers, "documentation")))
}

func TestBumpChartSeparatesTiedDrivers(t *testing.T) {
	snapshots := []results.Snapshot{snapshotOn(1, 6, 1), snapshotOn(2, 7, 6)}
	drivers := []results.RankedDriver{
		{Key: "documentation", Name: "Documentation", Ranks: []int{1, 1}},
		{Key: "focus_time", Name: "Focus time", Ranks: []int{1, 1}},
		{Key: "build_speed", Name: "Build speed", Ranks: []int{3, 3}},
	}
	chart := bumpSVG(newBumpChart(snapshots, drivers, "documentation"))
	assertGolden(t, "bump_ties.svg", chart)

	var buf bytes.Buffer
	if err := chart.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	svg := buf.String()
	label := func(name string) string {
		m := regexp.MustCompile(`<text [^>]*y="([^"]+)"[^>]*>` + name + `</text>`).FindStringSubmatch(svg)
		if m == nil {
			t.Fatalf("missing label %s", name)
		}
		return m[1]
	}
	path := func(name string) string {
		m := regexp.MustCompile(`<path d="([^"]+)"[^>]*></path> <circle[^>]*><title>` + name + `,`).FindStringSubmatch(svg)
		if m == nil {
			t.Fatalf("missing line %s", name)
		}
		return m[1]
	}
	if label("Documentation") == label("Focus time") || path("Documentation") == path("Focus time") {
		t.Errorf("tied Drivers share a label position or a line:\n%s", svg)
	}
}

func TestBumpChartKeepsCrowdedLabelsInside(t *testing.T) {
	snapshots := []results.Snapshot{snapshotOn(1, 6, 1), snapshotOn(2, 7, 6)}
	var drivers []results.RankedDriver
	for _, name := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		drivers = append(drivers, results.RankedDriver{Key: name, Name: name, Ranks: []int{1, 1}})
	}
	drivers = append(drivers, results.RankedDriver{Key: "echo", Name: "Echo", Ranks: []int{5, 5}})
	chart := bumpSVG(newBumpChart(snapshots, drivers, "Alpha"))
	assertGolden(t, "bump_crowded.svg", chart)

	var buf bytes.Buffer
	if err := chart.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	svg := buf.String()
	height := 260.0
	var labels []float64
	for _, m := range regexp.MustCompile(`<text x="[^"]+" y="([^"]+)" font-size="12" stroke="none"[^>]*>([A-Za-z]+)</text>`).FindAllStringSubmatch(svg, -1) {
		y, _ := strconv.ParseFloat(m[1], 64)
		if y-12 < 0 || y > height {
			t.Errorf("label %s at y=%v is outside the chart", m[2], y)
		}
		labels = append(labels, y)
	}
	if len(labels) != 5 {
		t.Fatalf("expected 5 labels, got %v", labels)
	}
	slices.Sort(labels)
	for i := 1; i < len(labels); i++ {
		if labels[i]-labels[i-1] < 14 {
			t.Errorf("labels overlap: %v", labels)
		}
	}
	for _, m := range regexp.MustCompile(`<circle cx="[^"]+" cy="([^"]+)" r="5"`).FindAllStringSubmatch(svg, -1) {
		if y, _ := strconv.ParseFloat(m[1], 64); y-5 < 0 || y+5 > height {
			t.Errorf("point at y=%v is outside the chart", y)
		}
	}
}

func TestBumpChartFitsEveryLabel(t *testing.T) {
	snapshots := []results.Snapshot{snapshotOn(1, 6, 1)}
	var drivers []results.RankedDriver
	for i := range 20 {
		name := "Driver" + string(rune('A'+i))
		drivers = append(drivers, results.RankedDriver{Key: name, Name: name, Ranks: []int{i + 1}})
	}
	var buf bytes.Buffer
	if err := bumpSVG(newBumpChart(snapshots, drivers, "DriverA")).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	svg := buf.String()
	box := regexp.MustCompile(`viewBox="0 0 [0-9.]+ ([0-9.]+)"`).FindStringSubmatch(svg)
	height, _ := strconv.ParseFloat(box[1], 64)
	var labels []float64
	for _, m := range regexp.MustCompile(`<text x="[^"]+" y="([^"]+)" font-size="12" stroke="none"[^>]*>Driver[A-Z]</text>`).FindAllStringSubmatch(svg, -1) {
		y, _ := strconv.ParseFloat(m[1], 64)
		if y-12 < 0 || y > height {
			t.Errorf("label at y=%v is outside the chart (height %v)", y, height)
		}
		labels = append(labels, y)
	}
	if len(labels) != 20 {
		t.Fatalf("expected 20 labels, got %d", len(labels))
	}
	slices.Sort(labels)
	for i := 1; i < len(labels); i++ {
		if labels[i]-labels[i-1] < 14 {
			t.Fatalf("labels overlap: %v", labels)
		}
	}
}

func TestBumpChartKeepsLargeTiesInside(t *testing.T) {
	snapshots := []results.Snapshot{snapshotOn(1, 6, 1)}
	drivers := []results.RankedDriver{{Key: "first", Name: "First", Ranks: []int{1}}}
	for i := range 15 {
		name := "Tied" + string(rune('A'+i))
		drivers = append(drivers, results.RankedDriver{Key: name, Name: name, Ranks: []int{2}})
	}
	var buf bytes.Buffer
	if err := bumpSVG(newBumpChart(snapshots, drivers, "first")).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	svg := buf.String()
	box := regexp.MustCompile(`viewBox="0 0 [0-9.]+ ([0-9.]+)"`).FindStringSubmatch(svg)
	height, _ := strconv.ParseFloat(box[1], 64)
	var points []float64
	for _, m := range regexp.MustCompile(`<circle cx="[^"]+" cy="([^"]+)" r="5"`).FindAllStringSubmatch(svg, -1) {
		y, _ := strconv.ParseFloat(m[1], 64)
		if y-5 < 0 || y+5 > height {
			t.Errorf("point at y=%v is outside the chart (height %v)", y, height)
		}
		points = append(points, y)
	}
	if len(points) != 16 {
		t.Fatalf("expected 16 points, got %d", len(points))
	}
	slices.Sort(points)
	for i := 1; i < len(points); i++ {
		if points[i] == points[i-1] {
			t.Fatalf("tied points share a position: %v", points)
		}
	}
}

func TestBumpChartLabelsNeverOverlapAcrossSnapshots(t *testing.T) {
	var snapshots []results.Snapshot
	for i := range 12 {
		snapshots = append(snapshots, snapshotOn(i+1, time.Month(i+1), 1))
	}
	documentation := make([]int, 12)
	documentation[10] = 1 // ends at rank 1 in the penultimate Snapshot
	focus := make([]int, 12)
	focus[10], focus[11] = 2, 1
	drivers := []results.RankedDriver{
		{Key: "documentation", Name: "Documentation", Ranks: documentation},
		{Key: "focus_time", Name: "Focus time", Ranks: focus},
	}
	var buf bytes.Buffer
	if err := bumpSVG(newBumpChart(snapshots, drivers, "documentation")).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	type box struct{ x, y float64 }
	var labels []box
	for _, m := range regexp.MustCompile(`<text x="([^"]+)" y="([^"]+)" font-size="12" stroke="none"[^>]*>(Documentation|Focus time)</text>`).FindAllStringSubmatch(buf.String(), -1) {
		x, _ := strconv.ParseFloat(m[1], 64)
		y, _ := strconv.ParseFloat(m[2], 64)
		labels = append(labels, box{x, y})
	}
	if len(labels) != 2 {
		t.Fatalf("expected 2 labels, got %v", labels)
	}
	// A label is about 100 units wide and 14 tall.
	deltaX, dy := math.Abs(labels[0].x-labels[1].x), math.Abs(labels[0].y-labels[1].y)
	if deltaX < 100 && dy < 14 {
		t.Errorf("labels overlap: %v", labels)
	}
}

func TestBumpChartFitsLongDriverName(t *testing.T) {
	const name = "Cross-team Communication and Collaboration"
	chart := newBumpChart([]results.Snapshot{snapshotOn(1, time.January, 1)}, []results.RankedDriver{
		{Key: "collaboration", Name: name, Ranks: []int{1}},
	}, "collaboration")
	if room := chart.Frame.Width - chart.Series[0].Label.X; room < float64(len(name))*12 {
		t.Errorf("long Driver name has only %.1f units of horizontal space", room)
	}
}

func TestBumpChartSpacesSnapshotDates(t *testing.T) {
	var snapshots []results.Snapshot
	for i := range 12 {
		snapshots = append(snapshots, snapshotOn(i+1, time.Month(i+1), 1))
	}
	chart := newBumpChart(snapshots, nil, "")
	for i := 1; i < len(chart.Dates); i++ {
		if gap := chart.Dates[i].X - chart.Dates[i-1].X; gap < 72 {
			t.Errorf("%s and %s are only %.1f units apart", chart.Dates[i-1].Label, chart.Dates[i].Label, gap)
		}
	}
}

func TestAllocationChartGolden(t *testing.T) {
	categories := []string{"Features", "Bugs", "Meetings"}
	split := &results.AllocationSplit{Shares: []float64{50, 33.3, 16.7}, SampleSize: 6}
	for name, bars := range map[string][]allocationBar{
		"allocation":            {{Label: "2026-10-05", Split: split}, {Label: "2026-09-07", Split: &results.AllocationSplit{Shares: []float64{40, 40, 20}, SampleSize: 4}}},
		"allocation_hidden":     {{Label: "2026-10-05"}, {Label: "2026-09-07", NotAsked: true}},
		"allocation_no_compare": {{Label: "2026-10-05", Split: split}},
	} {
		t.Run(name, func(t *testing.T) {
			assertGolden(t, name+".svg", allocationSVG(newAllocationChart(categories, bars)))
		})
	}
}
