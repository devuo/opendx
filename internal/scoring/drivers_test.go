package scoring_test

import (
	"math"
	"testing"

	"github.com/devuo/opendx/internal/scoring"
)

func TestDriverScore(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ratings []int
		size    int
		want    float64
	}{
		{"top two of five", []int{1, 2, 3, 4, 5}, 5, 40},
		{"excludes not applicable", []int{0, 3, 4, 5}, 3, 200.0 / 3},
		{"below minimum", []int{0, 4, 5}, 2, 0},
		{"no answers", []int{0, 0, 0}, 0, 0},
		{"zero is a score", []int{1, 2, 3}, 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.Driver(tc.ratings)
			if got.SampleSize != tc.size || got.Suppressed != (tc.size < 3) || math.Abs(got.Value-tc.want) > 1e-9 {
				t.Fatalf("score = %+v, want size %d and value %v", got, tc.size, tc.want)
			}
		})
	}
}

func TestExperienceIndex(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drivers [][]int
		want    float64
		hidden  bool
	}{
		{"unweighted mean", [][]int{{4, 4, 5}, {1, 1, 1, 1, 1, 1}}, 50, false},
		{"excludes suppressed Drivers", [][]int{{4, 4, 5}, {1, 1}}, 100, false},
		{"all suppressed", [][]int{{4, 4}, {0, 0, 0}}, 0, true},
		{"no Drivers", nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var scores []scoring.Score
			for _, ratings := range tc.drivers {
				scores = append(scores, scoring.Driver(ratings))
			}
			value, available := scoring.ExperienceIndex(scores)
			if available == tc.hidden || value != tc.want {
				t.Fatalf("index = %v, available %v", value, available)
			}
		})
	}
}

func TestOutcomeScore(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers []float64
		size    int
		want    float64
	}{
		{"top two of five", []float64{1, 2, 3, 4, 5}, 5, 40},
		{"all favorable", []float64{4, 5, 5}, 3, 100},
		{"below minimum", []float64{5, 5}, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.Outcome(tc.answers)
			if got.SampleSize != tc.size || got.Suppressed != (tc.size < 3) || math.Abs(got.Value-tc.want) > 1e-9 {
				t.Fatalf("score = %+v, want size %d and value %v", got, tc.size, tc.want)
			}
		})
	}
}

func TestTimeLoss(t *testing.T) {
	for _, tc := range []struct {
		name     string
		percents []float64
		size     int
		want     float64
	}{
		{"mean of chosen percentages", []float64{0, 10, 20}, 3, 10},
		{"50% or more counts as 50", []float64{50, 80, 20}, 3, 40},
		{"below minimum", []float64{10, 20}, 2, 0},
		{"no answers", nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.TimeLoss(tc.percents)
			if got.SampleSize != tc.size || got.Suppressed != (tc.size < 3) || math.Abs(got.Value-tc.want) > 1e-9 {
				t.Fatalf("time loss = %+v, want size %d and value %v", got, tc.size, tc.want)
			}
		})
	}
}

func TestDriverDistribution(t *testing.T) {
	for _, tc := range []struct {
		name            string
		ratings         []int
		bad, soSo, good float64
		average         float64
		size            int
	}{
		{"one of each band", []int{1, 2, 3, 4, 5}, 40, 20, 40, 3, 5},
		{"excludes not applicable", []int{0, 1, 3, 5}, 100.0 / 3, 100.0 / 3, 100.0 / 3, 3, 3},
		{"all good", []int{4, 5, 5, 4}, 0, 0, 100, 4.5, 4},
		{"below minimum", []int{0, 4, 5}, 0, 0, 0, 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.DriverDistribution(tc.ratings)
			near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
			if got.SampleSize != tc.size || got.Suppressed != (tc.size < 3) ||
				!near(got.Bad, tc.bad) || !near(got.SoSo, tc.soSo) || !near(got.Good, tc.good) || !near(got.Average, tc.average) {
				t.Fatalf("distribution = %+v, want %v/%v/%v average %v size %d", got, tc.bad, tc.soSo, tc.good, tc.average, tc.size)
			}
		})
	}
}
