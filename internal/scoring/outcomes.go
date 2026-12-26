package scoring

// Outcome scores the share of answers in the top 2 of 5, like a Driver.
func Outcome(answers []float64) Score {
	var count, favorable int
	for _, answer := range answers {
		if answer < 1 || answer > 5 {
			continue
		}
		count++
		if answer >= 4 {
			favorable++
		}
	}
	return share(favorable, count)
}

// TimeLoss is the mean of the chosen weekly percentages, with "50% or more"
// counted as 50.
func TimeLoss(percents []float64) Score {
	var sum float64
	for _, percent := range percents {
		sum += min(max(percent, 0), 50)
	}
	if len(percents) < MinimumGroupSize {
		return Score{SampleSize: len(percents), Suppressed: true}
	}
	return Score{SampleSize: len(percents), Value: sum / float64(len(percents))}
}

func share(favorable, count int) Score {
	if count < MinimumGroupSize {
		return Score{SampleSize: count, Suppressed: true}
	}
	return Score{SampleSize: count, Value: 100 * float64(favorable) / float64(count)}
}
