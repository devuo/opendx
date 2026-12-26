package web

import (
	"errors"
	"net/http"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) saveLifecycleMessages(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	messages := survey.LifecycleMessages{
		Sender: r.PostFormValue("sender"), Begins: r.PostFormValue("begins"), Closes: r.PostFormValue("closes"),
	}
	err := s.Survey.SetLifecycleMessages(r.Context(), messages)
	switch {
	case errors.Is(err, survey.ErrLifecycleMessageText), errors.Is(err, survey.ErrLifecycleSender):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, settingsURL(listView(r.PostFormValue("view"))), http.StatusSeeOther)
	}
}

func (s *server) previewLifecycleMessages(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	s.render(w, r, views.LifecyclePreview(r.PostFormValue("begins"), r.PostFormValue("closes")))
}
