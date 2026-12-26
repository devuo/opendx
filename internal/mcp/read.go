package mcp

import (
	"context"
	"errors"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/scoring"
)

// readTools registers the results tools every Person can use. Each one is a
// thin wrapper over the results query service, the same call its web view
// makes, so suppression and Comment visibility are applied exactly as there.
func (t tools) readTools(server *sdk.Server) {
	read := &sdk.ToolAnnotations{ReadOnlyHint: true}
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_overview",
		Title: "Get the Results Summary",
		Description: "Get the headline results of a published Snapshot: the Experience Index, each Outcome with its change and trend, " +
			"Participation and the most voted Drivers. Takes the same Snapshot, comparison and filter as the web app's Summary tab.",
		Annotations: read,
	}, t.overview)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_workflow_results",
		Title: "Get Workflow results",
		Description: "Get every Workflow's average answer, % in target (the share of answers inside the optimal range) and change for a published Snapshot, " +
			"as on the web app's Workflows tab.",
		Annotations: read,
	}, t.workflowResults)
	sdk.AddTool(server, &sdk.Tool{
		Name:        "get_csat_results",
		Title:       "Get CSAT results",
		Description: "Get every CSAT item's percent favorable, change and visible Comment count for a published Snapshot, as on the web app's CSAT tab.",
		Annotations: read,
	}, t.csatResults)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_allocation_results",
		Title: "Get Allocation results",
		Description: "Get each Allocation question's average split of time between its categories for a published Snapshot, the comparison Snapshot's split " +
			"and the split by Team, as on the web app's Allocation tab.",
		Annotations: read,
	}, t.allocationResults)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_heatmap",
		Title: "Get the Heatmap",
		Description: "Get the Heatmap of a published Snapshot: one row per Team (or per value of the Attribute in by) and one column per Driver, Workflow, " +
			"CSAT item or Outcome, as on the web app's Heatmap tab.",
		Annotations: read,
	}, t.heatmap)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_driver_detail",
		Title: "Get a Driver's detail",
		Description: "Get one Driver in a published Snapshot: its score, answer distribution, trend across published Snapshots, " +
			"Team breakdown, Vote ranks, related Workflows and visible Comments, as on the web app's Driver page.",
		Annotations: read,
	}, t.driverDetail)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_workflow_detail",
		Title: "Get a Workflow's detail",
		Description: "Get one Workflow in a published Snapshot: its score, answer distribution, trend across published Snapshots, " +
			"Team breakdown, related Drivers and the visible Comments on them, as on the web app's Workflow page.",
		Annotations: read,
	}, t.workflowDetail)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_csat_detail",
		Title: "Get a CSAT item's detail",
		Description: "Get one CSAT item in a published Snapshot: its score, answer distribution, Team breakdown and visible Comments, " +
			"as on the web app's CSAT item page.",
		Annotations: read,
	}, t.csatDetail)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_comments",
		Title: "Get Comments",
		Description: "Get the Comments you can see in a published Snapshot: Vote Comments on Drivers and Comments on CSAT ratings. " +
			"Comments are named. Limited Comments are only visible to the author's Team and its parent Team.",
		Annotations: read,
	}, t.comments)
	sdk.AddTool(server, &sdk.Tool{
		Name:  "get_attrition",
		Title: "Get Attrition",
		Description: "Get Attrition: the People who left (were deactivated in Slack) by Team over the last 3, 6 or 12 months, " +
			"counted per month or quarter, as on the web app's Attrition view.",
		Annotations: read,
	}, t.attrition)
}

// ResultsInput selects a published Snapshot, a comparison and a filter, like
// the controls on the web app's results tabs.
type ResultsInput struct {
	SnapshotID int    `json:"snapshot_id,omitempty" jsonschema:"a published Snapshot ID from list_snapshots; omit for the latest"`
	CompareTo  int    `json:"compare_to,omitempty" jsonschema:"an older published Snapshot ID to compare with; omit for the one before snapshot_id"`
	Filter     string `json:"filter,omitempty" jsonschema:"a filter value from available_filters to limit results to a Team or Attribute value; omit for everyone"`
}

// Filter is a Team or Attribute value results can be limited to.
type Filter struct {
	Value string `json:"value" jsonschema:"pass as filter"`
	Label string `json:"label"`
	Kind  string `json:"kind" jsonschema:"team or attribute"`
}

// Selected says which Snapshot, comparison and filter results cover.
type Selected struct {
	SnapshotID           int      `json:"snapshot_id"`
	SendDate             string   `json:"send_date"`
	ComparisonSnapshotID *int     `json:"comparison_snapshot_id" jsonschema:"the Snapshot changes are measured against; null when there is no older published Snapshot"`
	Filter               string   `json:"filter,omitempty"`
	MinimumGroupSize     int      `json:"minimum_group_size" jsonschema:"aggregates covering fewer Responses than this are hidden (null)"`
	AvailableFilters     []Filter `json:"available_filters"`
}

