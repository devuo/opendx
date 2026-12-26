package scoring_test

import (
	"math"
	"testing"

	"github.com/devuo/opendx/internal/scoring"
)

func TestCSATScore(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ratings []int
		size    int
		want    float64
	}{
		{"satisfied or very satisfied", []int{1, 2, 3, 4, 5}, 5, 40},
		{"excludes not applicable", []int{0, 0, 2, 4, 5}, 3, 200.0 / 3},
		{"below minimum after not applicable", []int{0, 0, 4, 5}, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.CSAT(tc.ratings)
			if got.SampleSize != tc.size || got.Suppressed != (tc.size < 3) || math.Abs(got.Value-tc.want) > 1e-9 {
				t.Fatalf("score = %+v, want size %d and value %v", got, tc.size, tc.want)
			}
		})
	}
}

func TestNotApplicableShare(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ratings []int
		want    float64
		shown   bool
	}{
		{"share of all Responses", []int{0, 4, 5, 2}, 25, true},
		{"none", []int{3, 4, 5}, 0, true},
		{"all", []int{0, 0, 0}, 100, true},
		{"below minimum", []int{0, 4}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, shown := scoring.NotApplicableShare(tc.ratings)
			if shown != tc.shown || math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("share = %v, %v; want %v, %v", got, shown, tc.want, tc.shown)
			}
		})
	}
}
