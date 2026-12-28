package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/people"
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
	name, avatar := "OpenDX", ""
	if id := r.PostFormValue("sender"); id != "" {
		sender, err := s.People.Active(r.Context(), id)
		switch {
		case err == nil:
			name = sender.Name
			if u, err := url.Parse(sender.AvatarURL); err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil {
				avatar = sender.AvatarURL
			}
		case errors.Is(err, people.ErrNotAPerson), errors.Is(err, people.ErrDeactivated):
			// Delivery falls back to the bot when the saved sender is no longer active.
		default:
			s.serverError(w, r, err)
			return
		}
	}
	s.render(w, r, views.LifecyclePreview(name, avatar, strings.TrimSpace(r.PostFormValue("begins")), strings.TrimSpace(r.PostFormValue("closes"))))
}
