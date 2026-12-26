package web

import (
	"errors"
	"net/http"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

const selfReportedAttributesPath = "/settings/snapshot/attributes"

func (s *server) selfReportedAttributes(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	s.renderAttributeSettings(w, r, http.StatusOK, schema.SelfReportedAttribute{}, "")
}

func (s *server) addSelfReportedAttribute(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	attribute := schema.SelfReportedAttribute{
		Name: r.PostForm.Get("name"), Prompt: r.PostForm.Get("prompt"),
		Options: r.PostForm["option"],
	}
	err := s.Survey.AddSelfReportedAttribute(r.Context(), attribute)
	switch {
	case err == nil:
		http.Redirect(w, r, selfReportedAttributesPath, http.StatusSeeOther)
	case errors.Is(err, survey.ErrAttributeDetails), errors.Is(err, survey.ErrAttributeOptions), errors.Is(err, survey.ErrAttributeLimit):
		s.renderAttributeSettings(w, r, http.StatusBadRequest, attribute, err.Error())
	default:
		s.serverError(w, r, err)
	}
}

func (s *server) renderAttributeSettings(w http.ResponseWriter, r *http.Request, status int, draft schema.SelfReportedAttribute, message string) {
	attributes, err := s.Survey.SelfReportedAttributes(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderStatus(w, r, status, views.SelfReportedAttributes(s.currentShell(r, views.SectionSnapshot), attributes, draft, message))
}
