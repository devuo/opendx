// Package mcp is opendx's remote MCP server over streamable HTTP. Every request
// must carry an OAuth access token that opendx issued. The tools are thin
// wrappers over the results query service and the survey service, so MCP
// applies exactly the same rules as the web app: published Snapshots only,
// the Minimum group size, and no individual answers.
package mcp

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/scoring"
	"github.com/devuo/opendx/internal/survey"
)

// ErrInvalidToken is what Authenticate returns for a token that is missing,
// malformed, expired, or belongs to someone who can't sign in.
var ErrInvalidToken = auth.ErrInvalidToken

// Caller is the Person an access token was issued to.
type Caller struct {
	PersonID    int
	SlackUserID string
	AdminAccess bool
}

// Options configure the MCP server.
type Options struct {
	Results *results.Service
	Survey  *survey.Service
	People  *people.Service
	Syncer  *people.Syncer
	// Audit records every change made through the Admin tools.
	Audit *audit.Log
	Clock clock.Clock
	// NotifySnapshotClosed wakes the close Notification delivery.
	NotifySnapshotClosed func()
	// Authenticate checks a bearer token and returns its Person. It returns an
	// error wrapping ErrInvalidToken to refuse the token.
	Authenticate func(ctx context.Context, token string) (Caller, error)
	// ResourceMetadataURL is the OAuth protected resource metadata URL, sent in
	// the WWW-Authenticate header of refused requests so clients can find
	// opendx's authorization server.
	ResourceMetadataURL string
	// Origin is opendx's own origin (scheme://host[:port]). Browser requests
	// from any other origin are refused, as Streamable HTTP requires, so a
	// web page can't reach the tools through DNS rebinding or a stolen token.
	Origin string
	Logger *slog.Logger
}

const callerKey = "opendx_person_id"
const adminAccessKey = "opendx_admin_access"

// Handler returns the MCP endpoint's HTTP handler.
func Handler(o Options) http.Handler {
	server := sdk.NewServer(&sdk.Implementation{Name: "opendx", Title: "opendx developer experience results", Version: "1"}, &sdk.ServerOptions{
		Instructions: "opendx holds an organization's developer-experience survey results. Results come from closed Snapshots only, " +
			"and any aggregate covering fewer than 3 Responses is hidden. Call describe_question_library to explain what a score means. " +
			"Admins can also manage Teams, People, the Question library and Snapshots; tools that change something are recorded in the audit log, " +
			"and delete_team and close_snapshot need confirm: true, so ask the user before passing it.",
	})
	t := tools{o}
	sdk.AddTool(server, &sdk.Tool{
		Name:        "list_snapshots",
		Title:       "List Snapshots",
		Description: "List the Snapshots whose results are published (closed Snapshots), newest first, with their IDs and send dates.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, t.listSnapshots)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_driver_results",
		Title: "Get Driver results",
		Description: "Get the Driver scores, changes, Vote ranks and the Experience Index for a published Snapshot (the latest one when snapshot_id is omitted), " +
			"with the same comparison and filter as the web app's Drivers tab. " +
			"A Driver score is the percentage of applicable ratings that were Very often or Always. " +
			"Scores and counts are null when fewer than 3 Responses have an applicable rating.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, t.driverResults)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "describe_question_library",
		Title: "Describe the Question library",
		Description: "Describe the active Question library (archived questions are left out): every Driver, Workflow, Outcome, Allocation question, CSAT item and self-reported Attribute, with their wording, " +
			"scales, optimal ranges and which Workflows relate to each Driver, plus how Driver scores and the Experience Index are calculated.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, t.describeLibrary)
	t.readTools(server)
	t.adminTools(server)

	// Stateless: each request carries its own token and nothing is kept
	// between requests, which suits a single Machine that restarts on deploy.
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: o.Logger})
	verify := func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		caller, err := o.Authenticate(ctx, token)
		if err != nil {
			return nil, err
		}
		return &auth.TokenInfo{UserID: caller.SlackUserID, Extra: map[string]any{callerKey: caller.PersonID, adminAccessKey: caller.AdminAccess}}, nil
	}
	// Authenticate checks expiry against opendx's injected clock, so the
	// middleware's own wall-clock expiry check is turned off.
	authenticated := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL:    o.ResourceMetadataURL,
		AllowMissingExpiration: true,
	})(mcpHandler)
	return checkOrigin(o.Origin, authenticated)
}

