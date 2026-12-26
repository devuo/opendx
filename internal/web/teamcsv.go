package web

import (
	"bytes"
	"net/http"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) importTeamCSV(w http.ResponseWriter, r *http.Request, admin *ent.Person) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	file, _, err := r.FormFile("csv")
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if err != nil {
		s.renderStatus(w, r, http.StatusBadRequest, views.ErrorPage(s.shell(r, admin, views.SectionTeams), "Could not read CSV upload", "Choose a CSV file up to 2 MB.", "/admin/teams"))
		return
	}
	defer file.Close()
	report, err := s.People.ImportTeamCSV(r.Context(), file)
	if err != nil {
		s.refuse(w, r, admin, err, "/admin/teams")
		return
	}
	audit.AddDetails(r.Context(), report.Changes...)
	s.render(w, r, views.TeamCSVReport(s.shell(r, admin, views.SectionTeams), report))
}

func (s *server) exportTeamCSV(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	var output bytes.Buffer
	if err := s.People.ExportTeamCSV(r.Context(), &output); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="teams.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := output.WriteTo(w); err != nil {
		s.Logger.ErrorContext(r.Context(), "send Team CSV", "error", err)
	}
}
