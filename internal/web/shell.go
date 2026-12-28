package web

import (
	"net/http"
	"strings"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/web/views"
)

// shell is what the app shell needs for a signed-in Person's page: who they
// are, the Organization name, whether they have a survey to answer, and the
// page's section. It costs two small reads; a failing one only leaves its
// part of the shell out.
func (s *server) shell(r *http.Request, p *ent.Person, current views.Section) views.Shell {
	ctx := r.Context()
	sh := views.Shell{Viewer: viewerOf(p), Current: current}
	var err error
	if sh.OpenSurvey, err = s.Survey.HasOpenSurvey(ctx, p.ID); err != nil {
		s.Logger.ErrorContext(ctx, "check survey availability", "error", err)
	}
	if sh.Organization, err = s.Survey.OrganizationName(ctx); err != nil {
		s.Logger.ErrorContext(ctx, "load Organization name", "error", err)
	}
	return sh
}

// noStoreWhenSignedIn tells browsers and proxies not to keep any response
// to a signed-in request, so results and Admin pages don't outlive the
// session in a cache. Static files stay cacheable.
func (s *server) noStoreWhenSignedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, _ := s.sessions.get(r); !strings.HasPrefix(r.URL.Path, "/static/") && id != "" {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// currentShell is shell for handlers that don't have the signed-in Person
// at hand.
func (s *server) currentShell(r *http.Request, current views.Section) views.Shell {
	p := s.currentPerson(r)
	if p == nil {
		return views.Shell{Current: current}
	}
	return s.shell(r, p, current)
}
