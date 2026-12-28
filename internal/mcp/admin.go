package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/notification"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/survey"
)

// errNotAdmin refuses an Admin tool to everyone else, as the web app does.
var errNotAdmin = errors.New("only Admins can change settings, Teams, People, Snapshots and Nudges")

// caller returns the active Person the request's access token belongs to.
func (t tools) caller(ctx context.Context, req *sdk.CallToolRequest) (*ent.Person, error) {
	if req.Extra == nil || req.Extra.TokenInfo == nil || req.Extra.TokenInfo.UserID == "" {
		return nil, errors.New("sign in to use opendx")
	}
	p, err := t.People.Active(ctx, req.Extra.TokenInfo.UserID)
	if errors.Is(err, people.ErrNotAPerson) || errors.Is(err, people.ErrDeactivated) {
		return nil, errors.New("sign in to use opendx")
	}
	return p, err
}

func (t tools) admin(ctx context.Context, req *sdk.CallToolRequest) (*ent.Person, error) {
	p, err := t.caller(ctx, req)
	if err != nil {
		return nil, err
	}
	if !p.Admin {
		return nil, errNotAdmin
	}
	if allowed, _ := req.Extra.TokenInfo.Extra[adminAccessKey].(bool); !allowed {
		return nil, errors.New("reconnect this MCP client and approve Admin access")
	}
	return p, nil
}

// Done is the result of a change.
type Done struct {
	Message string `json:"message"`
}

// change is an Admin tool that changes something. It is refused for anyone
// who isn't an Admin and, once it succeeds, recorded in the audit log.
type adminChange[In any] struct {
	tool   *sdk.Tool
	action string
	// target names what the change is made to.
	target  func(In) string
	prepare func(context.Context, func(context.Context) error) error
	run     func(ctx context.Context, admin *ent.Person, in In) (string, error)
}

func addChange[In any](server *sdk.Server, t tools, c adminChange[In]) {
	c.tool.Annotations = &sdk.ToolAnnotations{DestructiveHint: ptr(strings.HasPrefix(c.tool.Name, "delete_") || strings.HasPrefix(c.tool.Name, "close_") || strings.HasPrefix(c.tool.Name, "archive_") || strings.HasPrefix(c.tool.Name, "cancel_"))}
	c.tool.Description += " Admins only."
	sdk.AddTool(server, c.tool, func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Done, error) {
		admin, err := t.admin(ctx, req)
		if err != nil {
			return nil, Done{}, err
		}
		target := ""
		if c.target != nil {
			target = c.target(in)
		}
		details, err := auditDetails(in)
		if err != nil {
			return nil, Done{}, err
		}
		entry := audit.Change{
			Actor:  audit.Actor{SlackUserID: admin.SlackUserID, Name: admin.Name},
			Source: audit.MCP, Action: c.action, Target: target, Details: details,
		}
		var message string
		run := func(ctx context.Context) error {
			return t.Audit.Apply(ctx, entry, func(ctx context.Context, _ *audit.Change) error {
				admin, err := t.admin(ctx, req)
				if err != nil {
					return err
				}
				message, err = c.run(ctx, admin, in)
				return err
			})
		}
		if c.prepare != nil {
			err = c.prepare(ctx, run)
		} else {
			err = run(ctx)
		}
		if err != nil {
			return nil, Done{}, refusal(err)
		}
		return nil, Done{Message: message}, nil
	})
}

// Only record the fields needed to identify a change. New tool inputs
// default to no details, and never implicitly log a new field.
func auditDetails(input any) (string, error) {
	var fields map[string]any
	switch in := input.(type) {
	case SetAdminInput:
		fields = map[string]any{"admin": in.Admin}
	case CreateTeamInput:
		fields = map[string]any{"name": in.Name, "parent_team_id": in.ParentTeamID}
	case RenameTeamInput:
		fields = map[string]any{"name": in.Name}
	case MoveTeamInput:
		fields = map[string]any{"parent_team_id": in.ParentTeamID}
	case SetTeamLeadInput:
		fields = map[string]any{"slack_user_id": in.SlackUserID}
	case AssignTeamInput:
		fields = map[string]any{"team_id": in.TeamID}
	case SetAttributeInput:
		fields = map[string]any{"key": in.Key}
	case SelectInput:
		fields = map[string]any{"keys": in.Keys}
	case ScheduleSnapshotInput:
		fields = map[string]any{"send_date": in.SendDate, "weeks": in.Weeks}
	case ReminderSettingsInput:
		fields = map[string]any{"frequency": in.Frequency, "delivery_time": in.DeliveryTime, "team_frequency": in.TeamFrequency}
	default:
		return "", nil
	}
	b, err := json.Marshal(fields)
	return string(b), err
}

// addAdminRead adds an Admin tool that only reads.
func addAdminRead[In, Out any](server *sdk.Server, t tools, tool *sdk.Tool, run func(ctx context.Context, admin *ent.Person, in In) (Out, error)) {
	tool.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: true}
	tool.Description += " Admins only."
	sdk.AddTool(server, tool, func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
		var zero Out
		admin, err := t.admin(ctx, req)
		if err != nil {
			return nil, zero, err
		}
		out, err := run(ctx, admin, in)
		if err != nil {
			return nil, zero, refusal(err)
		}
		return nil, out, nil
	})
}

func ptr[T any](v T) *T { return &v }

// refusal strips the people package's sentinel prefixes from its refusals.
func refusal(err error) error {
	for _, sentinel := range []error{people.ErrNotFound, people.ErrInvalid, people.ErrConflict} {
		if errors.Is(err, sentinel) {
			return errors.New(strings.TrimPrefix(err.Error(), sentinel.Error()+": "))
		}
	}
	return err
}