func selected(sel results.Selection) Selected {
	out := Selected{
		SnapshotID: sel.SnapshotID, Filter: sel.Filter, MinimumGroupSize: scoring.MinimumGroupSize,
		AvailableFilters: make([]Filter, 0, len(sel.Teams)+len(sel.Attributes)),
	}
	for _, s := range sel.Snapshots {
		if s.ID == sel.SnapshotID {
			out.SendDate = date(s.SendDate)
		}
	}
	if sel.ComparisonID != 0 {
		id := sel.ComparisonID
		out.ComparisonSnapshotID = &id
	}
	for _, f := range sel.Teams {
		out.AvailableFilters = append(out.AvailableFilters, Filter{Value: f.Value, Label: f.Label, Kind: "team"})
	}
	for _, f := range sel.Attributes {
		out.AvailableFilters = append(out.AvailableFilters, Filter{Value: f.Value, Label: f.Label, Kind: "attribute"})
	}
	return out
}

func date(t time.Time) string { return t.Format(time.DateOnly) }

var errNothingPublished = errors.New("no Snapshot has been published yet")

// resultsError turns a results service refusal into a message an assistant
// can act on.
func resultsError(err error) error {
	switch {
	case errors.Is(err, results.ErrNotPublished):
		return errors.New("no published Snapshot has that ID; call list_snapshots for the IDs")
	case errors.Is(err, results.ErrInvalidFilter):
		return errors.New("unknown filter; use a value from available_filters, or omit filter")
	case errors.Is(err, results.ErrInvalidHeatmap):
		return errors.New("unknown Heatmap metric or breakdown; use a metric listed in the tool's input and a by value from breakdowns")
	case errors.Is(err, results.ErrDriverNotFound), errors.Is(err, results.ErrWorkflowNotFound), errors.Is(err, results.ErrCSATItemNotFound):
		return errors.New(err.Error() + "; check the key against the Snapshot's results")
	}
	return err
}

// check refuses negative IDs, which the results service would read as
// "latest".
func (in ResultsInput) check() error {
	if in.SnapshotID < 0 || in.CompareTo < 0 {
		return results.ErrNotPublished
	}
	return nil
}

// Change is the difference from the comparison Snapshot.
type Change struct {
	Delta *float64 `json:"delta" jsonschema:"the change since the comparison Snapshot; null when either value is hidden"`
}

func change(c *results.DriverComparison) *Change {
	if c == nil {
		return nil
	}
	return &Change{Delta: c.Delta}
}

func score(s *results.PublishedScore) (*float64, *int) {
	if s == nil {
		return nil, nil
	}
	value, n := s.Value, s.SampleSize
	return &value, &n
}

// TrendPoint is a value in one published Snapshot.
type TrendPoint struct {
	SnapshotID int      `json:"snapshot_id"`
	SendDate   string   `json:"send_date"`
	Asked      bool     `json:"asked" jsonschema:"whether that Snapshot asked the question"`
	Value      *float64 `json:"value" jsonschema:"null when not asked or hidden by the Minimum group size"`
}

// Outcome is one Outcome's result.
type Outcome struct {
	Name      string       `json:"name"`
	TimeLoss  bool         `json:"time_loss" jsonschema:"true for weekly time loss, scored as the mean weekly percentage of time lost; every other Outcome is percent favorable"`
	Score     *float64     `json:"score" jsonschema:"null when hidden"`
	Responses *int         `json:"responses" jsonschema:"null when hidden"`
	Change    *Change      `json:"change" jsonschema:"null when the comparison Snapshot didn't ask it"`
	Trend     []TrendPoint `json:"trend" jsonschema:"oldest first, ending with this Snapshot"`
}

// ResponseRate is the share of Respondents who responded.
type ResponseRate struct {
	Available   bool `json:"available" jsonschema:"false when the filter depends on an answer, so non-Respondents can't be counted"`
	Hidden      bool `json:"hidden"`
	Responses   int  `json:"responses"`
	Respondents int  `json:"respondents"`
}

// VotedDriver is one of the most voted Drivers.
type VotedDriver struct {
	Name string `json:"name"`
	Rank int    `json:"rank"`
}

// Overview is the result of get_overview.
type Overview struct {
	Selected
	ExperienceIndex *float64      `json:"experience_index" jsonschema:"the unweighted average of the shown Driver scores, 0-100; null when hidden"`
	Outcomes        []Outcome     `json:"outcomes"`
	ResponseRate    ResponseRate  `json:"response_rate"`
	TopVotesHidden  bool          `json:"top_votes_hidden" jsonschema:"true when the Snapshot has fewer Responses than the Minimum group size"`
	TopVotes        []VotedDriver `json:"top_votes" jsonschema:"ranked across the whole Snapshot; the filter doesn't apply"`
}

