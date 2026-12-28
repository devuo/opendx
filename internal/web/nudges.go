package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

const nudgesPath = "/settings/snapshot/nudges"

func (s *server) scheduleNudge(w http.ResponseWriter, r *http.Request, p *ent.Person) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	overrides, err := nudgeOverrides(r.PostForm)
	if err == nil {
		err = s.Survey.ScheduleNudge(r.Context(), s.Clock.Now(),
			r.PostForm.Get("day"), r.PostForm.Get("sender"), r.PostForm.Get("message"), overrides)
	}
	switch {
	case err == nil:
		http.Redirect(w, r, nudgesPath+"?saved=scheduled", http.StatusSeeOther)
	case errors.Is(err, survey.ErrNudgeSnapshot), errors.Is(err, survey.ErrNudgeDay),
		errors.Is(err, survey.ErrNudgeSender), errors.Is(err, survey.ErrNudgeMessage),
		errors.Is(err, survey.ErrNudgeDeliveryStarted), errors.Is(err, survey.ErrNudgeDuplicate), errors.Is(err, survey.ErrNudgeOverride):
		s.renderNudges(w, r, p, views.NudgesPage{
			Error: err.Error(), Day: r.PostForm.Get("day"), Sender: r.PostForm.Get("sender"),
			Message: r.PostForm.Get("message"), Overrides: overrides,
		})
	default:
		s.serverError(w, r, err)
	}
}

func nudgeOverrides(form url.Values) ([]schema.NudgeOverride, error) {
	teams, keys, values := form["override_team"], form["override_key"], form["override_value"]
	senders, messages := form["override_sender"], form["override_message"]
	if len(teams) != len(senders) || len(keys) != len(senders) || len(values) != len(senders) || len(messages) != len(senders) {
		return nil, survey.ErrNudgeOverride
	}
	overrides := make([]schema.NudgeOverride, len(senders))
	for i, sender := range senders {
		var teamID int
		if teams[i] != "" {
			var err error
			teamID, err = strconv.Atoi(teams[i])
			if err != nil || teamID <= 0 {
				return nil, survey.ErrNudgeOverride
			}
		}
		overrides[i] = schema.NudgeOverride{
			TeamID: teamID, Key: keys[i], Value: values[i], Sender: sender, Message: messages[i],
		}
	}
	return overrides, nil
}

func (s *server) nudges(w http.ResponseWriter, r *http.Request, p *ent.Person) {
	s.renderNudges(w, r, p, views.NudgesPage{Saved: r.URL.Query().Get("saved")})
}

func (s *server) renderNudges(w http.ResponseWriter, r *http.Request, p *ent.Person, page views.NudgesPage) {
	schedule, err := s.Survey.NudgeSchedule(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	people, err := s.People.List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	settings, err := s.Survey.ReminderSettings(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	now := s.Clock.Now().UTC()
	page.Shell = s.shell(r, p, views.SectionSnapshot)
	page.Schedule, page.Senders = schedule, people
	page.DeliveryTime = settings.DeliveryTime
	page.FirstDay = now.AddDate(0, 0, 1).Format(time.DateOnly)
	status := http.StatusOK
	if page.Error != "" {
		status = http.StatusBadRequest
	}
	s.renderStatus(w, r, status, views.Nudges(page))
}

func (s *server) cancelNudge(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	cancelled, err := s.Survey.CancelNudge(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !cancelled {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, nudgesPath+"?saved=cancelled", http.StatusSeeOther)
}
