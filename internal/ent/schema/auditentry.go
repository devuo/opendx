package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// AuditEntry records one change an Admin made in the web app or through MCP:
// who, what, the target, when and where it came from. Every field is
// immutable, so the log is append-only.
type AuditEntry struct{ ent.Schema }

func (AuditEntry) Fields() []ent.Field {
	return []ent.Field{
		field.Time("at").Immutable(),
		// The actor's Slack user ID and name are copied, so the entry still
		// says who made the change after they leave.
		field.String("actor_slack_user_id").Immutable(),
		field.String("actor_name").Immutable(),
		field.Enum("source").Values("web", "mcp").Immutable(),
		field.String("action").NotEmpty().Immutable(),
		field.String("target").Default("").Immutable(),
		field.String("target_name").Default("").Immutable(),
		field.Text("details").Default("").Immutable(),
	}
}

func (AuditEntry) Indexes() []ent.Index {
	return []ent.Index{index.Fields("at")}
}
