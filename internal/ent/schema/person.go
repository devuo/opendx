package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// Person is someone in the organization's Slack workspace, keyed by their
// Slack user ID.
type Person struct {
	ent.Schema
}

// Fields of the Person.
func (Person) Fields() []ent.Field {
	return []ent.Field{
		field.String("slack_user_id").NotEmpty().Unique().Immutable(),
		field.String("name").NotEmpty(),
		field.String("email"),
		field.String("avatar_url").Default(""),
		field.String("timezone").Default(""),
		field.Bool("admin").Default(false),
		field.Bool("deactivated").Default(false),
		field.Time("deactivated_at").Optional().Nillable(),
		field.Time("reactivated_at").Optional().Nillable(),
		// signed_in_at is the last time the Person signed in with Slack. It is
		// empty until their first sign-in.
		field.Time("signed_in_at").Optional().Nillable(),
		// team_id is the one Team the Person belongs to, if any.
		field.Int("team_id").Optional().Nillable(),
	}
}

// Edges of the Person.
func (Person) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("team", Team.Type).Ref("members").Field("team_id").Unique(),
		edge.To("led_teams", Team.Type),
		edge.To("hr_attributes", HRAttribute.Type).Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}
