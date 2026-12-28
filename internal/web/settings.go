package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/notification"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

const snapshotSettingsPath = "/settings/snapshot"

// listView reads the compact/detailed toggle from a query or form value.
func listView(v string) string {
	if v == views.ViewDetailed {
		return views.ViewDetailed
	}
	return views.ViewCompact
}

func settingsURL(view string) string {
	return snapshotSettingsPath + "?" + url.Values{"view": {view}}.Encode()
}

func (s *server) snapshotSettings(w http.ResponseWriter, r *http.Request, p *ent.Person) {
	s.renderSnapshotSettings(w, r, p, "")
}

func (s *server) renderSnapshotSettings(w http.ResponseWriter, r *http.Request, p *ent.Person, scheduleError string) {
	ctx := r.Context()
	org, err := s.Survey.OrganizationName(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	drivers, err := s.Survey.Drivers(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	csat, err := s.Survey.CSATItems(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	workflows, err := s.Survey.Workflows(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	timing, err := s.Survey.DraftTiming(ctx, s.Clock.Now())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	eligibility, err := s.Survey.SnapshotEligibility(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	latest, err := s.Survey.LatestSnapshot(ctx, s.Clock.Now())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	messages, err := s.Survey.LifecycleMessages(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	reminders, err := s.Survey.ReminderSettings(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	people, err := s.People.List(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	status := http.StatusOK
	view := r.URL.Query().Get("view")
	var sendDate string
	var weeks int
	if timing != nil && !timing.RescheduleRequired {
		sendDate = timing.SendDate.Format(survey.SnapshotDateLayout)
		weeks = timing.Weeks
	}
	if scheduleError != "" {
		status = http.StatusBadRequest
		view = r.PostFormValue("view")
		sendDate = r.PostFormValue("send_date")
		weeks, _ = strconv.Atoi(r.PostFormValue("weeks"))
	}
	s.renderStatus(w, r, status, views.SnapshotSettings(views.SnapshotSettingsPage{
		ScheduleError: scheduleError, SendDate: sendDate, Weeks: weeks,
		Today:            s.Clock.Now().UTC().Format(survey.SnapshotDateLayout),
		Shell:            s.shell(r, p, views.SectionSnapshot),
		OrganizationName: org,
		View:             listView(view),
		Drivers:          drivers,
		CSATItems:        csat,
		Workflows:        workflows,
		Timing:           timing,
		Scheduled:        status == http.StatusOK && r.URL.Query().Get("scheduled") == "1",
		Eligibility:      eligibility,
		Latest:           latest,
		Messages:         messages,
		Reminders:        reminders,
		Senders:          people,
	}))
}

func (s *server) selectDrivers(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	err := s.Survey.SelectDrivers(r.Context(), r.PostForm["driver"])
	var unknown *survey.UnknownDriverError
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

func (s *server) selectWorkflows(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	err := s.Survey.SelectWorkflows(r.Context(), r.PostForm["workflow"])
	var unknown *survey.UnknownWorkflowError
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

func (s *server) setOrganizationName(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	if err := s.Survey.SetOrganizationName(r.Context(), r.PostFormValue("organization_name")); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, settingsURL(listView(r.PostFormValue("view"))), http.StatusSeeOther)
}

func (s *server) scheduleSnapshot(w http.ResponseWriter, r *http.Request, p *ent.Person) {
	weeks, _ := strconv.Atoi(r.PostFormValue("weeks"))
	err := s.Survey.ScheduleSnapshot(r.Context(), r.PostFormValue("send_date"), weeks, s.Clock.Now())
	switch {
	case errors.Is(err, survey.ErrSnapshotSchedule), errors.Is(err, survey.ErrInsufficientPopulation):
		s.renderSnapshotSettings(w, r, p, err.Error())
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, settingsURL(listView(r.PostFormValue("view")))+"&scheduled=1#schedule", http.StatusSeeOther)
	}
}

func (s *server) closeSnapshot(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}
	err = s.Survey.CloseSnapshot(r.Context(), id, s.Clock.Now())
	switch {
	case errors.Is(err, survey.ErrSnapshotNotOpen), errors.Is(err, survey.ErrSnapshotTooSoon):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		s.serverError(w, r, err)
	default:
		if s.NotifySnapshotClosed != nil {
			audit.AfterCommit(r.Context(), s.NotifySnapshotClosed)
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

func (s *server) saveReminderSettings(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	err := s.Survey.SetReminderSettings(r.Context(), notification.Settings{
		Frequency: notification.Frequency(r.PostFormValue("frequency")), DeliveryTime: r.PostFormValue("delivery_time"),
		TeamFrequency:      notification.Frequency(r.PostFormValue("team_frequency")),
		PreSnapshotEnabled: r.PostFormValue("pre_snapshot_enabled") == "on",
		PreSnapshotMessage: r.PostFormValue("pre_snapshot_message"),
	})
	switch {
	case errors.Is(err, survey.ErrReminderSettings):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, settingsURL(listView(r.PostFormValue("view"))), http.StatusSeeOther)
	}
}
