package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// Team is a node in the organization's tree. Teams nest under parent Teams,
// and each has at most one Team lead.
type Team struct {
	ent.Schema
}

// Fields of the Team.
func (Team) Fields() []ent.Field {
	return []ent.Field{
		// name identifies the Team, including in CSV import and export.
		field.String("name").NotEmpty().Unique(),
		// parent_id is the parent Team; a top-level Team has none.
		field.Int("parent_id").Optional().Nillable(),
		// lead_id is the Team lead: who gets team-level Notifications.
		field.Int("lead_id").Optional().Nillable(),
	}
}

// Edges of the Team.
func (Team) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("children", Team.Type).From("parent").Field("parent_id").Unique(),
		edge.From("lead", Person.Type).Ref("led_teams").Field("lead_id").Unique(),
		edge.To("members", Person.Type),
	}
}
