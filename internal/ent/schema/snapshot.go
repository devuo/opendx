package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Snapshot is one scheduled instance of the organization's survey.
type Snapshot struct{ ent.Schema }

func (Snapshot) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("state").Values("Draft", "Open", "Closed").Default("Draft"),
		field.Time("send_date"),
		field.Time("closed_at").Optional().Nillable(),
		field.Bool("reschedule_required").Default(false),
		field.Int("weeks").Range(1, 2),
		field.JSON("questions", []SnapshotQuestion{}).Optional(),
	}
}

func (Snapshot) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("state").Unique().Annotations(entsql.IndexWhere("state IN ('Draft', 'Open')")),
	}
}

func (Snapshot) Edges() []ent.Edge {
	return []ent.Edge{edge.To("respondents", Respondent.Type)}
}

// SnapshotQuestion preserves the wording, options and scoring configuration
// in effect when a Snapshot opens. Key identifies the question across Snapshots.
type SnapshotQuestion struct {
	Kind          string         `json:"kind"`
	Key           string         `json:"key"`
	Name          string         `json:"name"`
	SurveyItem    string         `json:"survey_item"`
	VoteLabel     string         `json:"vote_label,omitempty"`
	Options       []AnswerOption `json:"options,omitempty"`
	Unit          string         `json:"unit,omitempty"`
	OptimalMin    *float64       `json:"optimal_min,omitempty"`
	OptimalMax    *float64       `json:"optimal_max,omitempty"`
	LowerIsBetter bool           `json:"lower_is_better,omitempty"`
	TimeLoss      bool           `json:"time_loss,omitempty"`
	WorkflowKeys  []string       `json:"workflow_keys,omitempty"`
	// Audience is a CSAT item's Audience, with its Teams expanded to
	// include their sub-Teams when the Snapshot opened.
	Audience *CSATAudience `json:"csat_audience,omitempty"`
}

// Respondent is a Person included in a Snapshot when it opens.
type Respondent struct{ ent.Schema }

func (Respondent) Fields() []ent.Field {
	return []ent.Field{
		field.Int("snapshot_id").Immutable(),
		field.Int("person_id").Immutable(),
		field.String("person_name").Immutable(),
		field.JSON("draft_driver_ratings", map[string]int{}).Optional(),
		field.JSON("draft_attributes", map[string]int{}).Optional().Sensitive(),
		field.JSON("draft_driver_votes", map[string]DriverVote{}).Optional(),
		field.JSON("draft_csat_ratings", map[string]int{}).Optional(),
		field.JSON("draft_csat_comments", map[string]CSATComment{}).Optional(),
		field.JSON("draft_allocations", map[string]AllocationAnswer{}).Optional(),
		field.JSON("draft_outcome_answers", map[string]float64{}).Optional(),
		// Historical Team identity and label survive changes to the Team tree.
		field.Int("team_id").Immutable(),
		field.String("team_name").Immutable(),
	}
}

func (Respondent) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("snapshot", Snapshot.Type).Ref("respondents").Field("snapshot_id").Unique().Required().Immutable(),
		edge.To("person", Person.Type).Field("person_id").Unique().Required().Immutable(),
		edge.To("response", Response.Type).Unique(),
	}
}

func (Respondent) Indexes() []ent.Index {
	return []ent.Index{index.Fields("snapshot_id", "person_id").Unique()}
}
