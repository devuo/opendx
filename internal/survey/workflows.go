package survey

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/driverquestion"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/workflow"
)

// TimeLossUnit is the only unit a Workflow that supports time loss can use,
// since its annualized cost is weekly hours × 48.
const TimeLossUnit = "hours/week"

var (
	ErrWorkflowUnit     = errors.New("Enter the unit the answers are measured in.")
	ErrWorkflowRange    = errors.New("Enter an Optimal range: a minimum, a maximum or both, with the minimum no higher than the maximum.")
	ErrWorkflowTimeLoss = errors.New("Only Workflows measured in " + TimeLossUnit + " can support time loss.")
	ErrWorkflowDrivers  = errors.New("Choose related Drivers from the Question library.")
	ErrWorkflowValues   = errors.New("Give each answer option a different representative number.")
	ErrWorkflowUnitUsed = errors.New("This Workflow is already in a Snapshot, so its unit can't change. Archive it and add a new Workflow.")
)

// distinctValues checks that options can be told apart by the number a
// Response stores.
func distinctValues(options []schema.AnswerOption) error {
	seen := map[float64]bool{}
	for _, o := range options {
		if seen[o.Value] {
			return ErrWorkflowValues
		}
		seen[o.Value] = true
	}
	return nil
}

// Workflow is a Workflow in the library, with its text rendered for this
// organization.
type Workflow struct {
	Key           string
	Name          string
	SurveyItem    string
	Unit          string
	Options       []schema.AnswerOption
	OptimalMin    *float64
	OptimalMax    *float64
	LowerIsBetter bool
	TimeLoss      bool
	Selected      bool
	// Drivers are the names of related Drivers.
	Drivers []string
}

// Workflows returns every Workflow in the library in library order, with the
// {company} placeholder filled.
func (s *Service) Workflows(ctx context.Context) ([]Workflow, error) {
	org, err := s.OrganizationName(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.Client(ctx, s.ent).Workflow.Query().Where(workflow.Archived(false)).
		WithDrivers(func(q *ent.DriverQuestionQuery) {
			q.Where(driverquestion.Archived(false)).Order(ent.Asc(driverquestion.FieldPosition, driverquestion.FieldID))
		}).
		Order(ent.Asc(workflow.FieldPosition, workflow.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Workflow, len(rows))
	for i, r := range rows {
		w := Workflow{
			Key: r.Key, Name: r.Name, SurveyItem: RenderText(r.SurveyItem, org), Unit: r.Unit,
			Options: r.Options, OptimalMin: r.OptimalMin, OptimalMax: r.OptimalMax,
			LowerIsBetter: r.LowerIsBetter, TimeLoss: r.TimeLoss, Selected: r.Selected,
		}
		for _, d := range r.Edges.Drivers {
			w.Drivers = append(w.Drivers, d.Name)
		}
		out[i] = w
	}
	return out, nil
}

// UnknownWorkflowError is returned when a selection names a Workflow that
// isn't in the library.
type UnknownWorkflowError struct{ Key string }

func (e *UnknownWorkflowError) Error() string { return fmt.Sprintf("no Workflow with key %q", e.Key) }

// SelectWorkflows makes keys the Workflows in the next Snapshot, replacing
// the previous selection.
func (s *Service) SelectWorkflows(ctx context.Context, keys []string) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		c := tx.Client()
		known, err := c.Workflow.Query().Where(workflow.Archived(false), workflow.KeyIn(keys...)).Select(workflow.FieldKey).Strings(ctx)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if !slices.Contains(known, k) {
				return &UnknownWorkflowError{Key: k}
			}
		}
		if err := c.Workflow.Update().Where(workflow.KeyNotIn(keys...)).SetSelected(false).Exec(ctx); err != nil {
			return err
		}
		return c.Workflow.Update().Where(workflow.KeyIn(keys...)).SetSelected(true).Exec(ctx)
	})
}

// DriverChoice is a Driver that a Workflow can be related to.
type DriverChoice struct {
	Key, Name string
}

// WorkflowFields are the fields of a Workflow beyond its name, survey item
// and options.
type WorkflowFields struct {
	Unit                   string
	OptimalMin, OptimalMax *float64
	LowerIsBetter          bool
	TimeLoss               bool
	// Drivers are the keys of related Drivers.
	Drivers []string
}

func (f *WorkflowFields) validate() error {
	f.Unit = strings.TrimSpace(f.Unit)
	finite := func(v *float64) bool { return v == nil || !(math.IsNaN(*v) || math.IsInf(*v, 0)) }
	switch {
	case f.Unit == "":
		return ErrWorkflowUnit
	case f.OptimalMin == nil && f.OptimalMax == nil, !finite(f.OptimalMin), !finite(f.OptimalMax),
		f.OptimalMin != nil && f.OptimalMax != nil && *f.OptimalMin > *f.OptimalMax:
		return ErrWorkflowRange
	case f.TimeLoss && f.Unit != TimeLossUnit:
		return ErrWorkflowTimeLoss
	}
	return nil
}