func (t tools) overview(ctx context.Context, req *sdk.CallToolRequest, in ResultsInput) (*sdk.CallToolResult, Overview, error) {
	id, err := callerID(req)
	if err == nil {
		err = in.check()
	}
	if err != nil {
		return nil, Overview{}, resultsError(err)
	}
	r, err := t.Results.Overview(ctx, id, in.SnapshotID, in.CompareTo, in.Filter)
	if err != nil {
		return nil, Overview{}, resultsError(err)
	}
	if r.SnapshotID == 0 {
		return nil, Overview{}, errNothingPublished
	}
	out := Overview{
		Selected: selected(r.Selection), ExperienceIndex: r.ExperienceIndex, Outcomes: []Outcome{},
		ResponseRate:   ResponseRate{Available: r.ResponseRate.Available, Hidden: r.ResponseRate.Hidden},
		TopVotesHidden: r.TopVotesHidden, TopVotes: []VotedDriver{},
	}
	if r.ResponseRate.Available && !r.ResponseRate.Hidden {
		out.ResponseRate.Responses, out.ResponseRate.Respondents = r.ResponseRate.Responses, r.ResponseRate.Respondents
	}
	for _, o := range r.Outcomes {
		outcome := Outcome{Name: o.Name, TimeLoss: o.TimeLoss, Change: change(o.Comparison), Trend: []TrendPoint{}}
		outcome.Score, outcome.Responses = score(o.Score)
		for _, p := range o.Trend {
			outcome.Trend = append(outcome.Trend, TrendPoint{SnapshotID: p.Snapshot.ID, SendDate: date(p.Snapshot.SendDate), Asked: true, Value: p.Value})
		}
		out.Outcomes = append(out.Outcomes, outcome)
	}
	for _, v := range r.TopVotes {
		out.TopVotes = append(out.TopVotes, VotedDriver{Name: v.Name, Rank: v.Rank})
	}
	return nil, out, nil
}

// WorkflowResult is one Workflow's result in a Snapshot.
type WorkflowResult struct {
	Key           string   `json:"key"`
	Name          string   `json:"name"`
	SurveyItem    string   `json:"survey_item"`
	Unit          string   `json:"unit"`
	OptimalMin    *float64 `json:"optimal_min,omitempty"`
	OptimalMax    *float64 `json:"optimal_max,omitempty"`
	LowerIsBetter bool     `json:"lower_is_better"`
	TimeLoss      bool     `json:"time_loss"`
	Average       *float64 `json:"average" jsonschema:"the average answer, in unit; null when hidden"`
	InTarget      *float64 `json:"in_target" jsonschema:"percent of answers inside the optimal range; null when hidden"`
	Responses     *int     `json:"responses" jsonschema:"null when hidden"`
	AnnualCost    *float64 `json:"annualized_cost_hours,omitempty" jsonschema:"average weekly hours lost x 48, for time loss Workflows"`
	Change        *Change  `json:"change" jsonschema:"change in the average; null when the comparison Snapshot didn't ask it"`
}

func workflowResult(w results.Workflow) WorkflowResult {
	out := WorkflowResult{
		Key: w.Key, Name: w.Name, SurveyItem: w.SurveyItem, Unit: w.Unit, OptimalMin: w.OptimalMin, OptimalMax: w.OptimalMax,
		LowerIsBetter: w.LowerIsBetter, TimeLoss: w.TimeLoss, Change: change(w.Comparison),
	}
	if s := w.Score; s != nil {
		average, inTarget, n := s.Average, s.InTarget, s.SampleSize
		out.Average, out.InTarget, out.Responses, out.AnnualCost = &average, &inTarget, &n, s.AnnualizedCost
	}
	return out
}

// WorkflowResults is the result of get_workflow_results.
type WorkflowResults struct {
	Selected
	Workflows []WorkflowResult `json:"workflows"`
}

func (t tools) workflowResults(ctx context.Context, req *sdk.CallToolRequest, in ResultsInput) (*sdk.CallToolResult, WorkflowResults, error) {
	id, err := callerID(req)
	if err == nil {
		err = in.check()
	}
	if err != nil {
		return nil, WorkflowResults{}, resultsError(err)
	}
	r, err := t.Results.Workflows(ctx, id, in.SnapshotID, in.CompareTo, in.Filter)
	if err != nil {
		return nil, WorkflowResults{}, resultsError(err)
	}
	if r.SnapshotID == 0 {
		return nil, WorkflowResults{}, errNothingPublished
	}
	out := WorkflowResults{Selected: selected(r.Selection), Workflows: []WorkflowResult{}}
	for _, w := range r.Workflows {
		out.Workflows = append(out.Workflows, workflowResult(w))
	}
	return nil, out, nil
}

// CSATResult is one CSAT item's result in a Snapshot.
type CSATResult struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Score        *float64 `json:"score" jsonschema:"percent favorable, 0-100; null when hidden"`
	Responses    *int     `json:"responses" jsonschema:"null when hidden"`
	Change       *Change  `json:"change" jsonschema:"null when the comparison Snapshot didn't ask it"`
	CommentCount int      `json:"comment_count" jsonschema:"the Comments you can see, across the whole Snapshot"`
}

// CSATResults is the result of get_csat_results.
type CSATResults struct {
	Selected
	Items []CSATResult `json:"items"`
}