// checkOrigin refuses, with 403, any request whose Origin header is present
// and isn't opendx's own origin. It runs before authentication and for every
// method. Clients that aren't browsers send no Origin and are let through.
func checkOrigin(origin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, sent := r.Header["Origin"]; sent && (len(got) != 1 || got[0] != origin) {
			http.Error(w, "requests from this origin aren't allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type tools struct{ Options }

func callerID(req *sdk.CallToolRequest) (int, error) {
	if req.Extra != nil && req.Extra.TokenInfo != nil {
		if id, ok := req.Extra.TokenInfo.Extra[callerKey].(int); ok {
			return id, nil
		}
	}
	return 0, results.ErrSignInRequired
}

// Snapshot is a published Snapshot.
type Snapshot struct {
	ID       int    `json:"id" jsonschema:"the Snapshot ID, used as snapshot_id by other tools"`
	SendDate string `json:"send_date" jsonschema:"the date the Snapshot was sent, YYYY-MM-DD"`
}

// SnapshotList is the result of list_snapshots.
type SnapshotList struct {
	Snapshots []Snapshot `json:"snapshots"`
}

func (t tools) listSnapshots(ctx context.Context, req *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, SnapshotList, error) {
	id, err := callerID(req)
	if err != nil {
		return nil, SnapshotList{}, err
	}
	snapshots, err := t.Results.Snapshots(ctx, id)
	if err != nil {
		return nil, SnapshotList{}, err
	}
	out := SnapshotList{Snapshots: make([]Snapshot, 0, len(snapshots))}
	for _, s := range snapshots {
		out.Snapshots = append(out.Snapshots, Snapshot{ID: s.ID, SendDate: s.SendDate.Format(time.DateOnly)})
	}
	return nil, out, nil
}

// DriverResult is one Driver's score in a Snapshot.
type DriverResult struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	SurveyItem string   `json:"survey_item" jsonschema:"the statement Respondents rated, as worded in that Snapshot"`
	Score      *float64 `json:"score" jsonschema:"percent favorable, 0-100; null when hidden by the Minimum group size"`
	Responses  *int     `json:"responses" jsonschema:"Responses with an applicable rating; null when hidden by the Minimum group size"`
	Change     *Change  `json:"change" jsonschema:"null when the comparison Snapshot didn't ask it"`
	VoteRank   *int     `json:"vote_rank,omitempty" jsonschema:"the Driver's rank by Votes across the whole Snapshot; absent when unranked"`
}

// DriverResults is the result of get_driver_results.
type DriverResults struct {
	Selected
	ExperienceIndex *float64       `json:"experience_index" jsonschema:"the unweighted average of the shown Driver scores, 0-100; null when every Driver score is hidden"`
	Drivers         []DriverResult `json:"drivers"`
}

func (t tools) driverResults(ctx context.Context, req *sdk.CallToolRequest, in ResultsInput) (*sdk.CallToolResult, DriverResults, error) {
	id, err := callerID(req)
	if err == nil {
		err = in.check()
	}
	if err != nil {
		return nil, DriverResults{}, resultsError(err)
	}
	report, err := t.Results.Drivers(ctx, id, in.SnapshotID, in.CompareTo, in.Filter)
	if err != nil {
		return nil, DriverResults{}, resultsError(err)
	}
	if report.SnapshotID == 0 {
		return nil, DriverResults{}, errNothingPublished
	}
	out := DriverResults{
		Selected:        selected(report.Selection),
		ExperienceIndex: report.ExperienceIndex,
		Drivers:         make([]DriverResult, 0, len(report.Drivers)),
	}
	for _, d := range report.Drivers {
		r := DriverResult{Key: d.Key, Name: d.Name, SurveyItem: d.SurveyItem, Change: change(d.Comparison)}
		r.Score, r.Responses = score(d.Score)
		if d.Votes != nil {
			rank := d.Votes.Rank
			r.VoteRank = &rank
		}
		out.Drivers = append(out.Drivers, r)
	}
	return nil, out, nil
}

// Scale describes a rating scale and how it is scored.
type Scale struct {
	Options    []string `json:"options" jsonschema:"the answers, from lowest to highest, then the answer left out of scoring"`
	Favorable  []string `json:"favorable" jsonschema:"the answers that count as favorable"`
	Excluded   []string `json:"excluded" jsonschema:"the answers left out of scoring"`
	Definition string   `json:"definition"`
}

// Option is one answer to a question, with the number used to score it. A
// Driver or CSAT option with no value is left out of scoring; Workflow and
// Outcome options always have one, and zero is a real answer.
type Option struct {
	Label string   `json:"label"`
	Value *float64 `json:"value,omitempty"`
}

// LibraryDriver is a Driver in the Question library.
type LibraryDriver struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	SurveyItem string `json:"survey_item"`
	VoteLabel  string `json:"vote_label"`

	Selected  bool     `json:"selected" jsonschema:"whether the Driver is in the next Snapshot"`
	Options   []Option `json:"options"`
	Workflows []string `json:"workflows" jsonschema:"keys of the related Workflows"`
}

// LibraryWorkflow is a Workflow in the Question library.
type LibraryWorkflow struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	SurveyItem string `json:"survey_item"`

	Unit          string   `json:"unit"`
	Options       []Option `json:"options"`
	OptimalMin    *float64 `json:"optimal_min,omitempty" jsonschema:"lowest healthy value, in unit; absent when open-ended"`
	OptimalMax    *float64 `json:"optimal_max,omitempty" jsonschema:"highest healthy value, in unit; absent when open-ended"`
	LowerIsBetter bool     `json:"lower_is_better"`
	TimeLoss      bool     `json:"time_loss" jsonschema:"whether answers count towards weekly time loss"`
}

