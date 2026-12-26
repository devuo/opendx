package survey

import (
	"context"
)

// PreviewProgress uses the next Snapshot's configuration without a Respondent.
// A generic preview includes only CSAT items whose Audience is everyone.
func (s *Service) PreviewProgress(ctx context.Context, answers map[string][]string) (SurveyProgress, error) {
	questions, err := SnapshotQuestions(ctx, s.ent)
	if err != nil {
		return SurveyProgress{}, err
	}
	progress := SurveyProgress{Ratings: make(map[string]int)}
	for _, q := range questions {
		switch q.Kind {
		case "driver":
			progress.Drivers = append(progress.Drivers, q)
			if rating, ok := questionOption(q, answers[q.Key]); ok {
				progress.Ratings[q.Key] = rating
			}
		case "attribute":
			progress.Attributes = append(progress.Attributes, q)
		case "csat":
			if q.Audience == nil {
				progress.CSAT = append(progress.CSAT, q)
			}
		case "allocation":
			progress.Allocations = append(progress.Allocations, q)
		case "outcome":
			progress.Outcomes = append(progress.Outcomes, q)
		case "workflow":
			progress.Workflows = append(progress.Workflows, q)
		}
	}
	return progress, nil
}
