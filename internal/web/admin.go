package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/web/views"
)

// adminHandler is a handler for a settings or management route. It gets the
// signed-in Admin.
type adminHandler func(w http.ResponseWriter, r *http.Request, admin *ent.Person)

// requireAdmin guards a settings or management route. Anyone who isn't a
// signed-in Admin gets 403; signed-out browsers are pointed to sign in.
func (s *server) requireAdmin(next adminHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.currentPerson(r)
		if p == nil {
			s.renderStatus(w, r, http.StatusForbidden, views.SignInRequired())
			return
		}
		if !p.Admin {
			s.renderStatus(w, r, http.StatusForbidden, views.StatusPage("lock", "Admins only", "Only Admins can change settings, Teams, People, Snapshots and Nudges.", "/", "Back to Overview"))
			return
		}
		next(w, r, p)
	}
}

func (s *server) syncPeople(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	err := s.Syncer.WithDirectory(r.Context(), func(ctx context.Context) error {
		s.auditChange(w, r.WithContext(ctx), admin, "Sync People from Slack", "", func(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
			if err := s.Syncer.Sync(r.Context()); err != nil {
				s.serverError(w, r, err)
				return
			}
			http.Redirect(w, r, "/admin/people?synced=1", http.StatusSeeOther)
		})
		return nil
	})
	if err != nil {
		s.serverError(w, r, err)
	}
}

