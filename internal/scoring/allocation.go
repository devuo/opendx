package scoring

// Split is the average share of time per Allocation category, in category
// order. A suppressed split has no shares.
type Split struct {
	Shares     []float64
	SampleSize int
	Suppressed bool
}

// Allocation averages the splits that cover every one of the categories.
// Not applicable answers are passed as nil and left out, like any split with
// the wrong number of categories.
func Allocation(splits [][]int, categories int) Split {
	sums := make([]float64, categories)
	count := 0
	for _, split := range splits {
		if len(split) != categories || categories == 0 {
			continue
		}
		count++
		for i, percent := range split {
			sums[i] += float64(percent)
		}
	}
	if count < MinimumGroupSize {
		return Split{SampleSize: count, Suppressed: true}
	}
	for i := range sums {
		sums[i] /= float64(count)
	}
	return Split{Shares: sums, SampleSize: count}
}
