package survey

// Steps returns the sections in survey order for the current Audience.
// Self-reported Attributes can change the CSAT step after ratings are saved.
func (p SurveyProgress) Steps() []string {
	steps := []string{"ratings"}
	if p.NeedsVotes() {
		steps = append(steps, "votes")
	}
	if p.NeedsCSAT() {
		steps = append(steps, "csat")
	}
	if p.NeedsAllocations() {
		steps = append(steps, "allocations")
	}
	steps = append(steps, "outcomes")
	if p.NeedsWorkflows() {
		steps = append(steps, "workflows")
	}
	return steps
}
