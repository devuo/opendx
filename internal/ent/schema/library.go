package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// AnswerOption is one answer to a question, with the
// representative number used to score it.
type AnswerOption struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

// key is a question's stable identity across Snapshots.
func key() ent.Field {
	return field.String("key").NotEmpty().Unique().Immutable()
}

// DriverQuestion is a Driver: a dimension of developer experience, rated on a
// 5-point frequency scale. ("Driver" is reserved by ent.)
type DriverQuestion struct {
	ent.Schema
}

// Annotations of the DriverQuestion.
func (DriverQuestion) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "drivers"}}
}

// Fields of the DriverQuestion.
func (DriverQuestion) Fields() []ent.Field {
	return []ent.Field{
		key(),
		field.String("name").NotEmpty(),
		field.Text("survey_item").NotEmpty(),
		field.String("vote_label").NotEmpty(),
		field.Int("position").Default(0),
		// selected says whether the Driver is in the next Snapshot.
		field.Bool("selected").Default(false),
		field.Bool("archived").Default(false),
		field.JSON("options", []AnswerOption{}).Optional(),
	}
}

// Edges of the DriverQuestion.
func (DriverQuestion) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("workflows", Workflow.Type),
	}
}

// Workflow is a behavioral question about a friction point, measured in real
// units, with an Optimal range.
type Workflow struct {
	ent.Schema
}

// Fields of the Workflow.
func (Workflow) Fields() []ent.Field {
	return []ent.Field{
		key(),
		field.String("name").NotEmpty(),
		field.Text("survey_item").NotEmpty(),
		field.JSON("options", []AnswerOption{}),
		field.String("unit").NotEmpty(),
		field.Float("optimal_min").Optional().Nillable(),
		field.Float("optimal_max").Optional().Nillable(),
		field.Bool("lower_is_better").Default(false),
		field.Bool("time_loss").Default(false),
		field.Int("position").Default(0),
		// selected says whether the Workflow is in the next Snapshot. Workflows
		// that existed before selection was added stay in every Snapshot.
		field.Bool("selected").Default(true),
		field.Bool("archived").Default(false),
	}
}

// Edges of the Workflow.
func (Workflow) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("drivers", DriverQuestion.Type).Ref("workflows"),
	}
}

// Outcome is one of the fixed headline questions.
type Outcome struct {
	ent.Schema
}

// Fields of the Outcome.
func (Outcome) Fields() []ent.Field {
	return []ent.Field{
		key(),
		field.String("name").NotEmpty(),
		field.Text("survey_item").NotEmpty(),
		field.JSON("options", []AnswerOption{}),
		field.Int("position").Default(0),
		field.Bool("archived").Default(false),
	}
}

// AllocationQuestion asks a Respondent to split 100% of their time between
// fixed categories.
type AllocationQuestion struct {
	ent.Schema
}

// Fields of the AllocationQuestion.
func (AllocationQuestion) Fields() []ent.Field {
	return []ent.Field{
		key(),
		field.String("name").NotEmpty(),
		field.Text("survey_item").NotEmpty(),
		field.JSON("categories", []string{}),
		field.Int("position").Default(0),
		field.Bool("archived").Default(false),
	}
}

// CSATItem is a tool or practice rated on a 5-point satisfaction scale.
type CSATItem struct {
	ent.Schema
}

// Fields of the CSATItem.
func (CSATItem) Fields() []ent.Field {
	return []ent.Field{
		key(),
		field.String("name").NotEmpty(),
		field.Text("description").Default(""),
		field.Int("position").Default(0),
		// selected says whether the CSAT item is in the next Snapshot.
		field.Bool("selected").Default(false),
		field.Bool("archived").Default(false),
		field.JSON("options", []AnswerOption{}).Optional(),
		field.JSON("audience", CSATAudience{}).Optional(),
	}
}

// CSATAudience narrows who rates a CSAT item. An empty Audience is everyone.
// A Respondent must be in one of the Teams (or their sub-Teams), if any are
// listed, and have one of the Attribute values, if any are listed.
type CSATAudience struct {
	TeamIDs    []int               `json:"team_ids,omitempty"`
	Attributes []AudienceAttribute `json:"attributes,omitempty"`
}

// Everyone says whether the Audience includes every Respondent.
func (a CSATAudience) Everyone() bool { return len(a.TeamIDs) == 0 && len(a.Attributes) == 0 }

// AudienceAttribute is one Attribute value. Source is "self" for a
// self-reported Attribute, whose Key and Value are the Attribute's and the
// option's positions from 1, or "hr" for an HR Attribute's key and value.
type AudienceAttribute struct {
	Source string `json:"source"`
	Key    string `json:"key"`
	Value  string `json:"value"`
}

const (
	AttributeSelfReported = "self"
	AttributeHR           = "hr"
)
