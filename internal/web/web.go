// Package web serves the opendx web app: pages, static files, health check,
// Sign in with Slack, Admin pages and the dev login.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/a-h/templ"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

//go:embed static
var staticFiles embed.FS

// Options configure the web server.
type Options struct {
	Ent                  *ent.Client
	Survey               *survey.Service
	Results              *results.Service
	NotifySnapshotClosed func()
	DB                   *sql.DB
	Clock                clock.Clock
	Logger               *slog.Logger
	Metrics              prometheus.Registerer
	SessionSecret        []byte
	SecureCookies        bool
	// DevLogin turns on the dev login routes.
	DevLogin    bool
	SlackOutbox *slack.Memory
	// People are the rules about who can sign in and who is an Admin.
	People *people.Service
	// Syncer syncs People from Slack.
	Syncer *people.Syncer
	// Slack configures Sign in with Slack.
	Slack SlackSignIn
	// Audit records every change Admins make.
	Audit *audit.Log
	// BaseURL is opendx's public URL. It is the OAuth issuer and the base of the
	// MCP endpoint's URL.
	BaseURL string
}

type server struct {
	Options
	responsesReceived prometheus.Counter
	sessions          *sessions
	slack             *slackAuth
	redeemed          redeemedCodes
	// instance identifies this process in the authorization codes it issues.
	instance string
}

