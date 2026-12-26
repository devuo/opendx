package web

import (
	"errors"
	"net/http"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

const csatSettingsPath = snapshotSettingsPath + "/csat"

func (s *server) selectCSATItems(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	err := s.Survey.SelectCSATItems(r.Context(), r.PostForm["csat"])
	var unknown *survey.UnknownCSATItemError
	if errors.As(err, &unknown) {
		http.Error(w, unknown.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, settingsURL(listView(r.PostFormValue("view"))), http.StatusSeeOther)
}

func (s *server) createCSATItem(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	err := s.Survey.CreateCSATItem(r.Context(), r.PostFormValue("name"), r.PostFormValue("description"))
	switch {
	case errors.Is(err, survey.ErrCSATFields):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, settingsURL(listView(r.PostFormValue("view"))), http.StatusSeeOther)
	}
}

func (s *server) csatAudience(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	editor, err := s.Survey.CSATAudience(r.Context(), r.PathValue("key"))
	switch {
	case errors.Is(err, survey.ErrCSATItemNotFound):
		http.NotFound(w, r)
	case err != nil:
		s.serverError(w, r, err)
	default:
		s.render(w, r, views.CSATAudience(s.currentShell(r, views.SectionSnapshot), editor))
	}
}

func (s *server) saveCSATAudience(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	err := s.Survey.SetCSATAudience(r.Context(), r.PathValue("key"), r.PostForm["team"], r.PostForm["attribute"])
	switch {
	case errors.Is(err, survey.ErrCSATItemNotFound):
		http.NotFound(w, r)
	case errors.Is(err, survey.ErrAudienceChoice):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, snapshotSettingsPath, http.StatusSeeOther)
	}
}
