package web

import (
	"encoding/csv"
	"mime"
	"net/http"

	"github.com/devuo/opendx/internal/web/views"
)

// wantsCSV says whether a results request asks for its table as CSV.
func wantsCSV(r *http.Request) bool {
	return r.URL.Query().Get("format") == "csv"
}

func (s *server) writeCSV(w http.ResponseWriter, r *http.Request, table views.CSVTable) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": table.Name + ".csv"}))
	out := csv.NewWriter(w)
	if err := out.WriteAll(table.Records); err != nil {
		s.Logger.ErrorContext(r.Context(), "write results CSV", "error", err)
	}
}
