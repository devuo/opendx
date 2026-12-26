package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Nudge schedules a Slack DM for Respondents who have yet to respond.
type Nudge struct{ ent.Schema }

func (Nudge) Fields() []ent.Field {
	return []ent.Field{
		field.Int("snapshot_id").Immutable(),
		field.String("day").NotEmpty().Immutable(),
		field.String("sender").NotEmpty(),
		field.String("message").NotEmpty(),
		field.JSON("overrides", []NudgeOverride{}).Optional(),
	}
}

func (Nudge) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("snapshot", Snapshot.Type).Field("snapshot_id").Unique().Required().Immutable(),
	}
}

func (Nudge) Indexes() []ent.Index {
	return []ent.Index{index.Fields("snapshot_id", "day").Unique()}
}

// NudgeOverride replaces both the sender and message for a Team or an HR Attribute value.
type NudgeOverride struct {
	TeamID  int    `json:"team_id,omitempty"`
	Key     string `json:"key,omitempty"`
	Value   string `json:"value,omitempty"`
	Sender  string `json:"sender"`
	Message string `json:"message"`
}
