package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) csatResults(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := s.currentPerson(r)
	if p == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	q, ok := s.parseResultsQuery(w, r)
	if !ok {
		return
	}
	report, err := s.Results.CSAT(r.Context(), p.ID, q.snapshotID, q.comparisonID, q.filter)
	if s.resultsError(w, r, err) {
		return
	}
	if wantsCSV(r) {
		if report.SnapshotID == 0 {
			http.NotFound(w, r)
			return
		}
		s.writeCSV(w, r, views.CSATCSV(report))
		return
	}
	s.render(w, r, views.CSATResults(s.shell(r, p, views.SectionResults), report))
}

func (s *server) csatDetail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := s.currentPerson(r)
	if p == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	snapshotID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || snapshotID <= 0 {
		http.NotFound(w, r)
		return
	}
	tab := r.PathValue("tab")
	if !slices.ContainsFunc(views.CSATTabs, func(t struct{ Slug, Label string }) bool { return t.Slug == tab }) {
		http.NotFound(w, r)
		return
	}
	detail, err := s.Results.CSATItem(r.Context(), p.ID, snapshotID, r.PathValue("key"))
	switch {
	case errors.Is(err, results.ErrSignInRequired):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case errors.Is(err, results.ErrNotPublished), errors.Is(err, results.ErrCSATItemNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if wantsCSV(r) {
		if tab != "breakdowns" {
			http.NotFound(w, r)
			return
		}
		s.writeCSV(w, r, views.CSATBreakdownsCSV(detail))
		return
	}
	s.render(w, r, views.CSATDetail(s.shell(r, p, views.SectionResults), detail, tab, detailOrigin(r)))
}
