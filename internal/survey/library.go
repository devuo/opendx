// Package survey is the survey domain: the Question library, the selection for
// the next Snapshot, and organization settings used in question text.
package survey

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/devuo/opendx/internal/ent/schema"
)

// defaultLibraryJSON is opendx's default Question library, written in our own
// wording (ADR 0003). It is loaded once, on first boot.
//
//go:embed library.json
var defaultLibraryJSON []byte

// Library is a whole Question library as written in a seed file.
type Library struct {
	Drivers             []DriverSeed     `json:"drivers"`
	Workflows           []WorkflowSeed   `json:"workflows"`
	Outcomes            []OutcomeSeed    `json:"outcomes"`
	AllocationQuestions []AllocationSeed `json:"allocation_questions"`
	CSATItems           []CSATSeed       `json:"csat_items"`
}

// DriverSeed is a Driver in the seed file.
type DriverSeed struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	SurveyItem string `json:"survey_item"`
	VoteLabel  string `json:"vote_label"`
	// Selected says whether the Driver starts in the next Snapshot.
	Selected bool `json:"selected"`
	// Workflows are the keys of related Workflows.
	Workflows []string `json:"workflows"`
}

// WorkflowSeed is a Workflow in the seed file.
type WorkflowSeed struct {
	Key           string                `json:"key"`
	Name          string                `json:"name"`
	SurveyItem    string                `json:"survey_item"`
	Unit          string                `json:"unit"`
	Options       []schema.AnswerOption `json:"options"`
	OptimalMin    *float64              `json:"optimal_min"`
	OptimalMax    *float64              `json:"optimal_max"`
	LowerIsBetter bool                  `json:"lower_is_better"`
	TimeLoss      bool                  `json:"time_loss"`
	// Selected says whether the Workflow starts in the next Snapshot.
	Selected bool `json:"selected"`
}

// OutcomeSeed is an Outcome in the seed file.
type OutcomeSeed struct {
	Key        string                `json:"key"`
	Name       string                `json:"name"`
	SurveyItem string                `json:"survey_item"`
	Options    []schema.AnswerOption `json:"options"`
}

// AllocationSeed is an Allocation question in the seed file.
type AllocationSeed struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	SurveyItem string   `json:"survey_item"`
	Categories []string `json:"categories"`
}

// CSATSeed is a CSAT item in the seed file.
type CSATSeed struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Selected    bool   `json:"selected,omitempty"`
}

// DefaultLibrary returns opendx's default Question library.
func DefaultLibrary() (Library, error) {
	return ParseLibrary(defaultLibraryJSON)
}

// ParseLibrary reads and checks a Question library seed file.
func ParseLibrary(b []byte) (Library, error) {
	var lib Library
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&lib); err != nil {
		return Library{}, fmt.Errorf("parse question library: %w", err)
	}
	if err := lib.validate(); err != nil {
		return Library{}, fmt.Errorf("question library: %w", err)
	}
	return lib, nil
}

func (lib Library) validate() error {
	var errs []error
	keys := map[string]bool{}
	checkKey := func(kind, key string) {
		if key == "" {
			errs = append(errs, fmt.Errorf("a %s has no key", kind))
		} else if keys[kind+"/"+key] {
			errs = append(errs, fmt.Errorf("%s key %q is used twice", kind, key))
		}
		keys[kind+"/"+key] = true
	}
	checkText := func(kind, key string, fields ...string) {
		for _, f := range fields {
			if f == "" {
				errs = append(errs, fmt.Errorf("%s %q has an empty field", kind, key))
				return
			}
		}
	}
	for _, w := range lib.Workflows {
		checkKey("workflow", w.Key)
		checkText("workflow", w.Key, w.Name, w.SurveyItem, w.Unit)
		if len(w.Options) < 2 {
			errs = append(errs, fmt.Errorf("workflow %q needs at least 2 options", w.Key))
		}
		if w.OptimalMin == nil && w.OptimalMax == nil {
			errs = append(errs, fmt.Errorf("workflow %q has no optimal range", w.Key))
		}
		if w.OptimalMin != nil && w.OptimalMax != nil && *w.OptimalMin > *w.OptimalMax {
			errs = append(errs, fmt.Errorf("workflow %q has an empty optimal range", w.Key))
		}
		if w.TimeLoss && w.Unit != "hours/week" {
			errs = append(errs, fmt.Errorf("workflow %q supports time loss but isn't in hours/week", w.Key))
		}
	}
	for _, d := range lib.Drivers {
		checkKey("driver", d.Key)
		checkText("driver", d.Key, d.Name, d.SurveyItem, d.VoteLabel)
		for _, wk := range d.Workflows {
			if !keys["workflow/"+wk] {
				errs = append(errs, fmt.Errorf("driver %q relates to unknown workflow %q", d.Key, wk))
			}
		}
	}
	for _, o := range lib.Outcomes {
		checkKey("outcome", o.Key)
		checkText("outcome", o.Key, o.Name, o.SurveyItem)
		if len(o.Options) < 2 {
			errs = append(errs, fmt.Errorf("outcome %q needs at least 2 options", o.Key))
		}
	}
	for _, q := range lib.AllocationQuestions {
		checkKey("allocation question", q.Key)
		checkText("allocation question", q.Key, q.Name, q.SurveyItem)
		if len(q.Categories) < 2 {
			errs = append(errs, fmt.Errorf("allocation question %q needs at least 2 categories", q.Key))
		}
	}
	for _, c := range lib.CSATItems {
		checkKey("CSAT item", c.Key)
		checkText("CSAT item", c.Key, c.Name)
	}
	return errors.Join(errs...)
}