// Handler returns the web app's HTTP handler.
func Handler(o Options) http.Handler {
	s := &server{
		Options:  o,
		sessions: &sessions{signer: signer{secret: o.SessionSecret, now: o.Clock.Now}, secure: o.SecureCookies},
		instance: rand.Text(),
		slack:    &slackAuth{cfg: o.Slack, http: &http.Client{Timeout: 10 * time.Second}, now: o.Clock.Now},
	}

	s.responsesReceived = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "opendx_responses_received_total",
		Help: "New Responses recorded by the web app.",
	})
	o.Metrics.MustRegister(s.responsesReceived)
	s.slack.registerLinkMetrics(o.Metrics)

	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /organization/attrition", s.attrition)
	mux.HandleFunc("GET /results", s.driversResults)
	mux.HandleFunc("GET /results/{id}", s.measureLanding(s.driversResults))
	mux.HandleFunc("GET /results/summary", s.summaryResults)
	mux.HandleFunc("GET /results/{id}/summary", s.summaryResults)
	mux.HandleFunc("GET /results/overview", redirectToSummary)
	mux.HandleFunc("GET /results/{id}/overview", redirectToSummary)
	mux.HandleFunc("GET /results/allocation", s.allocationResults)
	mux.HandleFunc("GET /results/{id}/allocation", s.allocationResults)
	mux.HandleFunc("GET /results/heatmap", s.heatmapResults)
	mux.HandleFunc("GET /results/{id}/heatmap", s.heatmapResults)
	mux.HandleFunc("GET /results/{id}/drivers/{key}", s.driverDetail)
	mux.HandleFunc("GET /results/{id}/drivers/{key}/{tab}", s.driverDetail)
	mux.HandleFunc("GET /results/csat", s.csatResults)
	mux.HandleFunc("GET /results/{id}/csat", s.csatResults)
	mux.HandleFunc("GET /results/{id}/csat/{key}", s.csatDetail)
	mux.HandleFunc("GET /results/{id}/csat/{key}/{tab}", s.csatDetail)
	mux.HandleFunc("GET /results/workflows", s.workflowsResults)
	mux.HandleFunc("GET /results/{id}/workflows", s.workflowsResults)
	mux.HandleFunc("GET /results/{id}/workflows/{key}", s.workflowDetail)
	mux.HandleFunc("GET /results/{id}/workflows/{key}/{tab}", s.workflowDetail)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("GET /auth/slack", s.slackStart)
	mux.HandleFunc("GET "+SlackCallbackPath, s.slackCallback)
	// Management routes: Admins only, and POSTs must come from opendx's own pages.
	csrf := http.NewCrossOriginProtection()
	mux.HandleFunc("GET /survey", s.takeSurvey)
	mux.HandleFunc("GET /survey/{id}", s.measureLanding(s.takeSurvey))
	mux.Handle("POST /survey/{id}/votes", csrf.Handler(http.HandlerFunc(s.takeSurvey)))
	mux.Handle("POST /survey/{id}/outcomes", csrf.Handler(http.HandlerFunc(s.takeSurvey)))
	mux.Handle("POST /survey/{id}/finish", csrf.Handler(http.HandlerFunc(s.takeSurvey)))
	mux.Handle("POST /survey/{id}/csat", csrf.Handler(http.HandlerFunc(s.takeSurvey)))
	mux.Handle("POST /survey/{id}/allocations", csrf.Handler(http.HandlerFunc(s.takeSurvey)))
	mux.Handle("POST /survey/{id}/ratings", csrf.Handler(http.HandlerFunc(s.takeSurvey)))
	mux.HandleFunc("GET /admin/people", s.requireAdmin(s.adminPeople))
	mux.Handle("POST /admin/people/sync", csrf.Handler(s.requireAdmin(s.syncPeople)))
	mux.HandleFunc("GET "+auditPath, s.requireAdmin(s.auditLog))
	mux.Handle("POST /admin/people/{slackUserID}/admin", csrf.Handler(s.requireAdmin(s.audited("Set Admin flag", "Person {slackUserID}", s.setAdmin))))
	s.teamRoutes(mux, csrf)
	mux.HandleFunc("GET /settings/questions", s.requireAdmin(s.questionLibrary))
	mux.HandleFunc("GET /settings/questions/new-driver", s.requireAdmin(s.newDriver))
	mux.HandleFunc("GET /settings/questions/new-workflow", s.requireAdmin(s.newWorkflow))
	mux.Handle("POST /settings/questions/new-workflow", csrf.Handler(s.requireAdmin(s.audited("Create Workflow", "", s.createWorkflow))))
	mux.HandleFunc("GET /settings/questions/{kind}/{key}", s.requireAdmin(s.editQuestion))
	mux.Handle("POST /settings/questions/{kind}/{key}/archive", csrf.Handler(s.requireAdmin(s.audited("Archive question", "{kind} {key}", s.archiveQuestion))))
	mux.Handle("POST /settings/questions/{kind}/{key}", csrf.Handler(s.requireAdmin(s.audited("Edit question", "{kind} {key}", s.saveQuestion))))
	mux.Handle("POST /settings/questions/new-driver", csrf.Handler(s.requireAdmin(s.audited("Create Driver", "", s.createDriver))))
	s.oauthRoutes(mux)
	mux.HandleFunc("GET "+selfReportedAttributesPath, s.requireAdmin(s.selfReportedAttributes))
	mux.Handle("POST "+selfReportedAttributesPath, csrf.Handler(s.requireAdmin(s.audited("Add self-reported Attribute", "", s.addSelfReportedAttribute))))
	mux.HandleFunc("GET /settings/snapshot", s.requireAdmin(s.snapshotSettings))
	mux.HandleFunc("GET "+views.PreviewSnapshotURL, s.requireAdmin(s.previewSnapshot))
	mux.Handle("POST "+views.PreviewSnapshotURL, csrf.Handler(s.requireAdmin(s.previewSnapshot)))
	mux.HandleFunc("GET "+nudgesPath, s.requireAdmin(s.nudges))
	mux.Handle("POST "+nudgesPath+"/{id}/cancel", csrf.Handler(s.requireAdmin(s.audited("Cancel Nudge", "Nudge {id}", s.cancelNudge))))
	mux.Handle("POST "+nudgesPath, csrf.Handler(s.requireAdmin(s.audited("Schedule Nudge", "", s.scheduleNudge))))
	mux.Handle("POST /settings/snapshot/{id}/close", csrf.Handler(s.requireAdmin(s.auditedCloseSnapshot)))
	mux.Handle("POST /settings/snapshot/schedule", csrf.Handler(s.requireAdmin(s.audited("Schedule Snapshot", "", s.scheduleSnapshot))))
	mux.Handle("POST /settings/snapshot/reminders", csrf.Handler(s.requireAdmin(s.audited("Update reminder settings", "", s.saveReminderSettings))))
	mux.Handle("POST /settings/snapshot/messages", csrf.Handler(s.requireAdmin(s.audited("Update lifecycle messages", "", s.saveLifecycleMessages))))
	mux.Handle("POST /settings/snapshot/messages/preview", csrf.Handler(s.requireAdmin(s.previewLifecycleMessages)))
	mux.Handle("POST /settings/snapshot/drivers", csrf.Handler(s.requireAdmin(s.audited("Select Drivers", "", s.selectDrivers))))
	mux.Handle("POST "+csatSettingsPath, csrf.Handler(s.requireAdmin(s.audited("Select CSAT items", "", s.selectCSATItems))))
	mux.Handle("POST "+csatSettingsPath+"/new", csrf.Handler(s.requireAdmin(s.audited("Create CSAT item", "", s.createCSATItem))))
	mux.HandleFunc("GET "+csatSettingsPath+"/{key}/audience", s.requireAdmin(s.csatAudience))
	mux.Handle("POST "+csatSettingsPath+"/{key}/audience", csrf.Handler(s.requireAdmin(s.audited("Set CSAT Audience", "CSAT item {key}", s.saveCSATAudience))))
	mux.Handle("POST /settings/snapshot/workflows", csrf.Handler(s.requireAdmin(s.audited("Select Workflows", "", s.selectWorkflows))))
	mux.Handle("POST /settings/organization", csrf.Handler(s.requireAdmin(s.audited("Rename organization", "", s.setOrganizationName))))
	if o.DevLogin {
		mux.HandleFunc("GET /dev/login", s.devLoginPage)
		mux.HandleFunc("POST /dev/login", s.devLogin)
	}
	if o.SlackOutbox != nil && !o.SecureCookies {
		mux.HandleFunc("GET /dev/slack-outbox", s.slackOutbox)
	}
	return s.noStoreWhenSignedIn(instrument(mux, newHTTPMetrics(o.Metrics), o.Logger))
}

