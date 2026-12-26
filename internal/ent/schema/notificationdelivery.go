package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// NotificationDelivery records an automatic Slack message for a Snapshot.
type NotificationDelivery struct{ ent.Schema }

func (NotificationDelivery) Fields() []ent.Field {
	return []ent.Field{
		field.Int("snapshot_id"),
		field.Enum("kind").Values("kickoff", "close", "reminder", "nudge", "admin", "team_lead", "team_overdue"),
		field.Bool("team_overdue").Default(false),
		field.String("local_day").Default(""),
		field.Time("attempted_at").Optional().Nillable(),
		field.String("recipient"),
		field.String("text"),
		field.String("sender_name"),
		field.String("sender_avatar_url"),
		field.Bool("attempted").Default(false),
		field.String("status").Default(""),
	}
}

func (NotificationDelivery) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("snapshot_id", "kind", "recipient", "local_day").Unique(),
		index.Fields("attempted").Annotations(entsql.IndexWhere("attempted = false")),
	}
}