func (t tools) csatResults(ctx context.Context, req *sdk.CallToolRequest, in ResultsInput) (*sdk.CallToolResult, CSATResults, error) {
	id, err := callerID(req)
	if err == nil {
		err = in.check()
	}
	if err != nil {
		return nil, CSATResults{}, resultsError(err)
	}
	r, err := t.Results.CSAT(ctx, id, in.SnapshotID, in.CompareTo, in.Filter)
	if err != nil {
		return nil, CSATResults{}, resultsError(err)
	}
	if r.SnapshotID == 0 {
		return nil, CSATResults{}, errNothingPublished
	}
	out := CSATResults{Selected: selected(r.Selection), Items: []CSATResult{}}
	for _, item := range r.Items {
		result := CSATResult{Key: item.Key, Name: item.Name, Description: item.Description, Change: change(item.Comparison), CommentCount: item.CommentCount}
		result.Score, result.Responses = score(item.Score)
		out.Items = append(out.Items, result)
	}
	return nil, out, nil
}

// Split is an average split of time between categories.
type Split struct {
	Shares    []float64 `json:"shares" jsonschema:"percent per category, in the order of categories"`
	Responses int       `json:"responses"`
}

func split(s *results.AllocationSplit) *Split {
	if s == nil {
		return nil
	}
	return &Split{Shares: append([]float64{}, s.Shares...), Responses: s.SampleSize}
}

// TeamSplit is a Team's split.
type TeamSplit struct {
	Team string `json:"team"`
	Split
}

// AllocationResult is one Allocation question's result.
type AllocationResult struct {
	Key             string      `json:"key"`
	Name            string      `json:"name"`
	SurveyItem      string      `json:"survey_item"`
	Categories      []string    `json:"categories"`
	Split           *Split      `json:"split" jsonschema:"null when hidden by the Minimum group size"`
	ComparisonAsked bool        `json:"comparison_asked" jsonschema:"whether the comparison Snapshot asked it with the same categories"`
	Comparison      *Split      `json:"comparison" jsonschema:"null when not asked or hidden"`
	Teams           []TeamSplit `json:"teams" jsonschema:"only Teams with enough answers to show"`
}

// AllocationResults is the result of get_allocation_results.
type AllocationResults struct {
	Selected
	Questions []AllocationResult `json:"questions"`
}

func (t tools) allocationResults(ctx context.Context, req *sdk.CallToolRequest, in ResultsInput) (*sdk.CallToolResult, AllocationResults, error) {
	id, err := callerID(req)
	if err == nil {
		err = in.check()
	}
	if err != nil {
		return nil, AllocationResults{}, resultsError(err)
	}
	r, err := t.Results.Allocation(ctx, id, in.SnapshotID, in.CompareTo, in.Filter)
	if err != nil {
		return nil, AllocationResults{}, resultsError(err)
	}
	if r.SnapshotID == 0 {
		return nil, AllocationResults{}, errNothingPublished
	}
	out := AllocationResults{Selected: selected(r.Selection), Questions: []AllocationResult{}}
	for _, q := range r.Questions {
		result := AllocationResult{
			Key: q.Key, Name: q.Name, SurveyItem: q.SurveyItem, Categories: append([]string{}, q.Categories...),
			Split: split(q.Split), ComparisonAsked: q.ComparisonAsked, Comparison: split(q.Comparison), Teams: []TeamSplit{},
		}
		for _, team := range q.Teams {
			result.Teams = append(result.Teams, TeamSplit{Team: team.Team, Split: *split(&team.AllocationSplit)})
		}
		out.Questions = append(out.Questions, result)
	}
	return nil, out, nil
}

// HeatmapInput selects a Heatmap.
type HeatmapInput struct {
	SnapshotID int    `json:"snapshot_id,omitempty" jsonschema:"a published Snapshot ID from list_snapshots; omit for the latest"`
	CompareTo  int    `json:"compare_to,omitempty" jsonschema:"an older published Snapshot ID to compare with; omit for the one before snapshot_id"`
	Metric     string `json:"metric,omitempty" jsonschema:"drivers (default), votes, workflow-target, workflow-average, csat or outcomes"`
	By         string `json:"by,omitempty" jsonschema:"a breakdown value from breakdowns to list an Attribute's values as rows; omit for the Team tree"`
}

// HeatmapColumn is a question in the Heatmap.
type HeatmapColumn struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Unit       string   `json:"unit,omitempty"`
	OptimalMin *float64 `json:"optimal_min,omitempty"`
	OptimalMax *float64 `json:"optimal_max,omitempty"`
}

// HeatmapCell is a row's value for one column.
type HeatmapCell struct {
	Column string   `json:"column"`
	Value  *float64 `json:"value" jsonschema:"null when hidden; for votes, the Vote rank, where 0 is unranked"`
	Change *Change  `json:"change" jsonschema:"null when the comparison Snapshot didn't ask it"`
}

// HeatmapRow is the organization, a Team or an Attribute value.
type HeatmapRow struct {
	Key             string        `json:"key"`
	Name            string        `json:"name"`
	TeamID          int           `json:"team_id,omitempty"`
	ParentTeamID    int           `json:"parent_team_id,omitempty"`
	Depth           int           `json:"depth"`
	Responses       *int          `json:"responses" jsonschema:"null when hidden"`
	ExperienceIndex *float64      `json:"experience_index" jsonschema:"null when hidden"`
	Cells           []HeatmapCell `json:"cells"`
}