// errNeedsConfirm refuses a destructive tool called without confirm: true.
func errNeedsConfirm(what string) error {
	return fmt.Errorf("%s can't be undone; call again with confirm: true once the user has confirmed it", what)
}

func teamTarget(id int) string { return "Team " + strconv.Itoa(id) }

func personTarget(slackUserID string) string { return "Person " + slackUserID }

func optionalTeam(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// Inputs of the Admin tools.
type (
	SetAdminInput struct {
		SlackUserID string `json:"slack_user_id" jsonschema:"the Person's Slack user ID, from list_people"`
		Admin       bool   `json:"admin" jsonschema:"true to make them an Admin, false to remove the Admin flag"`
	}
	CreateTeamInput struct {
		Name         string `json:"name"`
		ParentTeamID int    `json:"parent_team_id,omitempty" jsonschema:"the parent Team's ID, from list_teams; omit for a top-level Team"`
	}
	RenameTeamInput struct {
		TeamID int    `json:"team_id"`
		Name   string `json:"name"`
	}
	MoveTeamInput struct {
		TeamID       int `json:"team_id"`
		ParentTeamID int `json:"parent_team_id,omitempty" jsonschema:"the new parent Team's ID; omit to make it a top-level Team"`
	}
	DeleteTeamInput struct {
		TeamID  int  `json:"team_id"`
		Confirm bool `json:"confirm,omitempty" jsonschema:"must be true: deleting a Team can't be undone"`
	}
	SetTeamLeadInput struct {
		TeamID      int    `json:"team_id"`
		SlackUserID string `json:"slack_user_id,omitempty" jsonschema:"the Team lead's Slack user ID; omit to clear the Team lead"`
	}
	AssignTeamInput struct {
		SlackUserID string `json:"slack_user_id"`
		TeamID      int    `json:"team_id,omitempty" jsonschema:"the Team's ID; omit to take the Person out of their Team"`
	}
	SetAttributeInput struct {
		SlackUserID string `json:"slack_user_id"`
		Key         string `json:"key" jsonschema:"the HR Attribute's name, e.g. Location"`
		Value       string `json:"value,omitempty" jsonschema:"the value; omit to remove the Attribute"`
	}
	SelfReportedAttributeInput struct {
		Name    string   `json:"name"`
		Prompt  string   `json:"prompt" jsonschema:"the question Respondents answer"`
		Options []string `json:"options" jsonschema:"the answers Respondents choose from"`
	}
	CreateDriverInput struct {
		Name       string `json:"name"`
		SurveyItem string `json:"survey_item" jsonschema:"the statement Respondents rate"`
		VoteLabel  string `json:"vote_label" jsonschema:"the label shown when Respondents vote for the Driver"`
	}
	OptionInput struct {
		Label string  `json:"label"`
		Value float64 `json:"value,omitempty" jsonschema:"the number used to score the answer; ignored where options can only be relabeled"`
	}
	WorkflowInput struct {
		Name          string        `json:"name"`
		SurveyItem    string        `json:"survey_item"`
		Unit          string        `json:"unit" jsonschema:"e.g. times per month, hours per week"`
		Options       []OptionInput `json:"options" jsonschema:"the answers, each with its value in unit"`
		OptimalMin    *float64      `json:"optimal_min,omitempty"`
		OptimalMax    *float64      `json:"optimal_max,omitempty"`
		LowerIsBetter bool          `json:"lower_is_better,omitempty"`
		TimeLoss      bool          `json:"time_loss,omitempty"`
		Drivers       []string      `json:"drivers,omitempty" jsonschema:"keys of related Drivers"`
	}
	CreateCSATItemInput struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
	EditQuestionInput struct {
		Kind          string        `json:"kind" jsonschema:"driver, workflow, outcome, allocation or csat"`
		Key           string        `json:"key"`
		Name          string        `json:"name,omitempty" jsonschema:"omit to keep the current name"`
		SurveyItem    string        `json:"survey_item,omitempty" jsonschema:"omit to keep the current wording; a CSAT item's description"`
		VoteLabel     string        `json:"vote_label,omitempty" jsonschema:"Drivers only; omit to keep it"`
		Options       []OptionInput `json:"options,omitempty" jsonschema:"the full list of answers; omit to keep them. Questions with Responses can only relabel options, in order"`
		Unit          string        `json:"unit,omitempty" jsonschema:"Workflows only; omit to keep it"`
		OptimalMin    *float64      `json:"optimal_min,omitempty" jsonschema:"Workflows only; omit to keep it"`
		OptimalMax    *float64      `json:"optimal_max,omitempty" jsonschema:"Workflows only; omit to keep it"`
		LowerIsBetter *bool         `json:"lower_is_better,omitempty" jsonschema:"Workflows only; omit to keep it"`
		TimeLoss      *bool         `json:"time_loss,omitempty" jsonschema:"Workflows only; omit to keep it"`
		Drivers       []string      `json:"drivers,omitempty" jsonschema:"Workflows only: keys of related Drivers; omit to keep them"`
	}
	QuestionInput struct {
		Kind string `json:"kind" jsonschema:"driver, workflow, outcome, allocation or csat"`
		Key  string `json:"key"`
	}
	SelectInput struct {
		Keys []string `json:"keys" jsonschema:"the keys to include in the next Snapshot; every other one is left out"`
	}
	AudienceInput struct {
		Key        string   `json:"key" jsonschema:"the CSAT item's key"`
		Teams      []string `json:"teams,omitempty" jsonschema:"Team values from get_snapshot_settings audience_options"`
		Attributes []string `json:"attributes,omitempty" jsonschema:"Attribute values from get_snapshot_settings audience_options; omit both for everyone"`
	}
	OrganizationNameInput struct {
		Name string `json:"name"`
	}
	ScheduleSnapshotInput struct {
		SendDate string `json:"send_date" jsonschema:"a Monday on or after today (UTC), YYYY-MM-DD"`
		Weeks    int    `json:"weeks" jsonschema:"the response window, 1 or 2 weeks"`
	}
	ReminderSettingsInput struct {
		Frequency          string `json:"frequency" jsonschema:"Respondent reminders: off, daily, every_other_day or deadline_only"`
		DeliveryTime       string `json:"delivery_time" jsonschema:"HH:MM in each Respondent's time zone"`
		TeamFrequency      string `json:"team_frequency,omitempty" jsonschema:"Team lead progress Notifications: off, daily or every_other_day; omit to keep the Team lead and pre-Snapshot settings"`
		PreSnapshotEnabled bool   `json:"pre_snapshot_enabled,omitempty"`
		PreSnapshotMessage string `json:"pre_snapshot_message,omitempty"`
	}
	LifecycleMessagesInput struct {
		Sender string `json:"sender,omitempty" jsonschema:"Slack user ID of the Person who authorized sending these messages on their behalf"`
		Begins string `json:"begins" jsonschema:"the kickoff message"`
		Closes string `json:"closes" jsonschema:"the close message"`
	}
	NudgeOverrideInput struct {
		TeamID  int    `json:"team_id,omitempty" jsonschema:"a Team from list_nudges teams; or give key and value"`
		Key     string `json:"key,omitempty" jsonschema:"an HR Attribute name"`
		Value   string `json:"value,omitempty" jsonschema:"an HR Attribute value"`
		Sender  string `json:"sender" jsonschema:"Slack user ID"`
		Message string `json:"message"`
	}
	ScheduleNudgeInput struct {
		Day       string               `json:"day" jsonschema:"a future weekday in the open Snapshot, YYYY-MM-DD"`
		Sender    string               `json:"sender" jsonschema:"the Slack user ID of the active Person it is sent on behalf of"`
		Message   string               `json:"message"`
		Overrides []NudgeOverrideInput `json:"overrides,omitempty" jsonschema:"a different sender and message for a Team or HR Attribute value"`
	}
	CancelNudgeInput struct {
		NudgeID int `json:"nudge_id"`
	}
	CloseSnapshotInput struct {
		SnapshotID int  `json:"snapshot_id"`
		Confirm    bool `json:"confirm,omitempty" jsonschema:"must be true: closing ends the response window and publishes results"`
	}
)

func options(in []OptionInput) []survey.OptionEdit {
	out := make([]survey.OptionEdit, len(in))
	for i, o := range in {
		out[i] = survey.OptionEdit{Position: i, Label: o.Label, Value: o.Value}
	}
	return out
}

// adminTools registers the tools that change the organization and Snapshots,
// plus the reads Admins need to use them. There's no tool for free-form Slack
// messages.
func (t tools) adminTools(server *sdk.Server) {
	t.peopleTools(server)
	t.libraryTools(server)
	t.lifecycleTools(server)
}

func (t tools) peopleTools(server *sdk.Server) {
	addAdminRead(server, t, &sdk.Tool{
		Name: "list_teams", Title: "List Teams",
		Description: "List every Team with its ID, parent, Team lead and members.",
	}, t.listTeams)
	addAdminRead(server, t, &sdk.Tool{
		Name: "list_people", Title: "List People",
		Description: "List every Person with their Slack user ID, Team, HR Attributes, and whether they are an Admin or deactivated.",
	}, t.listPeople)
	addChange(server, t, adminChange[struct{}]{
		tool:    &sdk.Tool{Name: "sync_people", Title: "Sync People from Slack", Description: "Sync People from the Slack workspace now."},
		action:  "Sync People from Slack",
		prepare: t.Syncer.WithDirectory,
		run: func(ctx context.Context, _ *ent.Person, _ struct{}) (string, error) {
			return "People synced from Slack.", t.Syncer.Sync(ctx)
		},
	})
	addChange(server, t, adminChange[SetAdminInput]{
		tool:   &sdk.Tool{Name: "set_admin", Title: "Set the Admin flag", Description: "Make a Person an Admin, or remove their Admin flag. OpenDX always keeps one Admin."},
		action: "Set Admin flag", target: func(in SetAdminInput) string { return personTarget(in.SlackUserID) },
		run: func(ctx context.Context, _ *ent.Person, in SetAdminInput) (string, error) {
			err := t.People.SetAdmin(ctx, in.SlackUserID, in.Admin)
			switch {
			case errors.Is(err, people.ErrNotAPerson):
				return "", errors.New("no Person has that Slack user ID")
			case errors.Is(err, people.ErrLastAdmin):
				return "", errors.New("can't remove the last Admin; make someone else an Admin first")
			}
			return "Admin flag set.", err
		},
	})
	addChange(server, t, adminChange[CreateTeamInput]{
		tool:   &sdk.Tool{Name: "create_team", Title: "Create a Team", Description: "Create a Team, at the top level or under a parent Team."},
		action: "Create Team",
		target: func(in CreateTeamInput) string { return in.Name },
		run: func(ctx context.Context, _ *ent.Person, in CreateTeamInput) (string, error) {
			id, err := t.People.CreateTeam(ctx, in.Name, optionalTeam(in.ParentTeamID))
			return fmt.Sprintf("Created Team %d.", id), err
		},
	})
	addChange(server, t, adminChange[RenameTeamInput]{
		tool:   &sdk.Tool{Name: "rename_team", Title: "Rename a Team", Description: "Rename a Team."},
		action: "Rename Team", target: func(in RenameTeamInput) string { return teamTarget(in.TeamID) },
		run: func(ctx context.Context, _ *ent.Person, in RenameTeamInput) (string, error) {
			return "Team renamed.", t.People.RenameTeam(ctx, in.TeamID, in.Name)
		},
	})
	addChange(server, t, adminChange[MoveTeamInput]{
		tool:   &sdk.Tool{Name: "move_team", Title: "Move a Team", Description: `Move a Team under another parent Team ("move Payments under Platform"), or to the top level.`},
		action: "Move Team", target: func(in MoveTeamInput) string { return teamTarget(in.TeamID) },
		run: func(ctx context.Context, _ *ent.Person, in MoveTeamInput) (string, error) {
			return "Team moved.", t.People.MoveTeam(ctx, in.TeamID, optionalTeam(in.ParentTeamID))
		},
	})
	addChange(server, t, adminChange[DeleteTeamInput]{
		tool: &sdk.Tool{Name: "delete_team", Title: "Delete a Team", Description: "Delete an empty Team (no members or sub-Teams). " +
			"It can't be undone, so it needs confirm: true; ask the user to confirm first."},
		action: "Delete Team", target: func(in DeleteTeamInput) string { return teamTarget(in.TeamID) },
		run: func(ctx context.Context, _ *ent.Person, in DeleteTeamInput) (string, error) {
			if !in.Confirm {
				return "", errNeedsConfirm("Deleting a Team")
			}
			return "Team deleted.", t.People.DeleteTeam(ctx, in.TeamID)
		},
	})
	addChange(server, t, adminChange[SetTeamLeadInput]{
		tool:   &sdk.Tool{Name: "set_team_lead", Title: "Set a Team lead", Description: "Link a Person to a Team as its Team lead, or clear the Team lead."},
		action: "Set Team lead", target: func(in SetTeamLeadInput) string { return teamTarget(in.TeamID) },
		run: func(ctx context.Context, _ *ent.Person, in SetTeamLeadInput) (string, error) {
			return "Team lead set.", t.People.SetTeamLead(ctx, in.TeamID, in.SlackUserID)
		},
	})
	addChange(server, t, adminChange[AssignTeamInput]{
		tool:   &sdk.Tool{Name: "assign_team", Title: "Assign a Person to a Team", Description: "Put a Person in a Team, or take them out of their Team."},
		action: "Assign Team", target: func(in AssignTeamInput) string { return personTarget(in.SlackUserID) },
		run: func(ctx context.Context, _ *ent.Person, in AssignTeamInput) (string, error) {
			return "Team assigned.", t.People.AssignTeam(ctx, in.SlackUserID, optionalTeam(in.TeamID))
		},
	})
	addChange(server, t, adminChange[SetAttributeInput]{
		tool:   &sdk.Tool{Name: "set_attribute", Title: "Set an HR Attribute", Description: "Set or remove one of a Person's HR Attributes, such as Location."},
		action: "Set Attribute", target: func(in SetAttributeInput) string { return personTarget(in.SlackUserID) },
		run: func(ctx context.Context, _ *ent.Person, in SetAttributeInput) (string, error) {
			return "Attribute set.", t.People.SetAttribute(ctx, in.SlackUserID, in.Key, in.Value)
		},
	})
	addChange(server, t, adminChange[SelfReportedAttributeInput]{
		tool: &sdk.Tool{Name: "add_self_reported_attribute", Title: "Add a self-reported Attribute",
			Description: "Add an Attribute Respondents answer themselves on the Driver ratings step."},
		action: "Add self-reported Attribute", target: func(in SelfReportedAttributeInput) string { return in.Name },
		run: func(ctx context.Context, _ *ent.Person, in SelfReportedAttributeInput) (string, error) {
			return "Attribute added.", t.Survey.AddSelfReportedAttribute(ctx, schema.SelfReportedAttribute{Name: in.Name, Prompt: in.Prompt, Options: in.Options})
		},
	})
}

// PersonSummary is a Person as list_people and list_teams show them.
type PersonSummary struct {
	SlackUserID string            `json:"slack_user_id"`
	Name        string            `json:"name"`
	Email       string            `json:"email,omitempty"`
	Admin       bool              `json:"admin"`
	Deactivated bool              `json:"deactivated"`
	TeamID      int               `json:"team_id,omitempty"`
	Team        string            `json:"team,omitempty" jsonschema:"the Team's path, top level first"`
	Attributes  map[string]string `json:"attributes,omitempty" jsonschema:"HR Attributes"`
}

func personSummary(p people.Person) PersonSummary {
	out := PersonSummary{SlackUserID: p.SlackUserID, Name: p.Name, Email: p.Email, Admin: p.Admin, Deactivated: p.Deactivated}
	if p.Team != nil {
		out.TeamID, out.Team = p.Team.ID, strings.Join(p.Team.Path, " / ")
	}
	if len(p.Attributes) > 0 {
		out.Attributes = make(map[string]string, len(p.Attributes))
		for _, a := range p.Attributes {
			out.Attributes[a.Key] = a.Value
		}
	}
	return out
}

// People is the result of list_people.
type People struct {
	People []PersonSummary `json:"people"`
}

func (t tools) listPeople(ctx context.Context, _ *ent.Person, _ struct{}) (People, error) {
	all, err := t.People.People(ctx)
	if err != nil {
		return People{}, err
	}
	out := People{People: make([]PersonSummary, 0, len(all))}
	for _, p := range all {
		out.People = append(out.People, personSummary(p))
	}
	return out, nil
}

// TeamSummary is a Team as list_teams shows it.
type TeamSummary struct {
	ID       int      `json:"id"`
	Name     string   `json:"name"`
	Path     string   `json:"path" jsonschema:"the Team's ancestors and itself, top level first"`
	ParentID int      `json:"parent_id,omitempty"`
	Lead     string   `json:"lead,omitempty" jsonschema:"the Team lead's Slack user ID"`
	Members  []string `json:"members" jsonschema:"Slack user IDs"`
}

// Teams is the result of list_teams.
type Teams struct {
	Teams []TeamSummary `json:"teams"`
}

func (t tools) listTeams(ctx context.Context, _ *ent.Person, _ struct{}) (Teams, error) {
	tree, err := t.People.Tree(ctx)
	if err != nil {
		return Teams{}, err
	}
	everyone, err := t.People.People(ctx)
	if err != nil {
		return Teams{}, err
	}
	members := make(map[int][]string)
	for _, p := range everyone {
		if p.Team != nil {
			members[p.Team.ID] = append(members[p.Team.ID], p.SlackUserID)
		}
	}
	out := Teams{Teams: []TeamSummary{}}
	for _, team := range people.Flatten(tree) {
		summary := TeamSummary{ID: team.ID, Name: team.Name, Path: strings.Join(team.Path, " / "), Members: append([]string{}, members[team.ID]...)}
		if team.ParentID != nil {
			summary.ParentID = *team.ParentID
		}
		detail, err := t.People.Team(ctx, team.ID)
		if err != nil {
			return Teams{}, err
		}
		if detail.Lead != nil {
			summary.Lead = detail.Lead.SlackUserID
		}
		out.Teams = append(out.Teams, summary)
	}
	return out, nil
}

func (t tools) libraryTools(server *sdk.Server) {
	addAdminRead(server, t, &sdk.Tool{
		Name: "get_snapshot_settings", Title: "Get the next Snapshot's settings",
		Description: "Get the next Snapshot's settings: eligibility, schedule, which Drivers, Workflows and CSAT items it asks (with each CSAT item's Audience), " +
			"the Audience choices, the organization name, reminder settings and lifecycle messages.",
	}, t.snapshotSettings)
	addChange(server, t, adminChange[CreateDriverInput]{
		tool:   &sdk.Tool{Name: "create_driver", Title: "Create a Driver", Description: "Add a Driver to the Question library. New Drivers are selected for the next Snapshot."},
		action: "Create Driver", target: func(in CreateDriverInput) string { return in.Name },
		run: func(ctx context.Context, _ *ent.Person, in CreateDriverInput) (string, error) {
			return "Driver created.", t.Survey.CreateDriver(ctx, in.Name, in.SurveyItem, in.VoteLabel)
		},
	})
	addChange(server, t, adminChange[WorkflowInput]{
		tool:   &sdk.Tool{Name: "create_workflow", Title: "Create a Workflow", Description: "Add a Workflow to the Question library."},
		action: "Create Workflow", target: func(in WorkflowInput) string { return in.Name },
		run: func(ctx context.Context, _ *ent.Person, in WorkflowInput) (string, error) {
			return "Workflow created.", t.Survey.CreateWorkflow(ctx, survey.QuestionEdit{
				Name: in.Name, SurveyItem: in.SurveyItem, Options: options(in.Options),
				Workflow: survey.WorkflowFields{
					Unit: in.Unit, OptimalMin: in.OptimalMin, OptimalMax: in.OptimalMax,
					LowerIsBetter: in.LowerIsBetter, TimeLoss: in.TimeLoss, Drivers: in.Drivers,
				},
			})
		},
	})
	addChange(server, t, adminChange[CreateCSATItemInput]{
		tool:   &sdk.Tool{Name: "create_csat_item", Title: "Create a CSAT item", Description: "Add a CSAT item (an internal or third-party tool or practice) to the Question library."},
		action: "Create CSAT item", target: func(in CreateCSATItemInput) string { return in.Name },
		run: func(ctx context.Context, _ *ent.Person, in CreateCSATItemInput) (string, error) {
			return "CSAT item created.", t.Survey.CreateCSATItem(ctx, in.Name, in.Description)
		},
	})
	addChange(server, t, adminChange[EditQuestionInput]{
		tool: &sdk.Tool{Name: "edit_question", Title: "Edit a question", Description: "Edit a question in the Question library. Omitted fields keep their current values. " +
			"Past Snapshots keep the wording they asked."},
		action: "Edit question", target: func(in EditQuestionInput) string { return in.Kind + " " + in.Key },
		run: t.editQuestion,
	})
	addChange(server, t, adminChange[QuestionInput]{
		tool: &sdk.Tool{Name: "archive_question", Title: "Archive a question", Description: "Take a question out of the Question library because its meaning changed. " +
			"Past Snapshots still show it; its replacement is a new question."},
		action: "Archive question", target: func(in QuestionInput) string { return in.Kind + " " + in.Key },
		run: func(ctx context.Context, _ *ent.Person, in QuestionInput) (string, error) {
			return "Question archived.", t.Survey.ArchiveQuestion(ctx, in.Kind, in.Key)
		},
	})
	addChange(server, t, adminChange[SelectInput]{
		tool:   &sdk.Tool{Name: "select_drivers", Title: "Select Drivers", Description: "Choose the Drivers the next Snapshot asks."},
		action: "Select Drivers",
		run: func(ctx context.Context, _ *ent.Person, in SelectInput) (string, error) {
			return "Drivers selected.", t.Survey.SelectDrivers(ctx, in.Keys)
		},
	})
	addChange(server, t, adminChange[SelectInput]{
		tool:   &sdk.Tool{Name: "select_workflows", Title: "Select Workflows", Description: "Choose the Workflows the next Snapshot asks."},
		action: "Select Workflows",
		run: func(ctx context.Context, _ *ent.Person, in SelectInput) (string, error) {
			return "Workflows selected.", t.Survey.SelectWorkflows(ctx, in.Keys)
		},
	})
	addChange(server, t, adminChange[SelectInput]{
		tool:   &sdk.Tool{Name: "select_csat_items", Title: "Select CSAT items", Description: "Choose the CSAT items the next Snapshot asks."},
		action: "Select CSAT items",
		run: func(ctx context.Context, _ *ent.Person, in SelectInput) (string, error) {
			return "CSAT items selected.", t.Survey.SelectCSATItems(ctx, in.Keys)
		},
	})
	addChange(server, t, adminChange[AudienceInput]{
		tool:   &sdk.Tool{Name: "set_csat_audience", Title: "Set a CSAT item's Audience", Description: "Choose who rates a CSAT item: everyone, or Respondents in the given Teams or with the given Attribute values."},
		action: "Set CSAT Audience", target: func(in AudienceInput) string { return "CSAT item " + in.Key },
		run: func(ctx context.Context, _ *ent.Person, in AudienceInput) (string, error) {
			return "Audience set.", t.Survey.SetCSATAudience(ctx, in.Key, in.Teams, in.Attributes)
		},
	})
}

func (t tools) editQuestion(ctx context.Context, _ *ent.Person, in EditQuestionInput) (string, error) {
	editor, err := t.Survey.EditQuestion(ctx, in.Kind, in.Key)
	if err != nil {
		return "", err
	}
	q := editor.Question
	edit := survey.QuestionEdit{
		Name: cmpOr(in.Name, q.Name), SurveyItem: cmpOr(in.SurveyItem, q.SurveyItem), VoteLabel: cmpOr(in.VoteLabel, q.VoteLabel),
		Workflow: survey.WorkflowFields{
			Unit: cmpOr(in.Unit, q.Unit), OptimalMin: q.OptimalMin, OptimalMax: q.OptimalMax,
			LowerIsBetter: q.LowerIsBetter, TimeLoss: q.TimeLoss, Drivers: editor.DriverKeys,
		},
	}
	if in.Options != nil {
		edit.Options = options(in.Options)
	} else {
		for i, o := range q.Options {
			edit.Options = append(edit.Options, survey.OptionEdit{Position: i, Label: o.Label, Value: o.Value})
		}
	}
	if in.OptimalMin != nil {
		edit.Workflow.OptimalMin = in.OptimalMin
	}
	if in.OptimalMax != nil {
		edit.Workflow.OptimalMax = in.OptimalMax
	}
	if in.LowerIsBetter != nil {
		edit.Workflow.LowerIsBetter = *in.LowerIsBetter
	}
	if in.TimeLoss != nil {
		edit.Workflow.TimeLoss = *in.TimeLoss
	}
	if in.Drivers != nil {
		edit.Workflow.Drivers = in.Drivers
	}
	return "Question saved.", t.Survey.SaveQuestion(ctx, in.Kind, in.Key, edit)
}

func cmpOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// Selectable is a question the next Snapshot can ask.
type Selectable struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
	Audience string `json:"audience,omitempty" jsonschema:"CSAT items: who rates it"`
}

