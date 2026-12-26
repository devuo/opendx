package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

const questionLibraryPath = "/settings/questions"

func (s *server) createDriver(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	err := s.Survey.CreateDriver(r.Context(), r.PostFormValue("name"), r.PostFormValue("survey_item"),
		r.PostFormValue("vote_label"))
	switch {
	case errors.Is(err, survey.ErrQuestionFields):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, snapshotSettingsPath, http.StatusSeeOther)
	}
}

func (s *server) editQuestion(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	editor, err := s.Survey.EditQuestion(r.Context(), r.PathValue("kind"), r.PathValue("key"))
	if err != nil {
		s.questionError(w, r, err)
		return
	}
	org, err := s.Survey.OrganizationName(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, views.QuestionEdit(s.currentShell(r, views.SectionQuestions), editor, org))
}

func (s *server) saveQuestion(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	edit, err := parseQuestionEdit(r, false)
	if err == nil {
		err = s.Survey.SaveQuestion(r.Context(), r.PathValue("kind"), r.PathValue("key"), edit)
	}
	if err != nil {
		s.questionError(w, r, err)
		return
	}
	http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
}

// parseQuestionEdit reads the question editor form. requireValues makes every
// option need a representative number.
func parseQuestionEdit(r *http.Request, requireValues bool) (survey.QuestionEdit, error) {
	if err := r.ParseForm(); err != nil {
		return survey.QuestionEdit{}, survey.ErrQuestionFields
	}
	edit := survey.QuestionEdit{
		Name: r.PostForm.Get("name"), SurveyItem: r.PostForm.Get("survey_item"),
		VoteLabel: r.PostForm.Get("vote_label"),
	}
	positions, labels, values := r.PostForm["option_position"], r.PostForm["option_label"], r.PostForm["option_value"]
	if len(positions) != len(labels) || (len(values) != 0 && len(values) != len(labels)) ||
		(requireValues && len(values) != len(labels)) {
		return edit, survey.ErrQuestionOptions
	}
	for i, label := range labels {
		position, err := strconv.Atoi(positions[i])
		if err != nil {
			return edit, survey.ErrQuestionOptions
		}
		option := survey.OptionEdit{Position: position, Label: label}
		if len(values) > 0 {
			option.Value, err = strconv.ParseFloat(values[i], 64)
			if err != nil {
				return edit, survey.ErrQuestionOptions
			}
		}
		edit.Options = append(edit.Options, option)
	}
	bound := func(name string) (*float64, error) {
		v := strings.TrimSpace(r.PostForm.Get(name))
		if v == "" {
			return nil, nil
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, survey.ErrWorkflowRange
		}
		return &f, nil
	}
	var err error
	if edit.Workflow.OptimalMin, err = bound("optimal_min"); err != nil {
		return edit, err
	}
	if edit.Workflow.OptimalMax, err = bound("optimal_max"); err != nil {
		return edit, err
	}
	edit.Workflow.Unit = r.PostForm.Get("unit")
	edit.Workflow.LowerIsBetter = r.PostForm.Get("lower_is_better") != ""
	edit.Workflow.TimeLoss = r.PostForm.Get("time_loss") != ""
	edit.Workflow.Drivers = r.PostForm["driver"]
	return edit, nil
}

func (s *server) questionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, survey.ErrQuestionNotFound):
		http.NotFound(w, r)
	case errors.Is(err, survey.ErrQuestionFields), errors.Is(err, survey.ErrQuestionOptions), errors.Is(err, survey.ErrQuestionOptionOrder),
		errors.Is(err, survey.ErrWorkflowUnit), errors.Is(err, survey.ErrWorkflowRange),
		errors.Is(err, survey.ErrWorkflowTimeLoss), errors.Is(err, survey.ErrWorkflowDrivers),
		errors.Is(err, survey.ErrWorkflowValues), errors.Is(err, survey.ErrWorkflowUnitUsed):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		s.serverError(w, r, err)
	}
}

func (s *server) questionLibrary(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	questions, err := s.Survey.QuestionLibrary(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, views.QuestionLibrary(s.currentShell(r, views.SectionQuestions), questions))
}

func (s *server) newDriver(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	org, err := s.Survey.OrganizationName(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, views.QuestionEdit(s.currentShell(r, views.SectionQuestions), survey.NewDriverEditor(), org))
}

func (s *server) newWorkflow(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	editor, err := s.Survey.NewWorkflowEditor(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	org, err := s.Survey.OrganizationName(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, views.QuestionEdit(s.currentShell(r, views.SectionQuestions), editor, org))
}

func (s *server) createWorkflow(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	edit, err := parseQuestionEdit(r, true)
	if err == nil {
		err = s.Survey.CreateWorkflow(r.Context(), edit)
	}
	if err != nil {
		s.questionError(w, r, err)
		return
	}
	http.Redirect(w, r, questionLibraryPath, http.StatusSeeOther)
}

func (s *server) archiveQuestion(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := s.Survey.ArchiveQuestion(r.Context(), r.PathValue("kind"), r.PathValue("key")); err != nil {
		s.questionError(w, r, err)
		return
	}
	http.Redirect(w, r, questionLibraryPath, http.StatusSeeOther)
}
