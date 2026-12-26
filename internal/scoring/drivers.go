// Package scoring calculates aggregates from completed Responses.
package scoring

const MinimumGroupSize = 3

// Score carries the number of applicable ratings. A suppressed score has no value.
type Score struct {
	Value      float64
	SampleSize int
	Suppressed bool
}

// Driver scores the share of applicable ratings that are Very often or Always.
func Driver(ratings []int) Score {
	var count, favorable int
	for _, rating := range ratings {
		if rating < 1 || rating > 5 {
			continue
		}
		count++
		if rating >= 4 {
			favorable++
		}
	}
	return share(favorable, count)
}

// ExperienceIndex averages the available Driver scores, weighting each equally.
func ExperienceIndex(drivers []Score) (value float64, available bool) {
	var sum float64
	var count int
	for _, driver := range drivers {
		if !driver.Suppressed {
			sum += driver.Value
			count++
		}
	}
	if count == 0 {
		return 0, false
	}
	return sum / float64(count), true
}

// Distribution splits applicable ratings into Bad (Never, Rarely), So-so
// (Sometimes) and Good (Very often, Always) percentages, with the mean rating.
// A suppressed distribution has no values.
type Distribution struct {
	Bad, SoSo, Good float64
	Average         float64
	SampleSize      int
	Suppressed      bool
}

func DriverDistribution(ratings []int) Distribution {
	var count, bad, soSo, good, sum int
	for _, rating := range ratings {
		if rating < 1 || rating > 5 {
			continue
		}
		count++
		sum += rating
		switch {
		case rating <= 2:
			bad++
		case rating == 3:
			soSo++
		default:
			good++
		}
	}
	if count < MinimumGroupSize {
		return Distribution{SampleSize: count, Suppressed: true}
	}
	n := float64(count)
	return Distribution{
		Bad: 100 * float64(bad) / n, SoSo: 100 * float64(soSo) / n, Good: 100 * float64(good) / n,
		Average: float64(sum) / n, SampleSize: count,
	}
}
