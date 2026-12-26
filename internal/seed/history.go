package seed

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/csatitem"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/survey"
)

var csatComments = []string{
	"Works well most days.",
	"Slow when many teams use it at once.",
	"The docs for this could be clearer.",
	"Hard to find what I need.",
}

func createHistory(ctx context.Context, client *ent.Client, people []*ent.Person, teams map[string]*ent.Team, now time.Time) error {
	questions, err := survey.SnapshotQuestions(ctx, client)
	if err != nil {
		return err
	}
	// Past Snapshots also rated the library's CSAT items, which the next
	// Snapshot leaves unselected.
	items, err := client.CSATItem.Query().Where(csatitem.Archived(false)).
		Order(ent.Asc(csatitem.FieldPosition, csatitem.FieldID)).All(ctx)
	if err != nil {
		return err
	}
	var scale []schema.AnswerOption
	for i, label := range survey.CSATOptionLabels() {
		// The last label is Not applicable, which has no value.
		scale = append(scale, schema.AnswerOption{Label: label, Value: float64((i + 1) % 6)})
	}
	for _, item := range items {
		questions = append(questions, schema.SnapshotQuestion{
			Kind: "csat", Key: item.Key, Name: item.Name, SurveyItem: item.Description, Options: scale,
		})
	}
	// Separate generators keep the existing seeded answers unchanged.
	csatRNG := rand.New(rand.NewPCG(18, 1))
	workflowRNG := rand.New(rand.NewPCG(19, 1))
	today := now.UTC().Truncate(24 * time.Hour)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	rng := rand.New(rand.NewPCG(10, 1))
	// Allocations use their own source so they don't change the other answers.
	allocationRNG := rand.New(rand.NewPCG(10, 2))
	for i, weeksAgo := range []int{14, 8, 2} {
		row, err := client.Snapshot.Create().SetState(snapshot.StateClosed).SetWeeks(1).
			SetSendDate(monday.AddDate(0, 0, -7*weeksAgo)).SetQuestions(questions).Save(ctx)
		if err != nil {
			return err
		}
		for j, p := range people {
			team := teams[People[j].Team]
			if team == nil {
				continue
			}
			r, err := client.Respondent.Create().SetSnapshot(row).SetPerson(p).
				SetPersonName(p.Name).SetTeamID(team.ID).SetTeamName(team.Name).Save(ctx)
			if err != nil {
				return err
			}
			if rng.IntN(10) == 0 {
				continue
			}
			ratings := make(map[string]int)
			for k, q := range questions {
				if q.Kind != "driver" {
					continue
				}
				// Ratings vary by Driver and improve slightly over time.
				rating := min(5, 1+rng.IntN(5)+(i+k%3)/2)
				if rng.IntN(16) == 0 {
					rating = 0
				}
				ratings[q.Key] = rating
			}
			outcomes := make(map[string]float64)
			for _, q := range questions {
				if q.Kind != "outcome" {
					continue
				}
				// Answers drift slightly upwards over time, like the ratings.
				pick := min(len(q.Options)-1, rng.IntN(len(q.Options))+i/2)
				outcomes[q.Key] = q.Options[pick].Value
			}
			csat := make(map[string]int)
			comments := make(map[string]schema.CSATComment)
			for k, q := range questions {
				if q.Kind != "csat" {
					continue
				}
				rating := min(5, 1+csatRNG.IntN(5)+(i+k%2)/2)
				if csatRNG.IntN(6) == 0 {
					rating = 0
				}
				csat[q.Key] = rating
				if rating > 0 && csatRNG.IntN(8) == 0 {
					comments[q.Key] = schema.CSATComment{Comment: csatComments[csatRNG.IntN(len(csatComments))], Visibility: schema.CommentGlobal}
				}
			}
			workflows := make(map[string]float64)
			for _, q := range questions {
				if q.Kind != "workflow" {
					continue
				}
				workflows[q.Key] = q.Options[workflowRNG.IntN(len(q.Options))].Value
			}
			if err := client.Response.Create().SetRespondent(r).
				SetDriverRatings(ratings).SetOutcomeAnswers(outcomes).SetWorkflowAnswers(workflows).
				SetCsatRatings(csat).SetCsatComments(comments).
				SetAllocationAnswers(allocations(allocationRNG, questions)).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// allocations splits 100% in steps of 5 across each Allocation question's
// categories, favouring the first ones, and sometimes chooses Not applicable.
func allocations(rng *rand.Rand, questions []schema.SnapshotQuestion) map[string]schema.AllocationAnswer {
	answers := make(map[string]schema.AllocationAnswer)
	for _, q := range questions {
		if q.Kind != "allocation" || len(q.Options) == 0 {
			continue
		}
		if rng.IntN(8) == 0 {
			answers[q.Key] = schema.AllocationAnswer{NotApplicable: true}
			continue
		}
		percents := make([]int, len(q.Options))
		for range 20 {
			percents[min(rng.IntN(len(percents)), rng.IntN(len(percents)))] += 5
		}
		answers[q.Key] = schema.AllocationAnswer{Percents: percents}
	}
	return answers
}
