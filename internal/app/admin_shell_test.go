package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

// currentSections lists the sections a page's shell marks as current, in
// the sidebar and in the drawer.
func currentSections(t *testing.T, body string) (sidebar, drawer []string) {
	t.Helper()
	nav := parseShell(t, body)
	for _, l := range nav.Sidebar {
		if l.Current {
			sidebar = append(sidebar, l.Label)
		}
	}
	for _, l := range nav.Drawer {
		if l.Current {
			drawer = append(drawer, l.Label)
		}
	}
	return sidebar, drawer
}

// homeLinks lists the links on a page whose text is "Home" or "← Home".
func homeLinks(t *testing.T, body string) []string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" && strings.Trim(text(n), "← \t\n") == "Home" {
			out = append(out, attr(n, "href"))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

func TestAdminPagesAreOnTheAppShell(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	team := createTeam(t, adm, "Shell test Team", "")
	person := "/admin/people/" + seed.People[0].SlackUserID

	pages := []struct {
		name    string
		res     *apptest.Response
		status  int
		current string
	}{
		{"Teams", adm.Get("/admin/teams"), http.StatusOK, "Teams"},
		{"Team", adm.Get(team), http.StatusOK, "Teams"},
		{"Team not found", adm.Get("/admin/teams/999999"), http.StatusNotFound, "Teams"},
		{"Team CSV import", adm.UploadCSV("/admin/teams/import", "email,team,parent_team,is_lead\n,Shell CSV Team,,\n"), http.StatusOK, "Teams"},
		{"People", adm.Get("/admin/people"), http.StatusOK, "People"},
		{"Person", adm.Get(person), http.StatusOK, "People"},
		{"Person not found", adm.Get("/admin/people/UNKNOWN"), http.StatusNotFound, "People"},
		{"Audit log", adm.Get("/admin/audit"), http.StatusOK, "Audit log"},
	}
	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			if p.res.Status != p.status {
				t.Fatalf("status %d, want %d: %s", p.res.Status, p.status, p.res.Body)
			}
			sidebar, drawer := currentSections(t, p.res.Body)
			want := []string{p.current}
			if !slices.Equal(sidebar, want) || !slices.Equal(drawer, want) {
				t.Errorf("current sections: sidebar %v, drawer %v; want %v", sidebar, drawer, want)
			}
			if links := homeLinks(t, p.res.Body); len(links) > 0 {
				t.Errorf("page has Home links to %v", links)
			}
		})
	}
}
