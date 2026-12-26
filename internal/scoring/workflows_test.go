package scoring_test

import (
	"math"
	"testing"

	"github.com/devuo/opendx/internal/scoring"
)

func ptr(v float64) *float64 { return &v }

func TestWorkflowScore(t *testing.T) {
	for _, tc := range []struct {
		name         string
		answers      []float64
		min, max     *float64
		size         int
		average, in  float64
		hiddenWanted bool
	}{
		{"upper bound is inclusive", []float64{0.5, 1.5, 3, 6}, nil, ptr(1.5), 4, 2.75, 50, false},
		{"lower bound only", []float64{40, 20, 10, 3, 0.5}, ptr(10), nil, 5, 14.7, 60, false},
		{"closed range", []float64{1, 2, 3, 4, 5, 6}, ptr(2), ptr(4), 6, 3.5, 50, false},
		{"nobody in target", []float64{10, 10, 10}, nil, ptr(2), 3, 10, 0, false},
		{"below minimum", []float64{1, 2}, nil, ptr(2), 2, 0, 0, true},
		{"no answers", nil, nil, ptr(2), 0, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.Workflow(tc.answers, tc.min, tc.max)
			if got.SampleSize != tc.size || got.Suppressed != tc.hiddenWanted {
				t.Fatalf("score = %+v, want size %d, suppressed %v", got, tc.size, tc.hiddenWanted)
			}
			if math.Abs(got.Average-tc.average) > 1e-9 || math.Abs(got.InTarget-tc.in) > 1e-9 {
				t.Fatalf("score = %+v, want average %v and %% in target %v", got, tc.average, tc.in)
			}
		})
	}
}

func TestAnnualizedCost(t *testing.T) {
	for _, tc := range []struct{ weekly, want float64 }{{0, 0}, {2.75, 132}, {10, 480}} {
		if got := scoring.AnnualizedCost(tc.weekly); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("AnnualizedCost(%v) = %v, want %v", tc.weekly, got, tc.want)
		}
	}
}

func TestInOptimalRange(t *testing.T) {
	for _, tc := range []struct {
		value    float64
		min, max *float64
		want     bool
	}{
		{2, nil, ptr(2), true},
		{2.5, nil, ptr(2), false},
		{10, ptr(10), nil, true},
		{9, ptr(10), nil, false},
		{3, ptr(2), ptr(4), true},
		{5, ptr(2), ptr(4), false},
	} {
		if got := scoring.InOptimalRange(tc.value, tc.min, tc.max); got != tc.want {
			t.Errorf("InOptimalRange(%v, %v, %v) = %v, want %v", tc.value, tc.min, tc.max, got, tc.want)
		}
	}
}
