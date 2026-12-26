package survey

import (
	"context"
	"errors"
	"math"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/google/uuid"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/allocationquestion"
	"github.com/devuo/opendx/internal/ent/csatitem"
	"github.com/devuo/opendx/internal/ent/driverquestion"
	"github.com/devuo/opendx/internal/ent/outcome"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/ent/workflow"
)

var ErrQuestionFields = errors.New("Enter a name and survey item, and check the Vote label where applicable.")

func (s *Service) CreateDriver(ctx context.Context, name, item, voteLabel string) error {
	name, item, voteLabel = strings.TrimSpace(name), strings.TrimSpace(item), strings.TrimSpace(voteLabel)
	if name == "" || item == "" || voteLabel == "" {
		return ErrQuestionFields
	}
	return db.Client(ctx, s.ent).DriverQuestion.Create().
		SetKey("custom-" + uuid.NewString()).SetName(name).SetSurveyItem(item).
		SetVoteLabel(voteLabel).SetSelected(true).Exec(ctx)
}

var (
	ErrQuestionNotFound    = errors.New("Question not found.")
	ErrQuestionOptions     = errors.New("Keep at least two answer options with labels and valid values.")
	ErrQuestionOptionOrder = errors.New("This question’s answer options can be relabeled only. Keep the existing options in their current order.")
)

// QuestionLibrary lists the active questions, including unselected Drivers.
func (s *Service) QuestionLibrary(ctx context.Context) ([]schema.SnapshotQuestion, error) {
	return questionDefinitions(ctx, db.Client(ctx, s.ent), false)
}

type QuestionEditor struct {
	Question      schema.SnapshotQuestion
	OptionsLocked bool
	HasResponses  bool
	// Drivers are the Drivers a Workflow can be related to, and DriverKeys
	// the ones it is related to.
	Drivers    []DriverChoice
	DriverKeys []string
}

func (s *Service) EditQuestion(ctx context.Context, kind, key string) (QuestionEditor, error) {
	return questionEditor(ctx, db.Client(ctx, s.ent), kind, key)
}

func questionEditor(ctx context.Context, c *ent.Client, kind, key string) (QuestionEditor, error) {
	questions, err := questionDefinitions(ctx, c, false)
	if err != nil {
		return QuestionEditor{}, err
	}
	for _, q := range questions {
		if q.Kind != kind || q.Key != key {
			continue
		}
		rows, err := c.Snapshot.Query().Where(snapshot.StateNEQ(snapshot.StateDraft)).All(ctx)
		if err != nil {
			return QuestionEditor{}, err
		}
		editor := QuestionEditor{Question: q, OptionsLocked: kind == "driver" || kind == "csat"}
		if kind == "workflow" {
			if editor.Drivers, err = driverChoices(ctx, c); err != nil {
				return QuestionEditor{}, err
			}
			editor.DriverKeys, err = c.Workflow.Query().Where(workflow.KeyEQ(key)).QueryDrivers().
				Where(driverquestion.Archived(false)).Select(driverquestion.FieldKey).Strings(ctx)
			if err != nil {
				return QuestionEditor{}, err
			}
		}
		for _, row := range rows {
			for _, frozen := range row.Questions {
				if frozen.Kind != kind || frozen.Key != key {
					continue
				}
				editor.OptionsLocked = true
				if kind == "driver" && !editor.HasResponses {
					editor.HasResponses, err = c.Response.Query().Where(
						response.HasRespondentWith(respondent.SnapshotIDEQ(row.ID)),
						func(sel *entsql.Selector) {
							sel.Where(sqljson.HasKey(response.FieldDriverRatings, sqljson.Path(key)))
						},
					).Exist(ctx)
					if err != nil {
						return QuestionEditor{}, err
					}
				}
			}
		}
		return editor, nil
	}
	return QuestionEditor{}, ErrQuestionNotFound
}

// OptionEdit carries the original position of an option with its editable fields.
// New options have position -1.
type OptionEdit struct {
	Position int
	Label    string
	Value    float64
}

type QuestionEdit struct {
	Name, SurveyItem, VoteLabel string
	Options                     []OptionEdit
	// Workflow holds the extra fields of a Workflow.
	Workflow WorkflowFields
}

