package web

import (
	"io"
	"net/http"

	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/web/views"
)

// Driver detail charts are organization-wide. Resolve filtered baselines
// with the same service as the Drivers table, including suppression.
func (s *server) driverPlan(w http.ResponseWriter, r *http.Request, personID int, d results.DriverDetail, filter string) (views.DriverPlan, bool) {
	plan := views.DriverPlan{Filter: filter, Score: d.Score}
	if filter != "" {
		report, err := s.Results.Drivers(r.Context(), personID, d.Snapshot.ID, 0, filter)
		if s.resultsError(w, r, err) {
			return views.DriverPlan{}, false
		}
		plan.Score = nil
		for _, driver := range report.Drivers {
			if driver.Key == d.Key {
				plan.Score = driver.Score
				break
			}
		}
	}
	if r.URL.Query().Get("format") != "markdown" {
		return plan, true
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=opendx-driver-plan.md")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, plan.Markdown(d.Snapshot, d.Name))
	return plan, false
}