// AudienceOption is a Team or Attribute value a CSAT Audience can include.
type AudienceOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SnapshotSettings is the result of get_snapshot_settings.
type SnapshotSettings struct {
	Eligibility      survey.Eligibility `json:"eligibility"`
	OrganizationName string             `json:"organization_name"`
	Draft            *Schedule          `json:"draft" jsonschema:"the scheduled next Snapshot; null when none is scheduled"`
	Drivers          []Selectable       `json:"drivers"`
	Workflows        []Selectable       `json:"workflows"`
	CSATItems        []Selectable       `json:"csat_items"`
	AudienceOptions  struct {
		Teams      []AudienceOption `json:"teams"`
		Attributes []AudienceOption `json:"attributes"`
	} `json:"audience_options"`
	Reminders ReminderSettingsInput  `json:"reminders"`
	Messages  LifecycleMessagesInput `json:"lifecycle_messages"`
}

// Schedule is a Snapshot's send date and response window.
type Schedule struct {
	RescheduleRequired bool   `json:"reschedule_required" jsonschema:"true when the Draft is paused until an Admin saves a new schedule"`
	SendDate           string `json:"send_date"`
	Weeks              int    `json:"weeks"`
	Deadline           string `json:"deadline" jsonschema:"the Friday the response window ends"`
}