func editedOptions(editor QuestionEditor, edits []OptionEdit) ([]schema.AnswerOption, error) {
	old := editor.Question.Options
	if editor.OptionsLocked && len(edits) != len(old) {
		return nil, ErrQuestionOptionOrder
	}
	if len(edits) < 2 {
		return nil, ErrQuestionOptions
	}
	positions := make(map[string]int, len(old))
	for i, option := range old {
		if _, exists := positions[option.Label]; exists {
			positions[option.Label] = -1
		} else {
			positions[option.Label] = i
		}
	}
	options := make([]schema.AnswerOption, 0, len(edits))
	for i, edit := range edits {
		label := strings.TrimSpace(edit.Label)
		value := edit.Value
		if editor.OptionsLocked {
			if edit.Position != i {
				return nil, ErrQuestionOptionOrder
			}
			// A move of an existing label is a reorder even if the request
			// supplies the original positions.
			if from, exists := positions[label]; exists && from >= 0 && from != i && strings.TrimSpace(edits[from].Label) != label {
				return nil, ErrQuestionOptionOrder
			}
			value = old[i].Value
		}
		if label == "" || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, ErrQuestionOptions
		}
		options = append(options, schema.AnswerOption{Label: label, Value: value})
	}
	return options, nil
}

func (s *Service) SaveQuestion(ctx context.Context, kind, key string, edit QuestionEdit) error {
	edit.Name, edit.SurveyItem, edit.VoteLabel = strings.TrimSpace(edit.Name), strings.TrimSpace(edit.SurveyItem), strings.TrimSpace(edit.VoteLabel)
	return s.withTx(ctx, func(tx *ent.Tx) error {
		editor, err := questionEditor(ctx, tx.Client(), kind, key)
		if err != nil {
			return err
		}
		if edit.Name == "" || (kind != "csat" && edit.SurveyItem == "") ||
			(kind == "driver" && edit.VoteLabel == "") {
			return ErrQuestionFields
		}
		options, err := editedOptions(editor, edit.Options)
		if err != nil {
			return err
		}
		switch kind {
		case "driver":
			return tx.DriverQuestion.Update().Where(driverquestion.KeyEQ(key)).SetName(edit.Name).
				SetSurveyItem(edit.SurveyItem).SetVoteLabel(edit.VoteLabel).
				SetOptions(options).Exec(ctx)
		case "workflow":
			return saveWorkflow(ctx, tx, editor, edit, options)
		case "outcome":
			return tx.Outcome.Update().Where(outcome.KeyEQ(key)).SetName(edit.Name).
				SetSurveyItem(edit.SurveyItem).SetOptions(options).Exec(ctx)
		case "allocation":
			categories := make([]string, len(options))
			for i, option := range options {
				categories[i] = option.Label
			}
			return tx.AllocationQuestion.Update().Where(allocationquestion.KeyEQ(key)).SetName(edit.Name).
				SetSurveyItem(edit.SurveyItem).SetCategories(categories).Exec(ctx)
		case "csat":
			return tx.CSATItem.Update().Where(csatitem.KeyEQ(key)).SetName(edit.Name).
				SetDescription(edit.SurveyItem).SetOptions(options).Exec(ctx)
		}
		return ErrQuestionNotFound
	})
}

func NewDriverEditor() QuestionEditor {
	return QuestionEditor{Question: schema.SnapshotQuestion{
		Kind: "driver", Options: driverOptions(),
	}}
}

func (s *Service) ArchiveQuestion(ctx context.Context, kind, key string) error {
	var updated int
	var err error
	switch kind {
	case "driver":
		updated, err = db.Client(ctx, s.ent).DriverQuestion.Update().Where(driverquestion.KeyEQ(key), driverquestion.Archived(false)).
			SetArchived(true).SetSelected(false).Save(ctx)
	case "workflow":
		updated, err = db.Client(ctx, s.ent).Workflow.Update().Where(workflow.KeyEQ(key), workflow.Archived(false)).SetArchived(true).Save(ctx)
	case "outcome":
		updated, err = db.Client(ctx, s.ent).Outcome.Update().Where(outcome.KeyEQ(key), outcome.Archived(false)).SetArchived(true).Save(ctx)
	case "allocation":
		updated, err = db.Client(ctx, s.ent).AllocationQuestion.Update().Where(allocationquestion.KeyEQ(key), allocationquestion.Archived(false)).SetArchived(true).Save(ctx)
	case "csat":
		updated, err = db.Client(ctx, s.ent).CSATItem.Update().Where(csatitem.KeyEQ(key), csatitem.Archived(false)).
			SetArchived(true).SetSelected(false).Save(ctx)
	}
	if err == nil && updated == 0 {
		return ErrQuestionNotFound
	}
	return err
}
