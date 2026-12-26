package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Deactivation records a departure attributed to the Person's Team at sync.
type Deactivation struct {
	ent.Schema
}

func (Deactivation) Fields() []ent.Field {
	return []ent.Field{
		field.Time("recorded_at").Immutable(),
		// Keep the Team identity and name even if the Team is later deleted.
		field.Int("team_id").Immutable(),
		field.String("team_name").NotEmpty().Immutable(),
	}
}

func (Deactivation) Indexes() []ent.Index {
	return []ent.Index{index.Fields("recorded_at")}
}