// Heatmap is the result of get_heatmap.
type Heatmap struct {
	Selected
	Metric     string          `json:"metric"`
	By         string          `json:"by,omitempty"`
	Breakdowns []Filter        `json:"breakdowns" jsonschema:"values for by"`
	Columns    []HeatmapColumn `json:"columns"`
	Rows       []HeatmapRow    `json:"rows"`
}

func (t tools) heatmap(ctx context.Context, req *sdk.CallToolRequest, in HeatmapInput) (*sdk.CallToolResult, Heatmap, error) {
	id, err := callerID(req)
	if err == nil {
		err = ResultsInput{SnapshotID: in.SnapshotID, CompareTo: in.CompareTo}.check()
	}
	if err != nil {
		return nil, Heatmap{}, resultsError(err)
	}
	metric := results.HeatmapMetric(in.Metric)
	if metric == "" {
		metric = results.HeatmapDrivers
	}
	r, err := t.Results.Heatmap(ctx, id, in.SnapshotID, in.CompareTo, metric, in.By)
	if err != nil {
		return nil, Heatmap{}, resultsError(err)
	}
	if r.SnapshotID == 0 {
		return nil, Heatmap{}, errNothingPublished
	}
	out := Heatmap{
		Selected: selected(r.Selection), Metric: string(r.Metric), By: r.By,
		Breakdowns: []Filter{}, Columns: []HeatmapColumn{}, Rows: []HeatmapRow{},
	}
	for _, b := range r.Breakdowns {
		out.Breakdowns = append(out.Breakdowns, Filter{Value: b.Value, Label: b.Label, Kind: "attribute"})
	}
	for _, c := range r.Columns {
		out.Columns = append(out.Columns, HeatmapColumn{Key: c.Key, Name: c.Name, Unit: c.Unit, OptimalMin: c.OptimalMin, OptimalMax: c.OptimalMax})
	}
	for _, row := range r.Rows {
		result := HeatmapRow{
			Key: row.Key, Name: row.Name, TeamID: row.ID, ParentTeamID: row.ParentID, Depth: row.Depth,
			Responses: row.Responses, ExperienceIndex: row.ExperienceIndex, Cells: make([]HeatmapCell, 0, len(row.Cells)),
		}
		for i, cell := range row.Cells {
			result.Cells = append(result.Cells, HeatmapCell{Column: r.Columns[i].Key, Value: cell.Value, Change: change(cell.Comparison)})
		}
		out.Rows = append(out.Rows, result)
	}
	return nil, out, nil
}

// DetailInput selects one question in a published Snapshot.
type DetailInput struct {
	SnapshotID int    `json:"snapshot_id,omitempty" jsonschema:"a published Snapshot ID from list_snapshots; omit for the latest"`
	Key        string `json:"key" jsonschema:"the question's key, from the Snapshot's results"`
}

// snapshotID resolves an omitted Snapshot to the latest published one.
func (t tools) snapshotID(ctx context.Context, callerID, snapshotID int) (int, error) {
	if snapshotID < 0 {
		return 0, results.ErrNotPublished
	}
	if snapshotID != 0 {
		return snapshotID, nil
	}
	snapshots, err := t.Results.Snapshots(ctx, callerID)
	if err != nil {
		return 0, err
	}
	if len(snapshots) == 0 {
		return 0, errNothingPublished
	}
	return snapshots[0].ID, nil
}

// Distribution splits ratings into Bad (1-2), So-so (3) and Good (4-5).
type Distribution struct {
	Bad     float64 `json:"bad" jsonschema:"percent"`
	SoSo    float64 `json:"so_so" jsonschema:"percent"`
	Good    float64 `json:"good" jsonschema:"percent"`
	Average float64 `json:"average" jsonschema:"the average rating, 1-5"`
}

func distribution(d *results.Distribution) *Distribution {
	if d == nil {
		return nil
	}
	return &Distribution{Bad: d.Bad, SoSo: d.SoSo, Good: d.Good, Average: d.Average}
}

// TeamBreakdown is a Team's score, covering its sub-Teams.
type TeamBreakdown struct {
	Team      string   `json:"team"`
	Depth     int      `json:"depth"`
	Score     *float64 `json:"score" jsonschema:"null when hidden"`
	Responses *int     `json:"responses" jsonschema:"null when hidden"`
	Change    *Change  `json:"change" jsonschema:"null when the Team wasn't in the baseline Snapshot"`
	Votes     *int     `json:"votes,omitempty" jsonschema:"Votes whose Comments you can see; absent when showing it could single out Voters"`
}

func breakdowns(rows []results.TeamBreakdown) []TeamBreakdown {
	out := make([]TeamBreakdown, 0, len(rows))
	for _, row := range rows {
		b := TeamBreakdown{Team: row.Name, Depth: row.Depth, Change: change(row.Comparison), Votes: row.Votes}
		b.Score, b.Responses = score(row.Score)
		out = append(out, b)
	}
	return out
}

// Comment is a named Comment.
type Comment struct {
	Key      string `json:"key" jsonschema:"the Driver or CSAT item key"`
	Question string `json:"question" jsonschema:"the Driver or CSAT item it is on"`
	Kind     string `json:"kind,omitempty" jsonschema:"driver (a Vote Comment) or csat"`
	Author   string `json:"author"`
	Text     string `json:"text"`
}