// LibraryQuestion is an Outcome, Allocation question or CSAT item.
type LibraryQuestion struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	SurveyItem string `json:"survey_item,omitempty"`

	Options []Option `json:"options" jsonschema:"the answers; for an Allocation question, the categories time is split between"`
}

// LibraryDescription is the result of describe_question_library.
type LibraryDescription struct {
	Drivers             []LibraryDriver    `json:"drivers"`
	Workflows           []LibraryWorkflow  `json:"workflows"`
	Outcomes            []LibraryQuestion  `json:"outcomes"`
	AllocationQuestions []LibraryQuestion  `json:"allocation_questions"`
	CSATItems           []LibraryQuestion  `json:"csat_items"`
	DriverScale         Scale              `json:"driver_scale"`
	CSATScale           Scale              `json:"csat_scale"`
	ExperienceIndex     string             `json:"experience_index"`
	OptimalRange        string             `json:"optimal_range"`
	MinimumGroupSize    int                `json:"minimum_group_size"`
	Attributes          []LibraryAttribute `json:"attributes"`
}

// LibraryAttribute is a self-reported Attribute, asked in the survey itself.
type LibraryAttribute struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	SurveyItem   string   `json:"survey_item"`
	SelfReported bool     `json:"self_reported"`
	Options      []Option `json:"options"`
	Definition   string   `json:"definition"`
}

// optionValues says how a question's option values are used.
type optionValues int

const (
	// measured options carry a real quantity, which may be zero (a Workflow
	// answered "Never", an Outcome of "0%").
	measured optionValues = iota
	// rated options are a 1-5 scale; any other value marks the answer that is
	// left out of scoring, such as "I don't know / Not applicable".
	rated
	// unvalued options are labels only, such as Allocation categories.
	unvalued
)

func answerOptions(in []schema.AnswerOption, kind optionValues) []Option {
	out := make([]Option, 0, len(in))
	for _, o := range in {
		option := Option{Label: o.Label}
		if kind == measured || kind == rated && o.Value >= 1 && o.Value <= 5 {
			value := o.Value
			option.Value = &value
		}
		out = append(out, option)
	}
	return out
}