// relatedDriverIDs resolves Driver keys, refusing archived or unknown ones.
func relatedDriverIDs(ctx context.Context, c *ent.Client, keys []string) ([]int, error) {
	slices.Sort(keys)
	keys = slices.Compact(keys)
	ids, err := c.DriverQuestion.Query().Where(driverquestion.Archived(false), driverquestion.KeyIn(keys...)).IDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) != len(keys) {
		return nil, ErrWorkflowDrivers
	}
	return ids, nil
}

// driverChoices lists the active Drivers in library order.
func driverChoices(ctx context.Context, c *ent.Client) ([]DriverChoice, error) {
	rows, err := c.DriverQuestion.Query().Where(driverquestion.Archived(false)).
		Order(ent.Asc(driverquestion.FieldPosition, driverquestion.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DriverChoice, len(rows))
	for i, r := range rows {
		out[i] = DriverChoice{Key: r.Key, Name: r.Name}
	}
	return out, nil
}

// NewWorkflowEditor returns the editor for a custom Workflow.
func (s *Service) NewWorkflowEditor(ctx context.Context) (QuestionEditor, error) {
	choices, err := driverChoices(ctx, s.ent)
	if err != nil {
		return QuestionEditor{}, err
	}
	return QuestionEditor{
		Question: schema.SnapshotQuestion{Kind: "workflow", Options: []schema.AnswerOption{{}, {}}},
		Drivers:  choices,
	}, nil
}

// CreateWorkflow adds a custom Workflow to the library and selects it for the
// next Snapshot.
func (s *Service) CreateWorkflow(ctx context.Context, edit QuestionEdit) error {
	edit.Name, edit.SurveyItem = strings.TrimSpace(edit.Name), strings.TrimSpace(edit.SurveyItem)
	if edit.Name == "" || edit.SurveyItem == "" {
		return ErrQuestionFields
	}
	options, err := editedOptions(QuestionEditor{}, edit.Options)
	if err != nil {
		return err
	}
	if err := distinctValues(options); err != nil {
		return err
	}
	if err := edit.Workflow.validate(); err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *ent.Tx) error {
		ids, err := relatedDriverIDs(ctx, tx.Client(), edit.Workflow.Drivers)
		if err != nil {
			return err
		}
		position, err := tx.Workflow.Query().Count(ctx)
		if err != nil {
			return err
		}
		f := edit.Workflow
		return tx.Workflow.Create().
			SetKey("custom-" + uuid.NewString()).SetName(edit.Name).SetSurveyItem(edit.SurveyItem).
			SetOptions(options).SetUnit(f.Unit).
			SetNillableOptimalMin(f.OptimalMin).SetNillableOptimalMax(f.OptimalMax).
			SetLowerIsBetter(f.LowerIsBetter).SetTimeLoss(f.TimeLoss).
			SetPosition(position).SetSelected(true).AddDriverIDs(ids...).
			Exec(ctx)
	})
}

// saveWorkflow saves an edited Workflow, including its related Drivers.
func saveWorkflow(ctx context.Context, tx *ent.Tx, editor QuestionEditor, edit QuestionEdit, options []schema.AnswerOption) error {
	key := editor.Question.Key
	f := edit.Workflow
	if err := f.validate(); err != nil {
		return err
	}
	if err := distinctValues(options); err != nil {
		return err
	}
	// Results compare and trend a Workflow by key, so its unit is fixed once
	// a Snapshot has frozen it.
	if editor.OptionsLocked && f.Unit != editor.Question.Unit {
		return ErrWorkflowUnitUsed
	}
	ids, err := relatedDriverIDs(ctx, tx.Client(), f.Drivers)
	if err != nil {
		return err
	}
	update := tx.Workflow.Update().Where(workflow.KeyEQ(key)).SetName(edit.Name).
		SetSurveyItem(edit.SurveyItem).SetOptions(options).SetUnit(f.Unit).
		SetLowerIsBetter(f.LowerIsBetter).SetTimeLoss(f.TimeLoss).
		ClearDrivers().AddDriverIDs(ids...)
	if f.OptimalMin == nil {
		update.ClearOptimalMin()
	} else {
		update.SetOptimalMin(*f.OptimalMin)
	}
	if f.OptimalMax == nil {
		update.ClearOptimalMax()
	} else {
		update.SetOptimalMax(*f.OptimalMax)
	}
	return update.Exec(ctx)
}