func comments(in []results.Comment, kind string) []Comment {
	out := make([]Comment, 0, len(in))
	for _, c := range in {
		out = append(out, Comment{Key: c.Key, Question: c.Question, Kind: kind, Author: c.Author, Text: c.Text})
	}
	return out
}

// RankedDriver is a Driver's Vote rank in each Snapshot of vote_snapshots.
type RankedDriver struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Ranks []int  `json:"ranks" jsonschema:"one per vote_snapshots entry; 0 means unranked or not asked"`
}

// RelatedQuestion is a related Driver or Workflow.
type RelatedQuestion struct {
	Key   string   `json:"key"`
	Name  string   `json:"name"`
	Score *float64 `json:"score,omitempty" jsonschema:"the Driver score, or the Workflow's average"`
}

// DriverTrendPoint includes the rating distribution for a published Snapshot.
type DriverTrendPoint struct {
	TrendPoint
	Distribution *Distribution `json:"distribution" jsonschema:"null when not asked or hidden"`
}

// RelatedWorkflow is a Workflow linked to a Driver in a published Snapshot.
type RelatedWorkflow struct {
	RelatedQuestion
	Unit       string   `json:"unit"`
	OptimalMin *float64 `json:"optimal_min,omitempty"`
	OptimalMax *float64 `json:"optimal_max,omitempty"`
	InTarget   *float64 `json:"in_target" jsonschema:"percent of answers inside the optimal range; null when hidden"`
}

// DriverDetail is the result of get_driver_detail.
type DriverDetail struct {
	SnapshotID          int                `json:"snapshot_id"`
	SendDate            string             `json:"send_date"`
	Key                 string             `json:"key"`
	Name                string             `json:"name"`
	SurveyItem          string             `json:"survey_item"`
	Score               *float64           `json:"score" jsonschema:"percent favorable; null when hidden"`
	Responses           *int               `json:"responses" jsonschema:"null when hidden"`
	Distribution        *Distribution      `json:"distribution" jsonschema:"null when hidden"`
	Trend               []DriverTrendPoint `json:"trend" jsonschema:"rating history per published Snapshot up to this one, oldest first; value is the percent Good"`
	BreakdownBaselineID *int               `json:"breakdown_baseline_snapshot_id" jsonschema:"the older Snapshot Team changes compare against"`
	Teams               []TeamBreakdown    `json:"teams"`
	VoteSnapshots       []Snapshot         `json:"vote_snapshots"`
	VoteRanks           []RankedDriver     `json:"vote_ranks"`
	RelatedWorkflows    []RelatedWorkflow  `json:"related_workflows"`
	Comments            []Comment          `json:"comments"`
	MinimumGroupSize    int                `json:"minimum_group_size"`
}

func (t tools) driverDetail(ctx context.Context, req *sdk.CallToolRequest, in DetailInput) (*sdk.CallToolResult, DriverDetail, error) {
	id, err := callerID(req)
	if err != nil {
		return nil, DriverDetail{}, err
	}
	snapshotID, err := t.snapshotID(ctx, id, in.SnapshotID)
	if err != nil {
		return nil, DriverDetail{}, resultsError(err)
	}
	d, err := t.Results.Driver(ctx, id, snapshotID, in.Key)
	if err != nil {
		return nil, DriverDetail{}, resultsError(err)
	}
	out := DriverDetail{
		SnapshotID: d.Snapshot.ID, SendDate: date(d.Snapshot.SendDate), Key: d.Key, Name: d.Name, SurveyItem: d.SurveyItem,
		Distribution: distribution(d.Distribution), Trend: []DriverTrendPoint{}, Teams: breakdowns(d.Breakdowns),
		VoteSnapshots: snapshotList(d.VoteSnapshots), VoteRanks: []RankedDriver{}, RelatedWorkflows: []RelatedWorkflow{},
		Comments: comments(d.Comments, "driver"), MinimumGroupSize: scoring.MinimumGroupSize,
	}
	out.Score, out.Responses = score(d.Score)
	if d.BreakdownBaseline != nil {
		baseline := d.BreakdownBaseline.ID
		out.BreakdownBaselineID = &baseline
	}
	for _, p := range d.Trend {
		point := TrendPoint{SnapshotID: p.Snapshot.ID, SendDate: date(p.Snapshot.SendDate), Asked: p.Asked}
		if p.Distribution != nil {
			good := p.Distribution.Good
			point.Value = &good
		}
		out.Trend = append(out.Trend, DriverTrendPoint{TrendPoint: point, Distribution: distribution(p.Distribution)})
	}
	for _, r := range d.VoteRanks {
		out.VoteRanks = append(out.VoteRanks, RankedDriver{Key: r.Key, Name: r.Name, Ranks: append([]int{}, r.Ranks...)})
	}
	for _, w := range d.RelatedWorkflows {
		related := RelatedWorkflow{
			RelatedQuestion: RelatedQuestion{Key: w.Key, Name: w.Name},
			Unit:            w.Unit, OptimalMin: w.OptimalMin, OptimalMax: w.OptimalMax,
		}
		if w.Score != nil {
			average, inTarget := w.Score.Average, w.Score.InTarget
			related.Score, related.InTarget = &average, &inTarget
		}
		out.RelatedWorkflows = append(out.RelatedWorkflows, related)
	}
	return nil, out, nil
}

