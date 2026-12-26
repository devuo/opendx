package views_test

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/web/views"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func TestTrendLine(t *testing.T) {
	value := func(v float64) *float64 { return &v }
	point := func(day int, v *float64) results.TrendPoint {
		return results.TrendPoint{Snapshot: results.Snapshot{ID: day, SendDate: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)}, Value: v}
	}
	for _, tc := range []struct {
		name   string
		points []results.TrendPoint
		max    float64
	}{
		{"single", []results.TrendPoint{point(1, value(40))}, 100},
		{"rising", []results.TrendPoint{point(1, value(20)), point(8, value(55)), point(15, value(80))}, 100},
		{"hidden_point", []results.TrendPoint{point(1, value(10)), point(8, nil), point(15, value(30))}, 50},
		{"capped", []results.TrendPoint{point(1, value(0)), point(8, value(60))}, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := views.TrendLine("Speed", tc.points, tc.max, false).Render(context.Background(), &buf); err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", "trend_"+tc.name+".svg")
			if *update {
				if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), want) {
				t.Errorf("trend SVG differs from %s:\n%s", golden, buf.String())
			}
		})
	}
}