func schedule(timing survey.SnapshotTiming) *Schedule {
	return &Schedule{RescheduleRequired: timing.RescheduleRequired, SendDate: date(timing.SendDate), Weeks: timing.Weeks, Deadline: date(timing.Deadline)}
}

func (t tools) snapshotSettings(ctx context.Context, _ *ent.Person, _ struct{}) (SnapshotSettings, error) {
	out := SnapshotSettings{Drivers: []Selectable{}, Workflows: []Selectable{}, CSATItems: []Selectable{}}
	var err error
	if out.OrganizationName, err = t.Survey.OrganizationName(ctx); err != nil {
		return out, err
	}
	if out.Eligibility, err = t.Survey.SnapshotEligibility(ctx); err != nil {
		return out, err
	}
	timing, err := t.Survey.DraftTiming(ctx, t.Clock.Now())
	if err != nil {
		return out, err
	}
	if timing != nil {
		out.Draft = schedule(*timing)
	}
	drivers, err := t.Survey.Drivers(ctx)
	if err != nil {
		return out, err
	}
	for _, d := range drivers {
		out.Drivers = append(out.Drivers, Selectable{Key: d.Key, Name: d.Name, Selected: d.Selected})
	}
	workflows, err := t.Survey.Workflows(ctx)
	if err != nil {
		return out, err
	}
	for _, w := range workflows {
		out.Workflows = append(out.Workflows, Selectable{Key: w.Key, Name: w.Name, Selected: w.Selected})
	}
	items, err := t.Survey.CSATItems(ctx)
	if err != nil {
		return out, err
	}
	out.AudienceOptions.Teams, out.AudienceOptions.Attributes = []AudienceOption{}, []AudienceOption{}
	for i, item := range items {
		out.CSATItems = append(out.CSATItems, Selectable{Key: item.Key, Name: item.Name, Selected: item.Selected, Audience: item.AudienceLabel})
		if i > 0 {
			continue
		}
		editor, err := t.Survey.CSATAudience(ctx, item.Key)
		if err != nil {
			return out, err
		}
		for _, o := range editor.Teams {
			out.AudienceOptions.Teams = append(out.AudienceOptions.Teams, AudienceOption{Value: o.Value, Label: o.Label})
		}
		for _, o := range editor.Attributes {
			out.AudienceOptions.Attributes = append(out.AudienceOptions.Attributes, AudienceOption{Value: o.Value, Label: o.Label})
		}
	}
	reminders, err := t.Survey.ReminderSettings(ctx)
	if err != nil {
		return out, err
	}
	out.Reminders = ReminderSettingsInput{
		Frequency: string(reminders.Frequency), DeliveryTime: reminders.DeliveryTime, TeamFrequency: string(reminders.TeamFrequency),
		PreSnapshotEnabled: reminders.PreSnapshotEnabled, PreSnapshotMessage: reminders.PreSnapshotMessage,
	}
	messages, err := t.Survey.LifecycleMessages(ctx)
	if err != nil {
		return out, err
	}
	out.Messages = LifecycleMessagesInput{Sender: messages.Sender, Begins: messages.Begins, Closes: messages.Closes}
	return out, nil
}