func snapshotList(in []results.Snapshot) []Snapshot {
	out := make([]Snapshot, 0, len(in))
	for _, s := range in {
		out = append(out, Snapshot{ID: s.ID, SendDate: date(s.SendDate)})
	}
	return out
}

// OptionShare is the percentage of answers that chose an option.
type OptionShare struct {
	Label   string  `json:"label"`
	Percent float64 `json:"percent"`
}

// WorkflowBreakdown is a Team's Workflow result, covering its sub-Teams.
type WorkflowBreakdown struct {
	Team      string   `json:"team"`
	Depth     int      `json:"depth"`
	Average   *float64 `json:"average" jsonschema:"null when hidden"`
	InTarget  *float64 `json:"in_target" jsonschema:"null when hidden"`
	Responses *int     `json:"responses" jsonschema:"null when hidden"`
}

// WorkflowDetail is the result of get_workflow_detail.
type WorkflowDetail struct {
	SnapshotID int    `json:"snapshot_id"`
	SendDate   string `json:"send_date"`
	WorkflowResult
	Distribution     []OptionShare       `json:"distribution" jsonschema:"null when hidden"`
	Trend            []TrendPoint        `json:"trend" jsonschema:"the average per published Snapshot up to this one, oldest first"`
	Teams            []WorkflowBreakdown `json:"teams"`
	RelatedDrivers   []RelatedQuestion   `json:"related_drivers"`
	Comments         []Comment           `json:"comments" jsonschema:"visible Vote Comments on the related Drivers"`
	MinimumGroupSize int                 `json:"minimum_group_size"`
}

func (t tools) workflowDetail(ctx context.Context, req *sdk.CallToolRequest, in DetailInput) (*sdk.CallToolResult, WorkflowDetail, error) {
	id, err := callerID(req)
	if err != nil {
		return nil, WorkflowDetail{}, err
	}
	snapshotID, err := t.snapshotID(ctx, id, in.SnapshotID)
	if err != nil {
		return nil, WorkflowDetail{}, resultsError(err)
	}
	d, err := t.Results.Workflow(ctx, id, snapshotID, in.Key)
	if err != nil {
		return nil, WorkflowDetail{}, resultsError(err)
	}
	out := WorkflowDetail{
		SnapshotID: d.Snapshot.ID, SendDate: date(d.Snapshot.SendDate), WorkflowResult: workflowResult(d.Workflow),
		Trend: []TrendPoint{}, Teams: []WorkflowBreakdown{}, RelatedDrivers: []RelatedQuestion{},
		Comments: comments(d.Comments, "driver"), MinimumGroupSize: scoring.MinimumGroupSize,
	}
	if d.Distribution != nil {
		out.Distribution = make([]OptionShare, 0, len(d.Distribution))
		for _, o := range d.Distribution {
			out.Distribution = append(out.Distribution, OptionShare{Label: o.Label, Percent: o.Percent})
		}
	}
	for _, p := range d.Trend {
		out.Trend = append(out.Trend, TrendPoint{SnapshotID: p.Snapshot.ID, SendDate: date(p.Snapshot.SendDate), Asked: p.Asked, Value: p.Average})
	}
	for _, b := range d.Breakdowns {
		row := WorkflowBreakdown{Team: b.Name, Depth: b.Depth}
		if s := b.Score; s != nil {
			average, inTarget, n := s.Average, s.InTarget, s.SampleSize
			row.Average, row.InTarget, row.Responses = &average, &inTarget, &n
		}
		out.Teams = append(out.Teams, row)
	}
	for _, r := range d.RelatedDrivers {
		related := RelatedQuestion{Key: r.Key, Name: r.Name}
		related.Score, _ = score(r.Score)
		out.RelatedDrivers = append(out.RelatedDrivers, related)
	}
	return nil, out, nil
}

// CSATDetail is the result of get_csat_detail.
type CSATDetail struct {
	SnapshotID          int             `json:"snapshot_id"`
	SendDate            string          `json:"send_date"`
	Key                 string          `json:"key"`
	Name                string          `json:"name"`
	Description         string          `json:"description,omitempty"`
	Score               *float64        `json:"score" jsonschema:"percent favorable; null when hidden"`
	Responses           *int            `json:"responses" jsonschema:"null when hidden"`
	Distribution        *Distribution   `json:"distribution" jsonschema:"null when hidden"`
	NotApplicable       *float64        `json:"not_applicable" jsonschema:"percent of covering Responses that answered Not applicable; null when hidden"`
	BreakdownBaselineID *int            `json:"breakdown_baseline_snapshot_id"`
	Teams               []TeamBreakdown `json:"teams"`
	Comments            []Comment       `json:"comments"`
	MinimumGroupSize    int             `json:"minimum_group_size"`
}

