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

// mainLinksTo reports whether the page's content, outside the shell's
// navigation, links to href.
func mainLinksTo(t *testing.T, body, href string) bool {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	main := byID(doc, "main")
	if main == nil {
		t.Fatal("page has no main content")
	}
	return find(main, func(n *html.Node) bool { return n.Data == "a" && attr(n, "href") == href }) != nil
}

var linkTo = func(prefix string) *regexp.Regexp {
	return regexp.MustCompile(`href="(` + regexp.QuoteMeta(prefix) + `[^"]*)"`)
}

func TestSettingsAndOrganizationPagesUseTheShell(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)

	library := adm.Get("/settings/questions").Body
	question := linkTo("/settings/questions/driver/").FindStringSubmatch(library)
	if question == nil {
		t.Fatal("Question library links to no Driver")
	}
	audience := regexp.MustCompile(`href="(/settings/snapshot/csat/[^"/]+/audience)"`).FindStringSubmatch(adm.Get(snapshotSettings).Body)
	if audience == nil {
		t.Fatal("Snapshot settings links to no CSAT Audience")
	}

	pages := []struct{ path, current string }{
		{snapshotSettings, "Snapshot"},
		{snapshotSettings + "/preview", "Snapshot"},
		{snapshotSettings + "/nudges", "Snapshot"},
		{snapshotSettings + "/attributes", "Snapshot"},
		{audience[1], "Snapshot"},
		{"/settings/questions", "Questions"},
		{"/settings/questions/new-driver", "Questions"},
		{"/settings/questions/new-workflow", "Questions"},
		{question[1], "Questions"},
		{"/organization/attrition", "Organization"},
	}
	for _, p := range pages {
		res := adm.Get(p.path)
		if res.Status != http.StatusOK {
			t.Errorf("GET %s: status %d", p.path, res.Status)
			continue
		}
		sidebar, drawer := currentSections(t, res.Body)
		if want := []string{p.current}; !slices.Equal(sidebar, want) || !slices.Equal(drawer, want) {
			t.Errorf("GET %s: current sections = %v (sidebar), %v (drawer), want [%s]", p.path, sidebar, drawer, p.current)
		}
		if links := homeLinks(t, res.Body); len(links) > 0 {
			t.Errorf("GET %s: Home links remain: %v", p.path, links)
		}
	}

	member := h.Client()
	member.LoginAs(activePerson(t, false).SlackUserID)
	body := member.Get("/organization/attrition").Body
	if sidebar, drawer := currentSections(t, body); !slices.Equal(sidebar, []string{"Organization"}) || !slices.Equal(drawer, []string{"Organization"}) {
		t.Errorf("non-Admin Organization: current sections = %v (sidebar), %v (drawer), want [Organization]", sidebar, drawer)
	}
	if adminNavShown(t, body) {
		t.Error("non-Admin Organization shows the Manage group")
	}
}

func TestNudgesAndPreviewLeadBackToSnapshot(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	for _, path := range []string{snapshotSettings + "/nudges", snapshotSettings + "/preview"} {
		if !mainLinksTo(t, adm.Get(path).Body, snapshotSettings) {
			t.Errorf("%s has no way back to Snapshot settings", path)
		}
	}
}

func TestSurveyIsAFocusedPageThatLeadsToOverview(t *testing.T) {
	h := apptest.New(t)
	scheduleAndOpen(t, h, admin(t, h))
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	focused := func(name, body string) {
		t.Helper()
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if byID(doc, "brand-header") == nil {
			t.Errorf("%s has no brand header", name)
		}
		if byID(doc, "app-sidebar") != nil || byID(doc, "app-drawer") != nil {
			t.Errorf("%s has the app shell's navigation", name)
		}
	}
	path := surveyPath(t, c)
	focused("survey", c.Get(path).Body)

	finish, answers := prepareResponse(t, c)
	if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("finishing survey: %d %s", res.Status, res.Body)
	}
	done := c.Get(path).Body
	if !strings.Contains(done, "Your Response was recorded") {
		t.Fatalf("no completion confirmation: %s", done)
	}
	focused("finished survey", done)
	doc, err := html.Parse(strings.NewReader(done))
	if err != nil {
		t.Fatal(err)
	}
	link := find(byID(doc, "main"), func(n *html.Node) bool {
		return n.Data == "a" && strings.TrimSpace(text(n)) == "Go to OpenDX"
	})
	if link == nil || attr(link, "href") != "/" {
		t.Errorf("finished survey has no \"Go to OpenDX\" link to Overview")
	}
	if links := homeLinks(t, done); len(links) > 0 {
		t.Errorf("finished survey still links Home: %v", links)
	}
}

func TestSettingsTabsIdentifyCurrentPage(t *testing.T) {
	adm := admin(t, apptest.New(t))
	paths := []string{snapshotSettings, snapshotSettings + "/nudges", snapshotSettings + "/attributes", "/settings/questions"}
	for _, path := range paths {
		doc, err := html.Parse(strings.NewReader(adm.Get(path).Body))
		if err != nil {
			t.Fatal(err)
		}
		nav := find(byID(doc, "main"), func(n *html.Node) bool { return n.Data == "nav" && attr(n, "aria-label") == "Snapshot settings" })
		if nav == nil {
			t.Errorf("%s missing Snapshot settings navigation", path)
			continue
		}
		for _, dest := range paths {
			link := find(nav, func(n *html.Node) bool { return n.Data == "a" && attr(n, "href") == dest })
			if link == nil || (attr(link, "aria-current") == "page") != (path == dest) {
				t.Errorf("%s missing or incorrectly marked tab %s", path, dest)
			}
		}
	}
}