func (t tools) lifecycleTools(server *sdk.Server) {
	addAdminRead(server, t, &sdk.Tool{
		Name: "get_response_rate", Title: "Get Participation",
		Description: "Get the latest Snapshot that has opened: its state, schedule, whether it can be closed yet, and how many Respondents have responded, overall and by Team while open. After close, only reportable overall counts are available.",
	}, t.responseRate)
	addAdminRead(server, t, &sdk.Tool{
		Name: "list_nudges", Title: "List Nudges",
		Description: "List the Nudges scheduled for the open Snapshot, with their IDs, and the Teams overrides can target.",
	}, t.listNudges)
	addChange(server, t, adminChange[OrganizationNameInput]{
		tool:   &sdk.Tool{Name: "set_organization_name", Title: "Set the organization name", Description: "Set the organization name used in question wording and messages."},
		action: "Rename organization", target: func(in OrganizationNameInput) string { return in.Name },
		run: func(ctx context.Context, _ *ent.Person, in OrganizationNameInput) (string, error) {
			return "Organization name set.", t.Survey.SetOrganizationName(ctx, in.Name)
		},
	})
	addChange(server, t, adminChange[ScheduleSnapshotInput]{
		tool:   &sdk.Tool{Name: "schedule_snapshot", Title: "Schedule the next Snapshot", Description: "Set the next Snapshot's send date (a Monday on or after today in UTC) and its response window of 1 or 2 weeks. Requires at least 3 active People with a Team. Saving resumes a paused Draft."},
		action: "Schedule Snapshot", target: func(in ScheduleSnapshotInput) string { return in.SendDate },
		run: func(ctx context.Context, _ *ent.Person, in ScheduleSnapshotInput) (string, error) {
			return "Snapshot scheduled.", t.Survey.ScheduleSnapshot(ctx, in.SendDate, in.Weeks, t.Clock.Now())
		},
	})
	addChange(server, t, adminChange[ReminderSettingsInput]{
		tool:   &sdk.Tool{Name: "set_reminder_settings", Title: "Set reminder settings", Description: "Set how often Respondents and Team leads get reminder Notifications, when they are delivered, and the pre-Snapshot message."},
		action: "Update reminder settings",
		run: func(ctx context.Context, _ *ent.Person, in ReminderSettingsInput) (string, error) {
			return "Reminder settings saved.", t.Survey.SetReminderSettings(ctx, notification.Settings{
				Frequency: notification.Frequency(in.Frequency), DeliveryTime: in.DeliveryTime, TeamFrequency: notification.Frequency(in.TeamFrequency),
				PreSnapshotEnabled: in.PreSnapshotEnabled, PreSnapshotMessage: in.PreSnapshotMessage,
			})
		},
	})
	addChange(server, t, adminChange[LifecycleMessagesInput]{
		tool:   &sdk.Tool{Name: "set_lifecycle_messages", Title: "Set lifecycle messages", Description: "Set invitation and results text. The sender also appears on reminders and progress updates. Obtain the sender’s permission before selecting them. Omit the sender to use the bot."},
		action: "Update lifecycle messages",
		run: func(ctx context.Context, _ *ent.Person, in LifecycleMessagesInput) (string, error) {
			return "Lifecycle messages saved.", t.Survey.SetLifecycleMessages(ctx, survey.LifecycleMessages{Sender: in.Sender, Begins: in.Begins, Closes: in.Closes})
		},
	})
	addChange(server, t, adminChange[ScheduleNudgeInput]{
		tool:   &sdk.Tool{Name: "schedule_nudge", Title: "Schedule a Nudge", Description: "Schedule a Nudge: a Slack direct message, sent on behalf of a chosen Person, reminding Respondents of the open Snapshot who haven't responded."},
		action: "Schedule Nudge", target: func(in ScheduleNudgeInput) string { return in.Day },
		run: func(ctx context.Context, _ *ent.Person, in ScheduleNudgeInput) (string, error) {
			overrides := make([]schema.NudgeOverride, len(in.Overrides))
			for i, o := range in.Overrides {
				if o.TeamID < 0 {
					return "", survey.ErrNudgeOverride
				}
				overrides[i] = schema.NudgeOverride{TeamID: o.TeamID, Key: o.Key, Value: o.Value, Sender: o.Sender, Message: o.Message}
			}
			return "Nudge scheduled.", t.Survey.ScheduleNudge(ctx, t.Clock.Now(), in.Day, in.Sender, in.Message, overrides)
		},
	})
	addChange(server, t, adminChange[CancelNudgeInput]{
		tool:   &sdk.Tool{Name: "cancel_nudge", Title: "Cancel a Nudge", Description: "Cancel a scheduled Nudge of the open Snapshot."},
		action: "Cancel Nudge", target: func(in CancelNudgeInput) string { return "Nudge " + strconv.Itoa(in.NudgeID) },
		run: func(ctx context.Context, _ *ent.Person, in CancelNudgeInput) (string, error) {
			cancelled, err := t.Survey.CancelNudge(ctx, in.NudgeID)
			if err == nil && !cancelled {
				err = errors.New("no Nudge of the open Snapshot has that ID; call list_nudges for the IDs")
			}
			return "Nudge cancelled.", err
		},
	})
	addChange(server, t, adminChange[CloseSnapshotInput]{
		tool: &sdk.Tool{Name: "close_snapshot", Title: "Close a Snapshot", Description: "Close the Open Snapshot after 5 working days or when Participation reaches 90%. Closing publishes its results. " +
			"It can't be undone, so it needs confirm: true; ask the user to confirm first."},
		action: "Close Snapshot", target: func(in CloseSnapshotInput) string { return "Snapshot " + strconv.Itoa(in.SnapshotID) },
		prepare: t.Survey.WithCloseGuard,
		run: func(ctx context.Context, _ *ent.Person, in CloseSnapshotInput) (string, error) {
			if !in.Confirm {
				return "", errNeedsConfirm("Closing a Snapshot")
			}
			if err := t.Survey.CloseSnapshot(ctx, in.SnapshotID, t.Clock.Now()); err != nil {
				return "", err
			}
			if t.NotifySnapshotClosed != nil {
				audit.AfterCommit(ctx, t.NotifySnapshotClosed)
			}
			return "Snapshot closed; its results are published.", nil
		},
	})
}

