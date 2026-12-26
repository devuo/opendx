package scoring_test

import (
	"math"
	"testing"

	"github.com/devuo/opendx/internal/scoring"
)

func TestAllocation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		splits     [][]int
		categories int
		size       int
		want       []float64
	}{
		{"averages each category", [][]int{{50, 50}, {100, 0}, {0, 100}, {30, 70}}, 2, 4, []float64{45, 55}},
		{"skips Not applicable", [][]int{nil, {60, 40}, {60, 40}, {90, 10}}, 2, 3, []float64{70, 30}},
		{"skips a split with other categories", [][]int{{100}, {60, 40}, {60, 40}, {90, 10}}, 2, 3, []float64{70, 30}},
		{"below minimum", [][]int{{60, 40}, {60, 40}, nil}, 2, 2, nil},
		{"no answers", nil, 2, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scoring.Allocation(tc.splits, tc.categories)
			if got.SampleSize != tc.size || got.Suppressed != (tc.size < 3) || len(got.Shares) != len(tc.want) {
				t.Fatalf("split = %+v, want size %d and shares %v", got, tc.size, tc.want)
			}
			for i, share := range tc.want {
				if math.Abs(got.Shares[i]-share) > 1e-9 {
					t.Fatalf("shares = %v, want %v", got.Shares, tc.want)
				}
			}
		})
	}
}
