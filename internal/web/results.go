package web

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/web/views"
)

// resultsQuery reads the Snapshot, comparison and filter shared by the results tabs.
type resultsQuery struct {
	snapshotID, comparisonID int
	filter                   string
}

func (s *server) parseResultsQuery(w http.ResponseWriter, r *http.Request) (resultsQuery, bool) {
	query := r.URL.Query()
	id := r.PathValue("id")
	if id == "" {
		id = query.Get("snapshot")
	}
	var q resultsQuery
	if id != "" {
		var err error
		q.snapshotID, err = strconv.Atoi(id)
		if err != nil || q.snapshotID <= 0 {
			http.NotFound(w, r)
			return q, false
		}
	}
	q.comparisonID, _ = strconv.Atoi(query.Get("compare"))
	if len(query["filter"]) > 1 {
		http.Error(w, "Choose one results filter", http.StatusBadRequest)
		return q, false
	}
	q.filter = query.Get("filter")
	return q, true
}

// resultsError reports a results read failure and says whether there was one.
func (s *server) resultsError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, results.ErrSignInRequired):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	case errors.Is(err, results.ErrNotPublished):
		if r.URL.Query().Get("format") != "" || strings.HasSuffix(r.URL.Path, ".csv") {
			http.NotFound(w, r)
		} else {
			s.renderStatus(w, r, http.StatusNotFound, views.StatusPage("chart", "Results unavailable", "Only published Snapshots have results. Check the latest available Snapshot.", "/results/summary", "View published results"))
		}
	case errors.Is(err, results.ErrInvalidFilter):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		s.serverError(w, r, err)
	}
	return true
}

// redirectToSummary keeps links to the Results tab formerly called Overview
// working: it is now Summary.
func redirectToSummary(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSuffix(r.URL.Path, "/overview") + "/summary"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
}

func (s *server) summaryResults(w http.ResponseWriter, r *http.Request) {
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
	report, err := s.Results.Overview(r.Context(), p.ID, q.snapshotID, q.comparisonID, q.filter)
	if s.resultsError(w, r, err) {
		return
	}
	s.render(w, r, views.SummaryResults(s.shell(r, p, views.SectionResults), report))
}

func (s *server) allocationResults(w http.ResponseWriter, r *http.Request) {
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
	report, err := s.Results.Allocation(r.Context(), p.ID, q.snapshotID, q.comparisonID, q.filter)
	if s.resultsError(w, r, err) {
		return
	}
	if wantsCSV(r) {
		query := r.URL.Query()
		table, ok := views.AllocationCSV(report, query.Get("question"), query.Get("table"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.writeCSV(w, r, table)
		return
	}
	s.render(w, r, views.AllocationResults(s.shell(r, p, views.SectionResults), report))
}

func (s *server) driversResults(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := s.currentPerson(r)
	if p == nil {
		http.Redirect(w, r, signInURL("/login", r.URL.Path), http.StatusSeeOther)
		return
	}
	q, ok := s.parseResultsQuery(w, r)
	if !ok {
		return
	}
	report, err := s.Results.Drivers(r.Context(), p.ID, q.snapshotID, q.comparisonID, q.filter)
	if s.resultsError(w, r, err) {
		return
	}

	query := r.URL.Query()
	column := query.Get("sort")
	switch column {
	case "driver", "score", "responses", "rank", "comments":
	default:
		column = "driver"
	}
	direction := "asc"
	if query.Get("direction") == "desc" {
		direction = "desc"
	}
	slices.SortStableFunc(report.Drivers, func(a, b results.Driver) int {
		x, haveA := driverSortValue(a, column)
		y, haveB := driverSortValue(b, column)
		if haveA != haveB {
			if haveA {
				return -1
			}
			return 1
		}
		order := cmp.Compare(x, y)
		if column == "driver" {
			order = cmp.Compare(a.Name, b.Name)
		} else if order == 0 {
			return cmp.Compare(a.Name, b.Name)
		}
		if direction == "desc" {
			return -order
		}
		return order
	})
	if wantsCSV(r) {
		if report.SnapshotID == 0 {
			http.NotFound(w, r)
			return
		}
		s.writeCSV(w, r, views.DriversCSV(report))
		return
	}
	s.render(w, r, views.DriversResults(s.shell(r, p, views.SectionResults), report, column, direction))
}

func driverSortValue(driver results.Driver, column string) (float64, bool) {
	switch column {
	case "score", "responses":
		if driver.Score != nil {
			if column == "score" {
				return driver.Score.Value, true
			}
			return float64(driver.Score.SampleSize), true
		}
	case "rank", "comments":
		if driver.Votes != nil {
			if column == "comments" {
				return float64(driver.Votes.CommentCount), true
			}
			if driver.Votes.Rank > 0 {
				return float64(driver.Votes.Rank), true
			}
		}
	}
	return 0, false
}

func (s *server) driverDetail(w http.ResponseWriter, r *http.Request) {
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
	tab := r.PathValue("tab")
	if !slices.ContainsFunc(views.DriverTabs, func(t struct{ Slug, Label string }) bool { return t.Slug == tab }) {
		http.NotFound(w, r)
		return
	}
	detail, err := s.Results.Driver(r.Context(), p.ID, q.snapshotID, r.PathValue("key"))
	switch {
	case errors.Is(err, results.ErrSignInRequired):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case errors.Is(err, results.ErrNotPublished), errors.Is(err, results.ErrDriverNotFound):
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
		s.writeCSV(w, r, views.DriverBreakdownsCSV(detail))
		return
	}
	plan := views.DriverPlan{Filter: q.filter}
	if tab == "" {
		plan, ok = s.driverPlan(w, r, p.ID, detail, q.filter)
		if !ok {
			return
		}
	} else if r.URL.Query().Get("format") == "markdown" {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, views.DriverDetail(s.shell(r, p, views.SectionResults), detail, tab, plan))
}

func (s *server) workflowsResults(w http.ResponseWriter, r *http.Request) {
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
	report, err := s.Results.Workflows(r.Context(), p.ID, q.snapshotID, q.comparisonID, q.filter)
	if s.resultsError(w, r, err) {
		return
	}
	if wantsCSV(r) {
		if report.SnapshotID == 0 {
			http.NotFound(w, r)
			return
		}
		s.writeCSV(w, r, views.WorkflowsCSV(report))
		return
	}
	s.render(w, r, views.WorkflowsResults(s.shell(r, p, views.SectionResults), report))
}

func detailOrigin(r *http.Request) views.DetailOrigin {
	query := r.URL.Query()
	comparison, _ := strconv.Atoi(query.Get("return_compare"))
	return views.DetailOrigin{Filter: query.Get("return_filter"), Comparison: comparison}
}

func (s *server) workflowDetail(w http.ResponseWriter, r *http.Request) {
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
	if !slices.ContainsFunc(views.WorkflowTabs, func(t struct{ Slug, Label string }) bool { return t.Slug == tab }) {
		http.NotFound(w, r)
		return
	}
	detail, err := s.Results.Workflow(r.Context(), p.ID, snapshotID, r.PathValue("key"))
	switch {
	case errors.Is(err, results.ErrSignInRequired):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case errors.Is(err, results.ErrNotPublished), errors.Is(err, results.ErrWorkflowNotFound):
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
		s.writeCSV(w, r, views.WorkflowBreakdownsCSV(detail))
		return
	}
	s.render(w, r, views.WorkflowDetail(s.shell(r, p, views.SectionResults), detail, tab, detailOrigin(r)))
}
