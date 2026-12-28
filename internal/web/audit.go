package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/web/views"
)

const auditPath = "/admin/audit"

// auditLimit is how many of the newest entries the audit log page shows.
const auditLimit = 500

// audited runs the handler and audit insert in one transaction. Buffer the
// response so a commit failure can replace it before sending it to the browser.
func (s *server) audited(action, target string, next adminHandler) adminHandler {
	return func(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
		s.auditChange(w, r, admin, action, target, next)
	}
}

func (s *server) auditedCloseSnapshot(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	err := s.Survey.WithCloseGuard(r.Context(), func(ctx context.Context) error {
		s.auditChange(w, r.WithContext(ctx), admin, "Close Snapshot", "Snapshot {id}", s.closeSnapshot)
		return nil
	})
	if err != nil {
		s.serverError(w, r, err)
	}
}

var errChangeRefused = errors.New("Admin change refused")

func (s *server) auditChange(w http.ResponseWriter, r *http.Request, admin *ent.Person, action, target string, next adminHandler) {
	rec := &adminResponse{header: make(http.Header), status: http.StatusOK}
	change := audit.Change{
		Actor:  audit.Actor{SlackUserID: admin.SlackUserID, Name: admin.Name},
		Source: audit.Web, Action: action, Target: expandTarget(target, r),
	}
	err := s.Audit.Apply(r.Context(), change, func(ctx context.Context, entry *audit.Change) error {
		r = r.WithContext(ctx)
		current, err := s.People.Active(ctx, admin.SlackUserID)
		switch {
		case errors.Is(err, people.ErrNotAPerson), errors.Is(err, people.ErrDeactivated), err == nil && !current.Admin:
			http.Error(rec, "Admins only", http.StatusForbidden)
		case err != nil:
			return err
		default:
			next(rec, r, current)
		}
		if rec.status >= http.StatusBadRequest {
			return errChangeRefused
		}
		entry.Details = formDetails(action, r)
		return nil
	})
	if err != nil && !errors.Is(err, errChangeRefused) {
		s.serverError(w, r, err)
		return
	}
	for name, values := range rec.header {
		w.Header()[name] = values
	}
	w.WriteHeader(rec.status)
	if _, err := rec.body.WriteTo(w); err != nil {
		s.Logger.ErrorContext(r.Context(), "send Admin response", "error", err)
	}
}

type adminResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *adminResponse) Header() http.Header            { return r.header }
func (r *adminResponse) WriteHeader(status int)         { r.status = status }
func (r *adminResponse) Write(body []byte) (int, error) { return r.body.Write(body) }

// expandTarget replaces each {name} in target with the request's path value.
func expandTarget(target string, r *http.Request) string {
	var expanded strings.Builder
	for {
		prefix, rest, found := strings.Cut(target, "{")
		name, suffix, closed := strings.Cut(rest, "}")
		if !found || !closed {
			expanded.WriteString(target)
			return expanded.String()
		}
		expanded.WriteString(prefix)
		expanded.WriteString(r.PathValue(name))
		target = suffix
	}
}

// Keep only change metadata. In particular, never persist HR values,
// message content, question text or unrecognized form fields in the log.
var auditFields = map[string][]string{
	"Create Team":              {"name", "parent_id"},
	"Rename Team":              {"name"},
	"Move Team":                {"parent_id"},
	"Set Team lead":            {"slack_user_id"},
	"Assign Team":              {"team_id"},
	"Set Admin flag":           {"admin"},
	"Set Attribute":            {"key"},
	"Select Drivers":           {"driver"},
	"Select Workflows":         {"workflow"},
	"Select CSAT items":        {"csat"},
	"Schedule Snapshot":        {"send_date", "weeks"},
	"Update reminder settings": {"frequency", "delivery_time", "team_frequency"},
	"Schedule Nudge":           {"day"},
}

func formDetails(action string, r *http.Request) string {
	var parts []string
	for _, name := range auditFields[action] {
		values := r.PostForm[name]
		if len(values) == 0 {
			continue
		}
		switch action {
		case "Select Drivers", "Select Workflows", "Select CSAT items":
			parts = append(parts, name+"="+strings.Join(values, ", "))
		default:
			parts = append(parts, name+"="+values[0])
		}
	}
	return strings.Join(parts, "; ")
}

func (s *server) auditLog(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	before := 0
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		before, err = strconv.Atoi(raw)
		if err != nil || before <= 0 {
			http.Error(w, "invalid audit cursor", http.StatusBadRequest)
			return
		}
	}
	entries, err := s.Audit.Page(r.Context(), before, auditLimit+1)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	older := ""
	if len(entries) > auditLimit {
		entries = entries[:auditLimit]
		older = auditPath + "?before=" + strconv.Itoa(entries[len(entries)-1].ID)
	}
	s.render(w, r, views.AuditLog(s.shell(r, admin, views.SectionAudit), entries, older, before > 0))
}
