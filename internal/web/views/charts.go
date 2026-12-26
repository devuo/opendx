package views

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/devuo/opendx/internal/results"
)

// Charts are SVG drawn on the server. The geometry lives here so the templ
// components only place shapes; golden files in testdata pin the output.

const (
	badColor   = "#be123c" // rose-700
	soSoColor  = "#d97706" // amber-600
	goodColor  = "#047857" // emerald-700
	lineColor  = "#4f46e5" // indigo-600
	mutedColor = "#cbd5e1" // slate-300
	axisColor  = "#e2e8f0" // slate-200
	labelColor = "#475569" // slate-600
)

// seriesColors tell lines apart when every Driver is highlighted.
var seriesColors = []string{"#0ea5e9", "#f97316", "#10b981", "#e11d48", "#8b5cf6", "#ca8a04", "#14b8a6", "#db2777"}

func px(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

type chartFrame struct {
	Width, Height            float64
	Left, Right, Top, Bottom float64
}

func (f chartFrame) plotWidth() float64  { return f.Width - f.Left - f.Right }
func (f chartFrame) plotHeight() float64 { return f.Height - f.Top - f.Bottom }
func (f chartFrame) viewBox() string     { return "0 0 " + px(f.Width) + " " + px(f.Height) }

// slotX centres item i of n across the plot.
func (f chartFrame) slotX(i, n int) float64 {
	return f.Left + (float64(i)+0.5)*f.plotWidth()/float64(n)
}

type gridLine struct {
	Y     float64
	Label string
}

type axisLabel struct {
	X     float64
	Label string
}

type marker struct {
	X, Y  float64
	Title string
}

type textMarker struct {
	X, Y        float64
	Label, Text string
}

// polyline joins runs of present points; a missing point breaks the line.
func polyline(points []*marker) string {
	var b strings.Builder
	run := 0
	for _, p := range points {
		if p == nil {
			run = 0
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		if run == 0 {
			b.WriteString("M")
		} else {
			b.WriteString("L")
		}
		b.WriteString(px(p.X) + " " + px(p.Y))
		run++
	}
	return b.String()
}

type bandSegment struct {
	X, Y, Width, Height float64
	Color, Label        string
}

// distributionBand lays Bad, So-so and Good out left to right.
func distributionBand(d results.Distribution, x, y, width, height float64) []bandSegment {
	var segments []bandSegment
	for _, part := range []struct {
		value        float64
		color, label string
	}{{d.Bad, badColor, "Bad"}, {d.SoSo, soSoColor, "So-so"}, {d.Good, goodColor, "Good"}} {
		w := width * part.value / 100
		segments = append(segments, bandSegment{X: x, Y: y, Width: w, Height: height, Color: part.color, Label: part.label + " " + percent(part.value)})
		x += w
	}
	return segments
}

type distributionChart struct {
	Frame    chartFrame
	Segments []bandSegment
	Labels   []axisLabel
}

func newDistributionChart(d results.Distribution) distributionChart {
	c := distributionChart{Frame: chartFrame{Width: 640, Height: 64, Top: 4, Bottom: 28}}
	c.Segments = distributionBand(d, 0, c.Frame.Top, c.Frame.Width, c.Frame.plotHeight())
	for i, s := range c.Segments {
		c.Labels = append(c.Labels, axisLabel{X: c.Frame.slotX(i, 3), Label: s.Label})
	}
	return c
}

type averageTrendChart struct {
	Frame   chartFrame
	Grid    []gridLine
	Dates   []axisLabel
	Path    string
	Points  []marker
	Missing []textMarker
}

// Keep each date readable even when the Snapshot history exceeds the viewport.
func driverTrendFrame(n int) chartFrame {
	return chartFrame{Width: max(360, 56+96*float64(n)), Height: 220, Left: 40, Right: 16, Top: 16, Bottom: 36}
}

func newAverageTrendChart(points []results.DriverTrendPoint) averageTrendChart {
	c := averageTrendChart{Frame: driverTrendFrame(len(points))}
	y := func(v float64) float64 { return c.Frame.Top + (5-v)/4*c.Frame.plotHeight() }
	for v := 5; v >= 1; v-- {
		c.Grid = append(c.Grid, gridLine{Y: y(float64(v)), Label: strconv.Itoa(v)})
	}
	line := make([]*marker, len(points))
	for i, p := range points {
		x := c.Frame.slotX(i, len(points))
		date := ShortDate(p.Snapshot.SendDate)
		c.Dates = append(c.Dates, axisLabel{X: x, Label: date})
		switch {
		case !p.Asked:
			c.Missing = append(c.Missing, textMarker{X: x, Y: y(3), Label: date + ": not asked", Text: "Not asked"})
		case p.Distribution == nil:
			c.Missing = append(c.Missing, textMarker{X: x, Y: y(3), Label: date + ": hidden", Text: "Hidden"})
		default:
			m := marker{X: x, Y: y(p.Distribution.Average), Title: fmt.Sprintf("%s: average %.1f", date, p.Distribution.Average)}
			c.Points = append(c.Points, m)
			line[i] = &m
		}
	}
	c.Path = polyline(line)
	return c
}

type stackedColumn struct {
	Title    string
	Segments []bandSegment
}

type distributionTrendChart struct {
	Frame   chartFrame
	Grid    []gridLine
	Dates   []axisLabel
	Columns []stackedColumn
	Missing []textMarker
}

func newDistributionTrendChart(points []results.DriverTrendPoint) distributionTrendChart {
	c := distributionTrendChart{Frame: driverTrendFrame(len(points))}
	h := c.Frame.plotHeight()
	for v := 100; v >= 0; v -= 50 {
		c.Grid = append(c.Grid, gridLine{Y: c.Frame.Top + float64(100-v)/100*h, Label: strconv.Itoa(v) + "%"})
	}
	width := min(48, 0.6*c.Frame.plotWidth()/float64(max(len(points), 1)))
	for i, p := range points {
		x := c.Frame.slotX(i, len(points))
		date := ShortDate(p.Snapshot.SendDate)
		c.Dates = append(c.Dates, axisLabel{X: x, Label: date})
		middle := c.Frame.Top + h/2
		switch {
		case !p.Asked:
			c.Missing = append(c.Missing, textMarker{X: x, Y: middle, Label: date + ": not asked", Text: "Not asked"})
		case p.Distribution == nil:
			c.Missing = append(c.Missing, textMarker{X: x, Y: middle, Label: date + ": hidden", Text: "Hidden"})
		default:
			d := *p.Distribution
			column := stackedColumn{Title: fmt.Sprintf("%s: Bad %s, So-so %s, Good %s", date, percent(d.Bad), percent(d.SoSo), percent(d.Good))}
			// Bad on top, Good at the bottom.
			top := c.Frame.Top
			for _, part := range []struct {
				value float64
				color string
			}{{d.Bad, badColor}, {d.SoSo, soSoColor}, {d.Good, goodColor}} {
				segment := h * part.value / 100
				column.Segments = append(column.Segments, bandSegment{X: x - width/2, Y: top, Width: width, Height: segment, Color: part.color})
				top += segment
			}
			c.Columns = append(c.Columns, column)
		}
	}
	return c
}

type bumpSeries struct {
	Name, Path, Color string
	Current           bool
	Points            []marker
	Label             *axisLabel
	LabelY            float64
	Leader            string // dotted line from the line's end to its label
}

type bumpChart struct {
	Frame  chartFrame
	Grid   []gridLine
	Dates  []axisLabel
	Series []bumpSeries
}

// newBumpChart draws every ranked Driver; the current Driver is drawn last so
// it sits on top.
func newBumpChart(snapshots []results.Snapshot, drivers []results.RankedDriver, current string) bumpChart {
	c := bumpChart{Frame: chartFrame{Height: 260, Left: 40, Right: 140, Top: 28, Bottom: 44}}
	// Labels share one column right of the plot. Grow the chart so every
	// label fits at labelSpacing.
	labels := 0
	for _, d := range drivers {
		if slices.ContainsFunc(d.Ranks, func(rank int) bool { return rank > 0 }) {
			labels++
			// Reserve room for the label inset, wide glyphs, and right padding.
			c.Frame.Right = max(c.Frame.Right, 24+16*float64(utf8.RuneCountInString(d.Name)))
		}
	}
	// Keep full dates readable as the Snapshot history grows.
	const dateSpacing = 80
	c.Frame.Width = c.Frame.Left + max(460, dateSpacing*float64(len(snapshots))) + c.Frame.Right
	// layoutLabels may use 4px beyond the plot at each end.
	c.Frame.Height = max(c.Frame.Height, c.Frame.Top+c.Frame.Bottom+float64(labels-1)*labelSpacing-8)
	maxRank := 1
	for _, d := range drivers {
		for _, r := range d.Ranks {
			maxRank = max(maxRank, r)
		}
	}
	y := func(rank int) float64 {
		if maxRank == 1 {
			return c.Frame.Top + c.Frame.plotHeight()/2
		}
		return c.Frame.Top + float64(rank-1)/float64(maxRank-1)*c.Frame.plotHeight()
	}
	for r := 1; r <= maxRank; r++ {
		c.Grid = append(c.Grid, gridLine{Y: y(r), Label: "#" + strconv.Itoa(r)})
	}
	for i, s := range snapshots {
		c.Dates = append(c.Dates, axisLabel{X: c.Frame.slotX(i, len(snapshots)), Label: ShortDate(s.SendDate)})
	}
	// Drivers that share a rank are fanned out a little around it, and labels
	// that would land on the same spot are stacked, so ties stay readable.
	gap := c.Frame.plotHeight()
	if maxRank > 1 {
		gap /= float64(maxRank - 1)
	}
	type spot struct{ snapshot, rank int }
	tied := make(map[spot][]int)
	for i, d := range drivers {
		for j, rank := range d.Ranks {
			if rank > 0 {
				tied[spot{j, rank}] = append(tied[spot{j, rank}], i)
			}
		}
	}
	// fan spreads a tied group around its rank, shifted as a whole so that a
	// large tie at the top or bottom rank stays inside the plot.
	fan := func(group []int, i int, rank int) float64 {
		k := float64(len(group))
		step := min(8, gap/(k+1))
		if k > 1 {
			step = min(step, c.Frame.plotHeight()/(k-1))
		}
		span := (k - 1) * step
		start := y(rank) - span/2
		start = max(c.Frame.Top, min(start, c.Frame.Top+c.Frame.plotHeight()-span))
		return start + float64(slices.Index(group, i))*step
	}
	var others, highlighted []bumpSeries
	for i, d := range drivers {
		series := bumpSeries{Name: d.Name, Current: d.Key == current, Color: seriesColors[i%len(seriesColors)]}
		line := make([]*marker, len(d.Ranks))
		for j, rank := range d.Ranks {
			if rank == 0 {
				continue
			}
			group := tied[spot{j, rank}]
			m := marker{X: c.Frame.slotX(j, len(snapshots)), Y: fan(group, i, rank), Title: fmt.Sprintf("%s, %s: rank %d", d.Name, ShortDate(snapshots[j].SendDate), rank)}
			series.Points = append(series.Points, m)
			line[j] = &m
		}
		if len(series.Points) == 0 {
			continue
		}
		last := series.Points[len(series.Points)-1]
		series.Label = &axisLabel{X: c.Frame.Width - c.Frame.Right + 12, Label: d.Name}
		series.LabelY = last.Y
		series.Path = polyline(line)
		if series.Current {
			series.Color = lineColor
			highlighted = append(highlighted, series)
		} else {
			others = append(others, series)
		}
	}
	c.Series = append(others, highlighted...)
	layoutLabels(c.Series, c.Frame)
	for i, s := range c.Series {
		last := s.Points[len(s.Points)-1]
		c.Series[i].Leader = "M" + px(last.X+6) + " " + px(last.Y) + " L" + px(s.Label.X-4) + " " + px(s.LabelY)
	}
	return c
}

// labelSpacing is the vertical room one 12px label needs.
const labelSpacing = 14

// layoutLabels moves labels apart so none overlap, keeping each as near its
// line as it can while staying inside the chart. All bump labels share one x.
func layoutLabels(series []bumpSeries, frame chartFrame) {
	top, bottom := frame.Top-4, frame.Height-frame.Bottom+4 // baseline offsets are added when drawing
	columns := make(map[float64][]int)
	for i, s := range series {
		columns[s.Label.X] = append(columns[s.Label.X], i)
	}
	for _, column := range columns {
		slices.SortStableFunc(column, func(a, b int) int { return cmp.Compare(series[a].LabelY, series[b].LabelY) })
		ys := make([]float64, len(column))
		for k, i := range column {
			ys[k] = series[i].LabelY
		}
		// Centre each run of crowded labels on the lines it labels, then
		// push runs apart and back inside the chart.
		for k := range ys {
			if k > 0 && ys[k] < ys[k-1]+labelSpacing {
				start := k
				for start > 0 && ys[start] < ys[start-1]+labelSpacing {
					start--
				}
				var sum float64
				for _, i := range column[start : k+1] {
					sum += series[i].LabelY
				}
				first := sum/float64(k+1-start) - float64(k-start)*labelSpacing/2
				for m := start; m <= k; m++ {
					ys[m] = first + float64(m-start)*labelSpacing
				}
			}
		}
		for k := range ys {
			if k == 0 {
				ys[k] = max(ys[k], top)
			} else {
				ys[k] = max(ys[k], ys[k-1]+labelSpacing)
			}
		}
		for k := len(ys) - 1; k >= 0; k-- {
			if k == len(ys)-1 {
				ys[k] = min(ys[k], bottom)
			} else {
				ys[k] = min(ys[k], ys[k+1]-labelSpacing)
			}
		}
		for k, i := range column {
			series[i].LabelY = max(ys[k], top)
		}
	}
}

// allocationBar is one Snapshot's row in an Allocation chart. A nil split is
// hidden; NotAsked marks a comparison Snapshot without the question.
type allocationBar struct {
	Label    string
	Split    *results.AllocationSplit
	NotAsked bool
}

type allocationRow struct {
	Label    axisLabel
	Y        float64
	Segments []bandSegment
	Missing  *textMarker
}

type allocationChart struct {
	Frame chartFrame
	Rows  []allocationRow
}

func allocationColor(i int) string { return seriesColors[i%len(seriesColors)] }

// newAllocationChart stacks each Snapshot's average split left to right, one
// bar per Snapshot, in category order.
func newAllocationChart(categories []string, bars []allocationBar) allocationChart {
	const barHeight, gap = 28.0, 12.0
	c := allocationChart{Frame: chartFrame{Width: 640, Left: 150, Right: 8, Top: 4, Bottom: 4}}
	c.Frame.Height = c.Frame.Top + c.Frame.Bottom + float64(len(bars))*(barHeight+gap) - gap
	for i, bar := range bars {
		y := c.Frame.Top + float64(i)*(barHeight+gap)
		row := allocationRow{Label: axisLabel{X: c.Frame.Left - 8, Label: bar.Label}, Y: y + barHeight/2 + 4}
		switch {
		case bar.NotAsked:
			row.Missing = &textMarker{X: c.Frame.Left + c.Frame.plotWidth()/2, Y: row.Y, Label: bar.Label + ": not asked", Text: "Not asked"}
		case bar.Split == nil:
			row.Missing = &textMarker{X: c.Frame.Left + c.Frame.plotWidth()/2, Y: row.Y, Label: bar.Label + ": hidden", Text: "Hidden"}
		default:
			x := c.Frame.Left
			for j, share := range bar.Split.Shares {
				w := c.Frame.plotWidth() * share / 100
				label := ""
				if j < len(categories) {
					label = categories[j]
				}
				row.Segments = append(row.Segments, bandSegment{X: x, Y: y, Width: w, Height: barHeight, Color: allocationColor(j), Label: label + ": " + percent(share)})
				x += w
			}
		}
		c.Rows = append(c.Rows, row)
	}
	return c
}
