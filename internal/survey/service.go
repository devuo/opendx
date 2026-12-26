package survey

import (
	"context"
	"fmt"
	"strings"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/driverquestion"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/workflow"
)

// companyPlaceholder is replaced by the organization name in question text.
const companyPlaceholder = "{company}"

// fallbackCompany fills the placeholder until an Admin sets the name.
const fallbackCompany = "your organization"

// RenderText fills the {company} placeholder in question text.
func RenderText(text, organizationName string) string {
	if organizationName == "" {
		organizationName = fallbackCompany
	}
	return strings.ReplaceAll(text, companyPlaceholder, organizationName)
}

// Service is the survey domain over the database.
type Service struct {
	ent        *ent.Client
	closeGuard chan struct{}
}

// NewService returns the survey service.
func NewService(client *ent.Client) *Service {
	return &Service{ent: client, closeGuard: make(chan struct{}, 1)}
}

// LoadDefaultLibrary loads the default Question library the first time it
// runs on a database. After that it does nothing, so Admin changes are never
// overwritten.
func (s *Service) LoadDefaultLibrary(ctx context.Context) error {
	lib, err := DefaultLibrary()
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *ent.Tx) error {
		set, err := settings(ctx, tx.Client())
		if err != nil {
			return err
		}
		if set.LibraryLoaded {
			return nil
		}
		if err := loadLibrary(ctx, tx.Client(), lib); err != nil {
			return fmt.Errorf("load default question library: %w", err)
		}
		return set.Update().SetLibraryLoaded(true).Exec(ctx)
	})
}

func loadLibrary(ctx context.Context, c *ent.Client, lib Library) error {
	workflowIDs := map[string]int{}
	for i, w := range lib.Workflows {
		row, err := c.Workflow.Create().
			SetKey(w.Key).SetName(w.Name).SetSurveyItem(w.SurveyItem).
			SetOptions(w.Options).SetUnit(w.Unit).
			SetNillableOptimalMin(w.OptimalMin).SetNillableOptimalMax(w.OptimalMax).
			SetLowerIsBetter(w.LowerIsBetter).SetTimeLoss(w.TimeLoss).
			SetPosition(i).SetSelected(w.Selected).
			Save(ctx)
		if err != nil {
			return fmt.Errorf("workflow %s: %w", w.Key, err)
		}
		workflowIDs[w.Key] = row.ID
	}
	for i, d := range lib.Drivers {
		create := c.DriverQuestion.Create().
			SetKey(d.Key).SetName(d.Name).SetSurveyItem(d.SurveyItem).SetVoteLabel(d.VoteLabel).
			SetPosition(i).SetSelected(d.Selected)
		for _, wk := range d.Workflows {
			create.AddWorkflowIDs(workflowIDs[wk])
		}
		if err := create.Exec(ctx); err != nil {
			return fmt.Errorf("driver %s: %w", d.Key, err)
		}
	}
	for i, o := range lib.Outcomes {
		if err := c.Outcome.Create().
			SetKey(o.Key).SetName(o.Name).SetSurveyItem(o.SurveyItem).SetOptions(o.Options).SetPosition(i).
			Exec(ctx); err != nil {
			return fmt.Errorf("outcome %s: %w", o.Key, err)
		}
	}
	for i, q := range lib.AllocationQuestions {
		if err := c.AllocationQuestion.Create().
			SetKey(q.Key).SetName(q.Name).SetSurveyItem(q.SurveyItem).SetCategories(q.Categories).
			SetPosition(i).
			Exec(ctx); err != nil {
			return fmt.Errorf("allocation question %s: %w", q.Key, err)
		}
	}
	for i, item := range lib.CSATItems {
		if err := c.CSATItem.Create().
			SetKey(item.Key).SetName(item.Name).SetDescription(item.Description).
			SetPosition(i).SetSelected(item.Selected).
			Exec(ctx); err != nil {
			return fmt.Errorf("CSAT item %s: %w", item.Key, err)
		}
	}
	return nil
}