func (s *server) adminPeople(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	all, err := s.People.List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	placed, err := s.People.People(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	bySlackID := make(map[string]people.Person, len(placed))
	for _, p := range placed {
		bySlackID[p.SlackUserID] = p
	}
	query := r.URL.Query()
	noTeam := query.Get("team") == "none"
	rows := make([]views.PersonRow, 0, len(all))
	for _, p := range all {
		pp := bySlackID[p.SlackUserID]
		if noTeam && pp.Team != nil {
			continue
		}
		rows = append(rows, views.PersonRow{Person: p, Me: p.ID == admin.ID, Team: pp.Team, Attributes: pp.Attributes})
	}
	s.render(w, r, views.AdminPeople(s.shell(r, admin, views.SectionPeople), rows, noTeam, query.Get("synced") == "1"))
}

func (s *server) setAdmin(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	var flag bool
	switch r.PostFormValue("admin") {
	case "true":
		flag = true
	case "false":
	default:
		http.Error(w, `admin must be "true" or "false"`, http.StatusBadRequest)
		return
	}
	target := r.PathValue("slackUserID")
	err := s.People.SetAdmin(r.Context(), target, flag)
	switch {
	case errors.Is(err, people.ErrNotAPerson):
		http.Error(w, "no Person with that Slack user ID", http.StatusNotFound)
		return
	case errors.Is(err, people.ErrLastAdmin):
		s.renderStatus(w, r, http.StatusConflict, views.StatusPage("teams", "Can't remove the last Admin", "Make someone else an Admin first, so OpenDX always has one.", "/admin/people", "Back to People"))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	audit.AfterCommit(r.Context(), func() {
		s.Logger.InfoContext(r.Context(), "Admin flag changed", "by", admin.SlackUserID, "slack_user_id", target, "admin", flag)
	})
	if target == admin.SlackUserID && !flag {
		http.Redirect(w, r, "/?role=member", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/people", http.StatusSeeOther)
}

// teamRoutes registers the Team tree and Person pages. Every one of them is
// for Admins only, and POSTs must come from opendx's own pages.
func (s *server) teamRoutes(mux *http.ServeMux, csrf *http.CrossOriginProtection) {
	get := func(pattern string, h adminHandler) {
		mux.HandleFunc("GET "+pattern, s.requireAdmin(h))
	}
	post := func(pattern, action, target string, h adminHandler) {
		mux.Handle("POST "+pattern, csrf.Handler(s.requireAdmin(s.audited(action, target, h))))
	}
	get("/admin/teams", s.teamsPage)
	post("/admin/teams/import", "Import Team CSV", "", s.importTeamCSV)
	get("/admin/teams/export", s.exportTeamCSV)
	post("/admin/teams", "Create Team", "", s.createTeam)
	get("/admin/teams/{id}", s.teamPage)
	post("/admin/teams/{id}/rename", "Rename Team", "Team {id}", s.renameTeam)
	post("/admin/teams/{id}/move", "Move Team", "Team {id}", s.moveTeam)
	post("/admin/teams/{id}/lead", "Set Team lead", "Team {id}", s.setTeamLead)
	post("/admin/teams/{id}/delete", "Delete Team", "Team {id}", s.deleteTeam)
	get("/admin/people/{slackUserID}", s.personPage)
	post("/admin/people/{slackUserID}/team", "Assign Team", "Person {slackUserID}", s.assignTeam)
	post("/admin/people/{slackUserID}/attributes", "Set Attribute", "Person {slackUserID}", s.setAttribute)
}

func (s *server) teamsPage(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	ctx := r.Context()
	tree, err := s.People.Tree(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	everyone, err := s.People.People(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	rows := s.adminTeamRows(ctx, admin.ID, tree, everyone)
	s.render(w, r, views.TeamsPage(s.shell(r, admin, views.SectionTeams), tree, rows))
}

func (s *server) createTeam(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	parent, err := optionalID(r.PostFormValue("parent_id"))
	if err != nil {
		s.refuse(w, r, admin, err, "/admin/teams")
		return
	}
	id, err := s.People.CreateTeam(r.Context(), r.PostFormValue("name"), parent)
	if err != nil {
		s.refuse(w, r, admin, err, "/admin/teams")
		return
	}
	http.Redirect(w, r, teamPath(id), http.StatusSeeOther)
}

func (s *server) teamPage(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	id, ok := s.teamIDParam(w, r, admin)
	if !ok {
		return
	}
	ctx := r.Context()
	t, err := s.People.Team(ctx, id)
	if err != nil {
		s.refuse(w, r, admin, err, "/admin/teams")
		return
	}
	tree, err := s.People.Tree(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	everyone, err := s.People.People(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	allTeams := people.Flatten(tree)
	root := t
	for _, node := range allTeams {
		if node.ID == id {
			root = node
			break
		}
	}
	rows := s.adminTeamRows(ctx, admin.ID, []*people.Team{root}, everyone)
	s.render(w, r, views.TeamPage(s.shell(r, admin, views.SectionTeams), t, allTeams, everyone, rows))
}

func (s *server) adminTeamRows(ctx context.Context, callerID int, tree []*people.Team, everyone []people.Person) views.TeamTree {
	latest, err := s.Survey.LatestSnapshot(ctx, s.Clock.Now())
	rows, _ := teamRows(tree, everyone, latest)
	view := views.TeamTree{Rows: rows, ParticipationUnavailable: err != nil}
	if err != nil {
		s.Logger.ErrorContext(ctx, "load Team Participation", "error", err)
		return view
	}
	if latest == nil {
		return view
	}
	view.SnapshotDate = views.ShortDate(latest.Timing.SendDate)
	if latest.State == "Open" {
		return view
	}
	report, err := s.Results.OverviewTeams(ctx, callerID)
	if err != nil {
		s.Logger.ErrorContext(ctx, "load published Team Participation", "error", err)
		view.ParticipationUnavailable = true
		return view
	}
	if report.CurrentID == latest.ID {
		for i := range rows {
			row := &rows[i]
			applyTeamParticipation(row, report.Current[row.ID].Participation, report.Previous[row.ID].Participation)
		}
	}
	return view
}

func (s *server) renameTeam(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	s.changeTeam(w, r, admin, func(id int) error {
		return s.People.RenameTeam(r.Context(), id, r.PostFormValue("name"))
	})
}

func (s *server) moveTeam(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	s.changeTeam(w, r, admin, func(id int) error {
		parent, err := optionalID(r.PostFormValue("parent_id"))
		if err != nil {
			return err
		}
		return s.People.MoveTeam(r.Context(), id, parent)
	})
}

func (s *server) setTeamLead(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	s.changeTeam(w, r, admin, func(id int) error {
		return s.People.SetTeamLead(r.Context(), id, r.PostFormValue("slack_user_id"))
	})
}

func (s *server) deleteTeam(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	id, ok := s.teamIDParam(w, r, admin)
	if !ok {
		return
	}
	if err := s.People.DeleteTeam(r.Context(), id); err != nil {
		s.refuse(w, r, admin, err, teamPath(id))
		return
	}
	http.Redirect(w, r, "/admin/teams", http.StatusSeeOther)
}

// changeTeam runs change on the Team in the URL, then goes back to its page.
func (s *server) changeTeam(w http.ResponseWriter, r *http.Request, admin *ent.Person, change func(id int) error) {
	id, ok := s.teamIDParam(w, r, admin)
	if !ok {
		return
	}
	if err := change(id); err != nil {
		s.refuse(w, r, admin, err, teamPath(id))
		return
	}
	http.Redirect(w, r, teamPath(id), http.StatusSeeOther)
}

func (s *server) personPage(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	ctx := r.Context()
	p, err := s.People.Person(ctx, r.PathValue("slackUserID"))
	if err != nil {
		s.refuse(w, r, admin, err, "/admin/people")
		return
	}
	tree, err := s.People.Tree(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, views.PersonPage(s.shell(r, admin, views.SectionPeople), p, people.Flatten(tree), r.URL.Query().Get("assigned") == "1"))
}

func (s *server) assignTeam(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	s.changePerson(w, r, admin, "?assigned=1", func(slackUserID string) error {
		team, err := optionalID(r.PostFormValue("team_id"))
		if err != nil {
			return err
		}
		return s.People.AssignTeam(r.Context(), slackUserID, team)
	})
}

func (s *server) setAttribute(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	s.changePerson(w, r, admin, "", func(slackUserID string) error {
		return s.People.SetAttribute(r.Context(), slackUserID, r.PostFormValue("key"), r.PostFormValue("value"))
	})
}

// changePerson runs change on the Person in the URL, then goes back to their page.
func (s *server) changePerson(w http.ResponseWriter, r *http.Request, admin *ent.Person, confirmation string, change func(slackUserID string) error) {
	id := r.PathValue("slackUserID")
	back := personPath(id)
	if err := change(id); err != nil {
		s.refuse(w, r, admin, err, back)
		return
	}
	http.Redirect(w, r, back+confirmation, http.StatusSeeOther)
}

func (s *server) teamIDParam(w http.ResponseWriter, r *http.Request, admin *ent.Person) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		s.refuse(w, r, admin, fmt.Errorf("%w: no Team %q", people.ErrNotFound, r.PathValue("id")), "/admin/teams")
		return 0, false
	}
	return id, true
}

// refuse explains a refused change on an error page with a matching status,
// or fails the request if err isn't one of the people package's refusals.
// The page belongs to the section of back, the page the Admin came from.
func (s *server) refuse(w http.ResponseWriter, r *http.Request, admin *ent.Person, err error, back string) {
	var status int
	var title string
	var sentinel error
	switch {
	case errors.Is(err, people.ErrNotFound):
		status, title, sentinel = http.StatusNotFound, "Not found", people.ErrNotFound
	case errors.Is(err, people.ErrInvalid):
		status, title, sentinel = http.StatusBadRequest, "Can't make that change", people.ErrInvalid
	case errors.Is(err, people.ErrConflict):
		status, title, sentinel = http.StatusConflict, "Can't make that change", people.ErrConflict
	default:
		s.serverError(w, r, err)
		return
	}
	msg := strings.TrimPrefix(err.Error(), sentinel.Error()+": ")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := views.ErrorPage(s.shell(r, admin, manageSectionOf(back)), title, msg, back).Render(r.Context(), w); err != nil {
		s.Logger.ErrorContext(r.Context(), "render error page", "error", err)
	}
}

// manageSectionOf is the Manage section a Teams or People page belongs to.
func manageSectionOf(path string) views.Section {
	if strings.HasPrefix(path, "/admin/people") {
		return views.SectionPeople
	}
	return views.SectionTeams
}

// optionalID parses a form ID where "" means none.
func optionalID(v string) (*int, error) {
	if v == "" {
		return nil, nil
	}
	id, err := strconv.Atoi(v)
	if err != nil {
		return nil, fmt.Errorf("%w: %q is not a Team", people.ErrInvalid, v)
	}
	return &id, nil
}

func teamPath(id int) string { return "/admin/teams/" + strconv.Itoa(id) }

func personPath(slackUserID string) string { return "/admin/people/" + slackUserID }
