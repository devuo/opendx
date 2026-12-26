package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// HRAttribute is a free-form key/value Attribute an Admin sets on a Person,
// such as Level or Location. A Person has at most one value per key.
type HRAttribute struct {
	ent.Schema
}

// Fields of the HRAttribute.
func (HRAttribute) Fields() []ent.Field {
	return []ent.Field{
		field.Int("person_id"),
		field.String("key").NotEmpty(),
		field.String("value").NotEmpty(),
	}
}

// Edges of the HRAttribute.
func (HRAttribute) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("person", Person.Type).Ref("hr_attributes").Field("person_id").Unique().Required(),
	}
}

// Indexes of the HRAttribute.
func (HRAttribute) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("person_id", "key").Unique(),
	}
}
