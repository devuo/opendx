package web

import (
	"net/http"
	"strconv"

	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) attrition(w http.ResponseWriter, r *http.Request) {
	p := s.currentPerson(r)
	if p == nil {
		s.renderStatus(w, r, http.StatusForbidden, views.SignInRequired())
		return
	}

	query := r.URL.Query()
	months := 3
	if value := query.Get("months"); value != "" {
		switch value {
		case "3", "6", "12":
			months, _ = strconv.Atoi(value)
		default:
			http.Error(w, "choose 3, 6 or 12 months", http.StatusBadRequest)
			return
		}
	}

	grouping := query.Get("grouping")
	switch grouping {
	case "", "monthly":
		grouping = "monthly"
	case "quarterly":
	default:
		http.Error(w, "choose monthly or quarterly grouping", http.StatusBadRequest)
		return
	}

	report, err := s.People.Attrition(r.Context(), months, grouping == "quarterly")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, views.Attrition(s.shell(r, p, views.SectionOrganization), report, months, grouping))
}
