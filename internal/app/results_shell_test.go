package app_test

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

// resultsPages are every Results page of the seeded app: the tabs and one
// detail page of each kind that has them.
func resultsPages(t *testing.T, c *apptest.Client) []string {
	t.Helper()
	pages := []string{"/results/summary", "/results", "/results/workflows", "/results/csat", "/results/allocation", "/results/heatmap"}
	for _, list := range []struct{ path, kind string }{
		{"/results", "drivers"}, {"/results/workflows", "workflows"}, {"/results/csat", "csat"},
	} {
		m := regexp.MustCompile(`href="(/results/[0-9]+/` + list.kind + `/[a-z0-9_]+)"`).FindStringSubmatch(c.Get(list.path).Body)
		if m == nil {
			t.Fatalf("%s links to no %s detail page", list.path, list.kind)
		}
		pages = append(pages, m[1], m[1]+"/breakdowns")
	}
	return pages
}

func TestResultsPagesUseTheAppShell(t *testing.T) {
	h := apptest.New(t)
	member := h.Client()
	member.LoginAs(activePerson(t, false).SlackUserID)
	for name, c := range map[string]*apptest.Client{"Admin": admin(t, h), "member": member} {
		for _, path := range resultsPages(t, c) {
			res := c.Get(path)
			if res.Status != http.StatusOK {
				t.Errorf("%s GET %s: status %d", name, path, res.Status)
				continue
			}
			nav := parseShell(t, res.Body)
			if len(nav.Sidebar) == 0 || len(nav.Drawer) == 0 || nav.MenuButton == nil {
				t.Errorf("%s GET %s: not on the app shell", name, path)
				continue
			}
			for _, links := range [][]navLink{nav.Sidebar, nav.Drawer} {
				var current []string
				for _, l := range links {
					if l.Current {
						current = append(current, l.Label)
					}
				}
				if !slices.Equal(current, []string{"Results"}) {
					t.Errorf("%s GET %s: current sections = %v, want [Results]", name, path, current)
				}
			}
			if got := adminNavShown(t, res.Body); got != (name == "Admin") {
				t.Errorf("%s GET %s: Manage group shown = %v", name, path, got)
			}
			doc, err := html.Parse(strings.NewReader(res.Body))
			if err != nil {
				t.Fatal(err)
			}
			if home := find(doc, func(n *html.Node) bool {
				return n.Data == "a" && strings.TrimSpace(text(n)) == "Home"
			}); home != nil {
				t.Errorf("%s GET %s: still has a Home link to %q", name, path, attr(home, "href"))
			}
		}
	}
}

// mainContent is the page inside the app shell, without the navigation
// that names the Viewer and the Organization.
func mainContent(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<main id="main"`)
	end := strings.LastIndex(body, "</main>")
	if start < 0 || end < start {
		t.Fatal("page has no main content")
	}
	return body[start:end]
}

// resultsTabs are the Results tab links: label, href and aria-current.
func resultsTabs(t *testing.T, body string) [][3]string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	nav := find(doc, func(n *html.Node) bool { return n.Data == "nav" && attr(n, "aria-label") == "Results" })
	if nav == nil {
		t.Fatal("no Results tabs")
	}
	var tabs [][3]string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			tabs = append(tabs, [3]string{strings.TrimSpace(text(n)), attr(n, "href"), attr(n, "aria-current")})
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(nav)
	return tabs
}

func TestResultsSummaryTab(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	res := c.Get("/results/summary")
	if res.Status != http.StatusOK {
		t.Fatalf("GET /results/summary: status %d", res.Status)
	}
	tabs := resultsTabs(t, res.Body)
	var labels []string
	for _, tab := range tabs {
		labels = append(labels, tab[0])
	}
	if want := []string{"Summary", "Drivers", "Workflows", "CSAT", "Allocation", "Heatmap"}; !slices.Equal(labels, want) {
		t.Errorf("Results tabs = %v, want %v", labels, want)
	}
	if !regexp.MustCompile(`^/results/[0-9]+/summary(\?.*)?$`).MatchString(tabs[0][1]) {
		t.Errorf("Summary tab links to %q", tabs[0][1])
	}
	for _, tab := range tabs {
		if (tab[2] == "page") != (tab[0] == "Summary") {
			t.Errorf("tab %s aria-current = %q", tab[0], tab[2])
		}
	}
	if id := regexp.MustCompile(`/results/([0-9]+)/summary`).FindStringSubmatch(tabs[0][1]); id == nil {
		t.Fatal("no Snapshot in the Summary tab link")
	} else if got := c.Get("/results/" + id[1] + "/summary?filter=team%3A1"); got.Status != http.StatusOK {
		t.Errorf("Summary of Snapshot %s: status %d", id[1], got.Status)
	}
	if nav := parseShell(t, res.Body); !slices.ContainsFunc(nav.Sidebar, func(l navLink) bool { return l.Label == "Results" && l.Href == "/results/summary" }) {
		t.Errorf("sidebar's Results doesn't open Summary: %v", nav.Sidebar)
	}
}

func TestOldResultsOverviewLinksRedirectToSummary(t *testing.T) {
	h := apptest.New(t)
	signedIn := h.Client()
	signedIn.LoginAs(seed.People[1].SlackUserID)
	for name, c := range map[string]*apptest.Client{"signed in": signedIn, "signed out": h.Client()} {
		for from, to := range map[string]string{
			"/results/overview":                             "/results/summary",
			"/results/overview?filter=team%3A1&compare=2":   "/results/summary?filter=team%3A1&compare=2",
			"/results/3/overview":                           "/results/3/summary",
			"/results/3/overview?compare=1&filter=hr%3ALvl": "/results/3/summary?compare=1&filter=hr%3ALvl",
		} {
			res := c.Get(from)
			if res.Status != http.StatusMovedPermanently || res.Header.Get("Location") != to {
				t.Errorf("%s GET %s: %d → %q, want 301 → %q", name, from, res.Status, res.Header.Get("Location"), to)
			}
		}
	}
}

func TestOverviewAllResultsLandsOnSummary(t *testing.T) {
	h := apptest.New(t)
	member := h.Client()
	member.LoginAs(activePerson(t, false).SlackUserID)
	for name, c := range map[string]*apptest.Client{"Admin": admin(t, h), "member": member} {
		doc, err := html.Parse(strings.NewReader(c.Get("/").Body))
		if err != nil {
			t.Fatal(err)
		}
		link := find(doc, func(n *html.Node) bool {
			return n.Data == "a" && strings.HasPrefix(strings.TrimSpace(text(n)), "All results")
		})
		if link == nil {
			t.Fatalf("%s Overview has no All results link", name)
		}
		if href := attr(link, "href"); href != "/results/summary" {
			t.Errorf("%s Overview's All results links to %q, want /results/summary", name, href)
		} else if res := c.Get(href); res.Status != http.StatusOK || resultsTabs(t, res.Body)[0][0] != "Summary" {
			t.Errorf("%s All results: status %d, not Summary", name, res.Status)
		}
	}
}