// settings returns the single settings row, creating it if needed.
func settings(ctx context.Context, c *ent.Client) (*ent.Setting, error) {
	set, err := c.Setting.Query().Order(ent.Asc("id")).First(ctx)
	if ent.IsNotFound(err) {
		return c.Setting.Create().Save(ctx)
	}
	return set, err
}

// OrganizationName returns the name used for the {company} placeholder, or ""
// if no Admin has set it.
func (s *Service) OrganizationName(ctx context.Context) (string, error) {
	set, err := settings(ctx, db.Client(ctx, s.ent))
	if err != nil {
		return "", err
	}
	return set.OrganizationName, nil
}

// SetOrganizationName changes the name used for the {company} placeholder.
func (s *Service) SetOrganizationName(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	return s.withTx(ctx, func(tx *ent.Tx) error {
		set, err := settings(ctx, tx.Client())
		if err != nil {
			return err
		}
		return set.Update().SetOrganizationName(name).Exec(ctx)
	})
}

// Driver is a Driver in the library, with its text rendered for this
// organization.
type Driver struct {
	Key        string
	Name       string
	SurveyItem string
	VoteLabel  string
	Selected   bool
	Options    []schema.AnswerOption
	// Workflows are the names of related Workflows.
	Workflows []string
}

// Drivers returns every Driver in the library in library order, with the
// {company} placeholder filled.
func (s *Service) Drivers(ctx context.Context) ([]Driver, error) {
	org, err := s.OrganizationName(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.Client(ctx, s.ent).DriverQuestion.Query().Where(driverquestion.Archived(false)).
		WithWorkflows(func(q *ent.WorkflowQuery) { q.Where(workflow.Archived(false)).Order(ent.Asc(workflow.FieldPosition)) }).
		Order(ent.Asc(driverquestion.FieldPosition), ent.Asc(driverquestion.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Driver, len(rows))
	for i, r := range rows {
		d := Driver{
			Key:        r.Key,
			Name:       r.Name,
			SurveyItem: RenderText(r.SurveyItem, org),
			VoteLabel:  RenderText(r.VoteLabel, org),
			Selected:   r.Selected,
			Options:    driverAnswerOptions(r.Options),
		}
		for _, w := range r.Edges.Workflows {
			d.Workflows = append(d.Workflows, w.Name)
		}
		out[i] = d
	}
	return out, nil
}

// UnknownDriverError is returned when a selection names a Driver that isn't in
// the library.
type UnknownDriverError struct{ Key string }

func (e *UnknownDriverError) Error() string { return fmt.Sprintf("no Driver with key %q", e.Key) }

// SelectDrivers makes keys the Drivers in the next Snapshot, replacing the
// previous selection.
func (s *Service) SelectDrivers(ctx context.Context, keys []string) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		c := tx.Client()
		known, err := c.DriverQuestion.Query().Where(driverquestion.Archived(false), driverquestion.KeyIn(keys...)).Select(driverquestion.FieldKey).Strings(ctx)
		if err != nil {
			return err
		}
		have := make(map[string]bool, len(known))
		for _, k := range known {
			have[k] = true
		}
		for _, k := range keys {
			if !have[k] {
				return &UnknownDriverError{Key: k}
			}
		}
		if err := c.DriverQuestion.Update().Where(driverquestion.KeyNotIn(keys...)).SetSelected(false).Exec(ctx); err != nil {
			return err
		}
		return c.DriverQuestion.Update().Where(driverquestion.KeyIn(keys...)).SetSelected(true).Exec(ctx)
	})
}

func (s *Service) withTx(ctx context.Context, f func(*ent.Tx) error) error {
	return db.InTx(ctx, s.ent, func(_ context.Context, tx *ent.Tx) error {
		return f(tx)
	})
}