// TeamResponses counts a Team's Responses.
type TeamResponses struct {
	Team        string `json:"team"`
	Responses   int    `json:"responses"`
	Respondents int    `json:"respondents"`
}

// ResponseRateStatus is the result of get_response_rate.
type ResponseRateStatus struct {
	SnapshotID  int             `json:"snapshot_id,omitempty" jsonschema:"absent when no Snapshot has opened yet"`
	State       string          `json:"state,omitempty" jsonschema:"Open or Closed"`
	Schedule    *Schedule       `json:"schedule,omitempty"`
	CanClose    bool            `json:"can_close" jsonschema:"whether close_snapshot can close it under the earliest-close rule"`
	Responses   *int            `json:"responses" jsonschema:"null when unavailable or suppressed"`
	Respondents *int            `json:"respondents" jsonschema:"null when unavailable or suppressed"`
	Teams       []TeamResponses `json:"teams" jsonschema:"by the Team each Respondent had when the Snapshot opened; only while it is open"`
}

func (t tools) responseRate(ctx context.Context, admin *ent.Person, _ struct{}) (ResponseRateStatus, error) {
	latest, err := t.Survey.LatestSnapshot(ctx, t.Clock.Now())
	out := ResponseRateStatus{Teams: []TeamResponses{}}
	if err != nil || latest == nil {
		return out, err
	}
	out.SnapshotID, out.State, out.Schedule, out.CanClose = latest.ID, latest.State, schedule(latest.Timing), latest.CanClose()
	if latest.State == "Closed" {
		report, err := t.Results.Overview(ctx, admin.ID, latest.ID, 0, "")
		if err != nil {
			return out, err
		}
		if report.ResponseRate.Known() {
			out.Responses, out.Respondents = ptr(report.ResponseRate.Responses), ptr(report.ResponseRate.Respondents)
		}
		return out, nil
	}
	out.Responses, out.Respondents = ptr(latest.Responses.Finished), ptr(latest.Responses.Total)
	for _, team := range latest.ByTeam {
		out.Teams = append(out.Teams, TeamResponses{Team: team.Name, Responses: team.Finished, Respondents: team.Total})
	}
	return out, nil
}

