package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// Response holds a Respondent's completed answers.
type Response struct{ ent.Schema }

type DriverVote struct {
	Comment    string `json:"comment"`
	Visibility string `json:"visibility"`
}

// CSATComment is the optional Comment on a CSAT rating.
type CSATComment struct {
	Comment    string `json:"comment"`
	Visibility string `json:"visibility"`
}

// AllocationAnswer is one Respondent's split of their time across an
// Allocation question's categories. Percents follow the frozen category
// order and total 100, unless the Respondent chose Not applicable.
type AllocationAnswer struct {
	NotApplicable bool  `json:"not_applicable,omitempty"`
	Percents      []int `json:"percents,omitempty"`
}

const (
	CommentGlobal  = "global"
	CommentLimited = "limited"
)

func (Response) Fields() []ent.Field {
	return []ent.Field{
		field.Int("respondent_id").Unique().Immutable(),
		field.JSON("attributes", map[string]int{}).Optional().Immutable().Sensitive(),
		field.JSON("driver_ratings", map[string]int{}).Immutable(),
		field.JSON("driver_votes", map[string]DriverVote{}).Optional().Immutable(),
		// OutcomeAnswers holds each answered Outcome's option value.
		field.JSON("outcome_answers", map[string]float64{}).Optional().Immutable(),
		// CSATRatings holds each CSAT item the Respondent was asked, with 0
		// for Not applicable.
		field.JSON("csat_ratings", map[string]int{}).Optional().Immutable(),
		field.JSON("csat_comments", map[string]CSATComment{}).Optional().Immutable(),
		// AllocationAnswers holds each Allocation question's answer by key.
		field.JSON("allocation_answers", map[string]AllocationAnswer{}).Optional().Immutable(),
		// WorkflowAnswers holds each answered Workflow's representative number.
		field.JSON("workflow_answers", map[string]float64{}).Optional().Immutable(),
	}
}

func (Response) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("respondent", Respondent.Type).Ref("response").Field("respondent_id").Unique().Required().Immutable(),
	}
}