func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.DB.PingContext(ctx); err != nil {
		s.Logger.ErrorContext(ctx, "health check failed", "error", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func viewerOf(p *ent.Person) *views.Viewer {
	return &views.Viewer{Name: p.Name, Email: p.Email, Admin: p.Admin}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	s.sessions.clear(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) devLoginPage(w http.ResponseWriter, r *http.Request) {
	all, err := s.People.List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var opts []views.LoginOption
	for _, p := range all {
		if !p.Deactivated {
			opts = append(opts, views.LoginOption{SlackUserID: p.SlackUserID, Name: p.Name, Email: p.Email})
		}
	}
	s.render(w, r, views.DevLogin(opts))
}

func (s *server) devLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PostFormValue("slack_user_id")
	p, err := s.People.Active(r.Context(), id)
	switch {
	case errors.Is(err, people.ErrNotAPerson), errors.Is(err, people.ErrDeactivated):
		http.Error(w, "no active Person with that Slack user ID", http.StatusBadRequest)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	s.sessions.set(w, p)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// currentPerson returns the signed-in Person, or nil. A Person deactivated
// in Slack since signing in is no longer signed in.
func (s *server) currentPerson(r *http.Request) *ent.Person {
	id, version := s.sessions.get(r)
	if id == "" {
		return nil
	}
	p, err := s.People.Active(r.Context(), id)
	if err != nil || activation(p) != version {
		return nil
	}
	return p
}

func (s *server) render(w http.ResponseWriter, r *http.Request, c templ.Component) {
	s.renderStatus(w, r, http.StatusOK, c)
}

func (s *server) renderStatus(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	var buf bytes.Buffer
	if err := c.Render(r.Context(), &buf); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.Logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func (s *server) slackOutbox(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, views.SlackOutbox(s.SlackOutbox.Outbox()))
}
