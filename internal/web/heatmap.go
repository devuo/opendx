package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) heatmapResults(w http.ResponseWriter, r *http.Request) {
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
	query := r.URL.Query()
	metric := results.HeatmapMetric(query.Get("metric"))
	if metric == "" {
		metric = results.HeatmapDrivers
	}
	report, err := s.Results.Heatmap(r.Context(), p.ID, q.snapshotID, q.comparisonID, metric, query.Get("by"))
	if errors.Is(err, results.ErrInvalidHeatmap) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.resultsError(w, r, err) {
		return
	}
	if wantsCSV(r) {
		if report.SnapshotID == 0 {
			http.NotFound(w, r)
			return
		}
		s.writeCSV(w, r, views.HeatmapCSV(report))
		return
	}

	expanded := make(map[int]bool)
	for _, value := range query["expand"] {
		if id, err := strconv.Atoi(value); err == nil && id > 0 {
			expanded[id] = true
		}
	}
	s.render(w, r, views.HeatmapResults(s.shell(r, p, views.SectionResults), report, expanded))
}
