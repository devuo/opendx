package web

import (
	"net/http"
	"slices"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) previewSnapshot(w http.ResponseWriter, r *http.Request, _ *ent.Person) {
	w.Header().Set("Cache-Control", "no-store")
	step := r.URL.Query().Get("step")
	var ratings map[string][]string
	// Only the Driver ratings are needed, to group the Votes on the next page.
	if r.Method == http.MethodPost && step == "ratings" {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		ratings = surveyFields(r, "driver:")
	}
	progress, err := s.Survey.PreviewProgress(r.Context(), ratings)
	if err != nil {
		s.surveyError(w, r, err)
		return
	}
	steps := progress.Steps()
	if r.Method == http.MethodPost {
		index := slices.Index(steps, step)
		switch {
		case step == "finish":
			progress.Done = true
		case index >= 0 && index+1 < len(steps):
			step = steps[index+1]
		default:
			http.NotFound(w, r)
			return
		}
	} else if !slices.Contains(steps, step) {
		step = steps[0]
	}
	s.render(w, r, views.TakeSurvey(s.currentShell(r, views.SectionSnapshot), views.PreviewSnapshotURL, progress, step, "", nil, nil, nil, nil, nil, nil, views.CSATAnswers{}))
}
