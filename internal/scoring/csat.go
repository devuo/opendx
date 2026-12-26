package scoring

// CSAT scores the share of applicable ratings that are Satisfied or Very
// satisfied. Not applicable answers are left out.
func CSAT(ratings []int) Score {
	return Driver(ratings)
}

// NotApplicableShare is the percentage of ratings that are Not applicable.
// It is available only when the ratings cover at least the Minimum group
// size of Responses.
func NotApplicableShare(ratings []int) (float64, bool) {
	if len(ratings) < MinimumGroupSize {
		return 0, false
	}
	count := 0
	for _, rating := range ratings {
		if rating < 1 || rating > 5 {
			count++
		}
	}
	return 100 * float64(count) / float64(len(ratings)), true
}
