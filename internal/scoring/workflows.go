package scoring

// WeeksPerYear is the number of working weeks an annualized cost covers.
const WeeksPerYear = 48

// WorkflowScore is the mean of the answers' representative numbers and the
// share of answers inside the Optimal range. A suppressed score has no values.
type WorkflowScore struct {
	Average    float64
	InTarget   float64
	SampleSize int
	Suppressed bool
}

// Workflow scores the representative numbers of a Workflow's answers against
// its Optimal range. A nil bound leaves that side of the range open.
func Workflow(answers []float64, min, max *float64) WorkflowScore {
	if len(answers) < MinimumGroupSize {
		return WorkflowScore{SampleSize: len(answers), Suppressed: true}
	}
	var sum float64
	var in int
	for _, answer := range answers {
		sum += answer
		if InOptimalRange(answer, min, max) {
			in++
		}
	}
	n := float64(len(answers))
	return WorkflowScore{Average: sum / n, InTarget: 100 * float64(in) / n, SampleSize: len(answers)}
}

// InOptimalRange says whether a value is inside the inclusive Optimal range.
func InOptimalRange(value float64, min, max *float64) bool {
	return (min == nil || value >= *min) && (max == nil || value <= *max)
}

// AnnualizedCost turns mean weekly hours lost into hours per person per year.
func AnnualizedCost(weeklyHours float64) float64 {
	return weeklyHours * WeeksPerYear
}
