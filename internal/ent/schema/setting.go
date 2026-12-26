package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// Setting holds organization-wide settings. There is only ever one row.
type Setting struct {
	ent.Schema
}

// Fields of the Setting.
func (Setting) Fields() []ent.Field {
	return []ent.Field{
		// organization_name fills the {company} placeholder in question text.
		field.String("organization_name").Default(""),
		field.Enum("respondent_reminder_frequency").Values("off", "daily", "every_other_day", "deadline_only").Default("off"),
		field.Enum("team_progress_frequency").Values("off", "daily", "every_other_day").Default("off"),
		field.Bool("pre_snapshot_enabled").Default(false),
		field.String("pre_snapshot_message").Default("Please review your Team before the Snapshot opens."),
		field.String("notification_delivery_time").Default("09:00"),
		field.String("lifecycle_sender").Default(""),
		field.String("lifecycle_begins").Default("The Snapshot is open."),
		field.String("lifecycle_closes").Default("The Snapshot has closed. Results are published."),
		// library_loaded is set once the default Question library has been
		// loaded, so it is never loaded again over Admin changes.
		field.Bool("library_loaded").Default(false),
		field.JSON("self_reported_attributes", []SelfReportedAttribute{}).Optional(),
	}
}

// SelfReportedAttribute is an Attribute asked in the survey.
// Its position in the settings list is its permanent identity.
type SelfReportedAttribute struct {
	Name    string   `json:"name"`
	Prompt  string   `json:"prompt"`
	Options []string `json:"options"`
}