func (t tools) describeLibrary(ctx context.Context, req *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, LibraryDescription, error) {
	if _, err := callerID(req); err != nil {
		return nil, LibraryDescription{}, err
	}
	questions, err := t.Survey.QuestionLibrary(ctx)
	if err != nil {
		return nil, LibraryDescription{}, err
	}
	org, err := t.Survey.OrganizationName(ctx)
	if err != nil {
		return nil, LibraryDescription{}, err
	}
	selected := map[string]bool{}
	drivers, err := t.Survey.Drivers(ctx)
	if err != nil {
		return nil, LibraryDescription{}, err
	}
	for _, d := range drivers {
		selected[d.Key] = d.Selected
	}
	render := func(text string) string { return survey.RenderText(text, org) }
	out := LibraryDescription{
		Drivers: []LibraryDriver{}, Workflows: []LibraryWorkflow{},
		Outcomes: []LibraryQuestion{}, AllocationQuestions: []LibraryQuestion{}, CSATItems: []LibraryQuestion{},
	}
	for _, q := range questions {
		switch q.Kind {
		case "driver":
			out.Drivers = append(out.Drivers, LibraryDriver{
				Key: q.Key, Name: q.Name, SurveyItem: render(q.SurveyItem), VoteLabel: render(q.VoteLabel),
				Selected: selected[q.Key], Options: answerOptions(q.Options, rated),
				Workflows: append([]string{}, q.WorkflowKeys...),
			})
		case "workflow":
			out.Workflows = append(out.Workflows, LibraryWorkflow{
				Key: q.Key, Name: q.Name, SurveyItem: render(q.SurveyItem), Unit: q.Unit,
				Options: answerOptions(q.Options, measured), OptimalMin: q.OptimalMin, OptimalMax: q.OptimalMax,
				LowerIsBetter: q.LowerIsBetter, TimeLoss: q.TimeLoss,
			})
		case "outcome":
			out.Outcomes = append(out.Outcomes, LibraryQuestion{Key: q.Key, Name: q.Name, SurveyItem: render(q.SurveyItem), Options: answerOptions(q.Options, measured)})
		case "allocation":
			out.AllocationQuestions = append(out.AllocationQuestions, LibraryQuestion{
				Key: q.Key, Name: q.Name, SurveyItem: render(q.SurveyItem), Options: answerOptions(q.Options, unvalued),
			})
		case "csat":
			out.CSATItems = append(out.CSATItems, LibraryQuestion{
				Key: q.Key, Name: q.Name, SurveyItem: render(q.SurveyItem), Options: answerOptions(q.Options, rated),
			})
		}
	}
	driverOptions := survey.DriverOptionLabels()
	csatOptions := survey.CSATOptionLabels()
	out.DriverScale = Scale{
		Options:   driverOptions,
		Favorable: driverOptions[3:5],
		Excluded:  driverOptions[5:],
		Definition: "A Driver is a dimension of developer experience, rated on a 5-point frequency scale (values 1-5). " +
			"Its Driver score is the share of applicable ratings that are favorable (value 4 or 5), 0-100. " +
			"An Admin may relabel a Driver's options, so each Driver lists its own; an option with no value is left out of scoring.",
	}
	out.CSATScale = Scale{
		Options:   csatOptions,
		Favorable: csatOptions[3:5],
		Excluded:  csatOptions[5:],
		Definition: "A CSAT item is an internal or third-party tool or practice, rated on a 5-point satisfaction scale (values 1-5) " +
			"and scored as percent favorable (value 4 or 5). Each CSAT item lists its own option labels.",
	}
	out.ExperienceIndex = "The headline number for a Snapshot or group: the unweighted average of its shown Driver scores, 0-100. " +
		"It is opendx's own index and isn't comparable with other vendors' indexes."
	out.OptimalRange = "A Workflow's optimal range (optimal_min to optimal_max, in its unit; a missing end is open) holds the healthy answers. " +
		"A Workflow's % in target is the share of answered Responses inside it."
	out.MinimumGroupSize = scoring.MinimumGroupSize
	attributes, err := t.Survey.SelfReportedAttributes(ctx)
	if err != nil {
		return nil, LibraryDescription{}, err
	}
	out.Attributes = make([]LibraryAttribute, 0, len(attributes))
	for i, a := range attributes {
		attribute := LibraryAttribute{
			Key: strconv.Itoa(i + 1), Name: a.Name, SurveyItem: a.Prompt, SelfReported: true,
			Options: make([]Option, 0, len(a.Options)), Definition: "Answered on the Driver ratings step and used to filter results.",
		}
		for _, answer := range a.Options {
			attribute.Options = append(attribute.Options, Option{Label: answer})
		}
		out.Attributes = append(out.Attributes, attribute)
	}
	return nil, out, nil
}