func (t tools) csatDetail(ctx context.Context, req *sdk.CallToolRequest, in DetailInput) (*sdk.CallToolResult, CSATDetail, error) {
	id, err := callerID(req)
	if err != nil {
		return nil, CSATDetail{}, err
	}
	snapshotID, err := t.snapshotID(ctx, id, in.SnapshotID)
	if err != nil {
		return nil, CSATDetail{}, resultsError(err)
	}
	d, err := t.Results.CSATItem(ctx, id, snapshotID, in.Key)
	if err != nil {
		return nil, CSATDetail{}, resultsError(err)
	}
	out := CSATDetail{
		SnapshotID: d.Snapshot.ID, SendDate: date(d.Snapshot.SendDate), Key: d.Key, Name: d.Name, Description: d.Description,
		Distribution: distribution(d.Distribution), NotApplicable: d.NotApplicable, Teams: breakdowns(d.Breakdowns),
		Comments: comments(d.Comments, "csat"), MinimumGroupSize: scoring.MinimumGroupSize,
	}
	out.Score, out.Responses = score(d.Score)
	if d.BreakdownBaseline != nil {
		baseline := d.BreakdownBaseline.ID
		out.BreakdownBaselineID = &baseline
	}
	return nil, out, nil
}

// CommentsInput selects the Comments of a published Snapshot.
type CommentsInput struct {
	SnapshotID int    `json:"snapshot_id,omitempty" jsonschema:"a published Snapshot ID from list_snapshots; omit for the latest"`
	Key        string `json:"key,omitempty" jsonschema:"a Driver or CSAT item key to get only its Comments; omit for all"`
}

// Comments is the result of get_comments.
type Comments struct {
	SnapshotID int       `json:"snapshot_id"`
	SendDate   string    `json:"send_date"`
	Comments   []Comment `json:"comments"`
}

func (t tools) comments(ctx context.Context, req *sdk.CallToolRequest, in CommentsInput) (*sdk.CallToolResult, Comments, error) {
	id, err := callerID(req)
	if err != nil {
		return nil, Comments{}, err
	}
	snapshotID, err := t.snapshotID(ctx, id, in.SnapshotID)
	if err != nil {
		return nil, Comments{}, resultsError(err)
	}
	// Comments cover the whole Snapshot, so no filter applies, exactly as
	// on the web app.
	drivers, err := t.Results.Drivers(ctx, id, snapshotID, 0, "")
	if err != nil {
		return nil, Comments{}, resultsError(err)
	}
	out := Comments{SnapshotID: drivers.SnapshotID, Comments: []Comment{}}
	out.SendDate = selected(drivers.Selection).SendDate
	for _, c := range drivers.Comments {
		if in.Key == "" || c.Key == in.Key {
			out.Comments = append(out.Comments, Comment{Key: c.Key, Question: c.Question, Kind: "driver", Author: c.Author, Text: c.Text})
		}
	}
	csat, err := t.Results.CSAT(ctx, id, snapshotID, 0, "")
	if err != nil {
		return nil, Comments{}, resultsError(err)
	}
	for _, item := range csat.Items {
		if item.CommentCount == 0 || in.Key != "" && item.Key != in.Key {
			continue
		}
		detail, err := t.Results.CSATItem(ctx, id, snapshotID, item.Key)
		if err != nil {
			return nil, Comments{}, resultsError(err)
		}
		out.Comments = append(out.Comments, comments(detail.Comments, "csat")...)
	}
	return nil, out, nil
}

// AttritionInput selects the Attrition window.
type AttritionInput struct {
	Months   int    `json:"months,omitempty" jsonschema:"3 (default), 6 or 12"`
	Grouping string `json:"grouping,omitempty" jsonschema:"monthly (default) or quarterly"`
}

// TeamAttrition is a Team's departures per period.
type TeamAttrition struct {
	Team   string `json:"team"`
	Counts []int  `json:"counts" jsonschema:"one per period"`
}

// Attrition is the result of get_attrition.
type Attrition struct {
	Months   int             `json:"months"`
	Grouping string          `json:"grouping"`
	Periods  []string        `json:"periods"`
	Teams    []TeamAttrition `json:"teams"`
}

func (t tools) attrition(ctx context.Context, req *sdk.CallToolRequest, in AttritionInput) (*sdk.CallToolResult, Attrition, error) {
	if _, err := t.caller(ctx, req); err != nil {
		return nil, Attrition{}, err
	}
	if in.Months == 0 {
		in.Months = 3
	}
	if in.Months != 3 && in.Months != 6 && in.Months != 12 {
		return nil, Attrition{}, errors.New("months must be 3, 6 or 12")
	}
	switch in.Grouping {
	case "":
		in.Grouping = "monthly"
	case "monthly", "quarterly":
	default:
		return nil, Attrition{}, errors.New("grouping must be monthly or quarterly")
	}
	r, err := t.People.Attrition(ctx, in.Months, in.Grouping == "quarterly")
	if err != nil {
		return nil, Attrition{}, err
	}
	out := Attrition{Months: in.Months, Grouping: in.Grouping, Periods: append([]string{}, r.Periods...), Teams: []TeamAttrition{}}
	for _, team := range r.Teams {
		out.Teams = append(out.Teams, TeamAttrition{Team: team.Name, Counts: append([]int{}, team.Counts...)})
	}
	return nil, out, nil
}
