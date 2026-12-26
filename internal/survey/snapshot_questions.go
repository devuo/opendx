package survey

import (
	"context"
	"strconv"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/allocationquestion"
	"github.com/devuo/opendx/internal/ent/csatitem"
	"github.com/devuo/opendx/internal/ent/driverquestion"
	"github.com/devuo/opendx/internal/ent/outcome"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/workflow"
)

func driverOptions() []schema.AnswerOption {
	return []schema.AnswerOption{
		{Label: "Never", Value: 1}, {Label: "Rarely", Value: 2}, {Label: "Sometimes", Value: 3},
		{Label: "Very often", Value: 4}, {Label: "Always", Value: 5}, {Label: "I don't know / Not applicable"},
	}
}

func csatOptions() []schema.AnswerOption {
	return []schema.AnswerOption{
		{Label: "Very dissatisfied", Value: 1}, {Label: "Dissatisfied", Value: 2}, {Label: "Neither satisfied nor dissatisfied", Value: 3},
		{Label: "Satisfied", Value: 4}, {Label: "Very satisfied", Value: 5}, {Label: "Not applicable"},
	}
}

func labels(options []schema.AnswerOption) []string {
	var out []string
	for _, option := range options {
		out = append(out, option.Label)
	}
	return out
}

// CSATOptionLabels are the labels of the CSAT satisfaction scale, from least
// to most satisfied, then the answer that is left out of scoring.
func CSATOptionLabels() []string { return labels(csatOptions()) }

// DriverOptionLabels are the labels of the Driver frequency scale, from Never
// to Always, then the answer that is left out of scoring.
func DriverOptionLabels() []string { return labels(driverOptions()) }

// SnapshotQuestions copies the Question library configuration for a Snapshot.
func SnapshotQuestions(ctx context.Context, c *ent.Client) ([]schema.SnapshotQuestion, error) {
	set, err := settings(ctx, c)
	if err != nil {
		return nil, err
	}
	render := func(text string) string { return RenderText(text, set.OrganizationName) }
	definitions, err := questionDefinitions(ctx, c, true)
	if err != nil {
		return nil, err
	}
	var questions []schema.SnapshotQuestion
	for i, attribute := range set.SelfReportedAttributes {
		q := schema.SnapshotQuestion{
			Kind: "attribute", Key: strconv.Itoa(i + 1), Name: attribute.Name,
			SurveyItem: attribute.Prompt,
		}
		for j, label := range attribute.Options {
			q.Options = append(q.Options, schema.AnswerOption{Label: label, Value: float64(j + 1)})
		}
		questions = append(questions, q)
	}
	questions = append(questions, definitions...)
	for i := range questions {
		if questions[i].Audience != nil {
			audience, err := expandAudienceTeams(ctx, c, *questions[i].Audience)
			if err != nil {
				return nil, err
			}
			questions[i].Audience = &audience
		}
		questions[i].SurveyItem = render(questions[i].SurveyItem)
		questions[i].VoteLabel = render(questions[i].VoteLabel)
	}
	return questions, nil
}

// questionDefinitions reads active definitions, keeping the original library text.
func questionDefinitions(ctx context.Context, c *ent.Client, selectedOnly bool) ([]schema.SnapshotQuestion, error) {
	var questions []schema.SnapshotQuestion
	driverQuery := c.DriverQuestion.Query().Where(driverquestion.Archived(false))
	if selectedOnly {
		driverQuery.Where(driverquestion.Selected(true))
	}
	drivers, err := driverQuery.
		WithWorkflows(func(q *ent.WorkflowQuery) {
			q.Where(workflow.Archived(false)).Order(ent.Asc(workflow.FieldPosition, workflow.FieldID))
			if selectedOnly {
				q.Where(workflow.Selected(true))
			}
		}).
		Order(ent.Asc(driverquestion.FieldPosition, driverquestion.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range drivers {
		q := schema.SnapshotQuestion{
			Kind: "driver", Key: d.Key, Name: d.Name, SurveyItem: d.SurveyItem,
			VoteLabel: d.VoteLabel, Options: driverAnswerOptions(d.Options),
		}
		for _, related := range d.Edges.Workflows {
			q.WorkflowKeys = append(q.WorkflowKeys, related.Key)
		}
		questions = append(questions, q)
	}
	workflowQuery := c.Workflow.Query().Where(workflow.Archived(false))
	if selectedOnly {
		workflowQuery.Where(workflow.Selected(true))
	}
	workflows, err := workflowQuery.Order(ent.Asc(workflow.FieldPosition, workflow.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range workflows {
		questions = append(questions, schema.SnapshotQuestion{
			Kind: "workflow", Key: w.Key, Name: w.Name, SurveyItem: w.SurveyItem,
			Options: w.Options, Unit: w.Unit,
			OptimalMin: w.OptimalMin, OptimalMax: w.OptimalMax, LowerIsBetter: w.LowerIsBetter, TimeLoss: w.TimeLoss,
		})
	}
	outcomes, err := c.Outcome.Query().Where(outcome.Archived(false)).Order(ent.Asc(outcome.FieldPosition, outcome.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range outcomes {
		questions = append(questions, schema.SnapshotQuestion{
			Kind: "outcome", Key: o.Key, Name: o.Name, SurveyItem: o.SurveyItem, Options: o.Options,
		})
	}
	allocations, err := c.AllocationQuestion.Query().Where(allocationquestion.Archived(false)).Order(ent.Asc(allocationquestion.FieldPosition, allocationquestion.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range allocations {
		q := schema.SnapshotQuestion{
			Kind: "allocation", Key: a.Key, Name: a.Name, SurveyItem: a.SurveyItem,
		}
		for _, category := range a.Categories {
			q.Options = append(q.Options, schema.AnswerOption{Label: category})
		}
		questions = append(questions, q)
	}
	csatQuery := c.CSATItem.Query().Where(csatitem.Archived(false))
	if selectedOnly {
		csatQuery.Where(csatitem.Selected(true))
	}
	items, err := csatQuery.Order(ent.Asc(csatitem.FieldPosition, csatitem.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		q := schema.SnapshotQuestion{
			Kind: "csat", Key: item.Key, Name: item.Name, SurveyItem: item.Description,
			Options: csatAnswerOptions(item.Options),
		}
		if !item.Audience.Everyone() {
			audience := item.Audience
			q.Audience = &audience
		}
		questions = append(questions, q)
	}
	return questions, nil
}

func driverAnswerOptions(options []schema.AnswerOption) []schema.AnswerOption {
	if len(options) == 0 {
		return driverOptions()
	}
	return options
}

func csatAnswerOptions(options []schema.AnswerOption) []schema.AnswerOption {
	if len(options) == 0 {
		return csatOptions()
	}
	return options
}