// Nudge is a scheduled Nudge.
type Nudge struct {
	ID        int                  `json:"id"`
	Day       string               `json:"day"`
	Sender    string               `json:"sender"`
	Message   string               `json:"message"`
	Overrides []NudgeOverrideInput `json:"overrides"`
}

// NudgeTeam is a Team a Nudge override can target.
type NudgeTeam struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Nudges is the result of list_nudges.
type Nudges struct {
	Open     bool        `json:"open" jsonschema:"whether a Snapshot is open; Nudges need one"`
	Deadline string      `json:"deadline,omitempty"`
	Nudges   []Nudge     `json:"nudges"`
	Teams    []NudgeTeam `json:"teams"`
}

func (t tools) listNudges(ctx context.Context, _ *ent.Person, _ struct{}) (Nudges, error) {
	out := Nudges{Nudges: []Nudge{}, Teams: []NudgeTeam{}}
	s, err := t.Survey.NudgeSchedule(ctx)
	if err != nil || s == nil {
		return out, err
	}
	out.Open, out.Deadline = true, date(s.Deadline)
	for _, n := range s.Nudges {
		nudge := Nudge{ID: n.ID, Day: n.Day, Sender: n.Sender, Message: n.Message, Overrides: []NudgeOverrideInput{}}
		for _, o := range n.Overrides {
			nudge.Overrides = append(nudge.Overrides, NudgeOverrideInput{TeamID: o.TeamID, Key: o.Key, Value: o.Value, Sender: o.Sender, Message: o.Message})
		}
		out.Nudges = append(out.Nudges, nudge)
	}
	for _, team := range s.Teams {
		out.Teams = append(out.Teams, NudgeTeam{ID: team.ID, Name: team.Name})
	}
	return out, nil
}
