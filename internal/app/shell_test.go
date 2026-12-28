package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/oauth2"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

// manageSections are the Manage group of the app shell, in order.
var manageSections = []navLink{
	{Label: "Snapshot", Href: "/settings/snapshot"},
	{Label: "Questions", Href: "/settings/questions"},
	{Label: "Teams", Href: "/admin/teams"},
	{Label: "People", Href: "/admin/people"},
	{Label: "Audit log", Href: "/admin/audit"},
}

// everyoneSections are the sections every signed-in Person sees.
var everyoneSections = []string{"Overview", "Results", "Organization"}

type navLink struct {
	Label, Href, Group string
	Current            bool
}

// shellNav is the app shell's navigation as a browser shows it: the
// desktop sidebar and the mobile drawer.
type shellNav struct {
	Sidebar, Drawer []navLink
	// MenuButton is the mobile menu button that opens the drawer.
	MenuButton *html.Node
	// DrawerText is all the text in the drawer.
	DrawerText string
}

func parseShell(t *testing.T, body string) shellNav {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var out shellNav
	if n := byID(doc, "app-sidebar"); n != nil {
		out.Sidebar = navLinks(n)
	}
	if n := byID(doc, "app-drawer"); n != nil {
		out.Drawer = navLinks(n)
		out.DrawerText = strings.Join(strings.Fields(text(n)), " ")
	}
	out.MenuButton = find(doc, func(n *html.Node) bool {
		return n.Data == "button" && attr(n, "aria-controls") == "app-drawer"
	})
	return out
}

func navLinks(root *html.Node) []navLink {
	var out []navLink
	var walk func(n *html.Node, inNav bool, group string)
	walk = func(n *html.Node, inNav bool, group string) {
		if n.Type == html.ElementNode {
			if n.Data == "nav" {
				inNav = true
			}
			if attr(n, "role") == "group" {
				group = attr(n, "aria-label")
			}
			if inNav && n.Data == "a" {
				out = append(out, navLink{
					Label:   strings.Join(strings.Fields(text(n)), " "),
					Href:    attr(n, "href"),
					Group:   group,
					Current: attr(n, "aria-current") == "page",
				})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inNav, group)
		}
	}
	walk(root, false, "")
	return out
}

func byID(root *html.Node, id string) *html.Node {
	return find(root, func(n *html.Node) bool { return attr(n, "id") == id })
}

func find(n *html.Node, match func(*html.Node) bool) *html.Node {
	if n.Type == html.ElementNode && match(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := find(c, match); found != nil {
			return found
		}
	}
	return nil
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func text(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(" " + text(c))
	}
	return b.String()
}

func labels(links []navLink, group string) []string {
	var out []string
	for _, l := range links {
		if l.Group == group {
			out = append(out, l.Label)
		}
	}
	return out
}

func manageLabels() []string {
	var out []string
	for _, l := range manageSections {
		out = append(out, l.Label)
	}
	return out
}

// adminNavShown reports whether a page's shell offers the Manage group,
// in the sidebar or the drawer.
func adminNavShown(t *testing.T, body string) bool {
	t.Helper()
	nav := parseShell(t, body)
	return len(labels(nav.Sidebar, "Manage")) > 0 || len(labels(nav.Drawer, "Manage")) > 0
}

// navHas reports whether the shell's sidebar links to href.
func navHas(t *testing.T, body, href string) bool {
	t.Helper()
	return slices.ContainsFunc(parseShell(t, body).Sidebar, func(l navLink) bool { return l.Href == href })
}

func TestShellShowsTheManageGroupOnlyToAdmins(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	member := h.Client()
	member.LoginAs(activePerson(t, false).SlackUserID)

	nav := parseShell(t, adm.Get("/").Body)
	for _, links := range [][]navLink{nav.Sidebar, nav.Drawer} {
		if got := labels(links, ""); !slices.Equal(got, everyoneSections) {
			t.Errorf("Admin sections = %v, want %v", got, everyoneSections)
		}
		if got := labels(links, "Manage"); !slices.Equal(got, manageLabels()) {
			t.Errorf("Admin Manage group = %v, want %v", got, manageLabels())
		}
		for _, want := range manageSections {
			if !slices.ContainsFunc(links, func(l navLink) bool { return l.Label == want.Label && l.Href == want.Href }) {
				t.Errorf("Manage group has no %s → %s", want.Label, want.Href)
			}
		}
	}

	body := member.Get("/").Body
	nav = parseShell(t, body)
	if got := labels(nav.Sidebar, ""); !slices.Equal(got, everyoneSections) {
		t.Errorf("non-Admin sections = %v, want %v", got, everyoneSections)
	}
	if adminNavShown(t, body) {
		t.Error("non-Admin sees the Manage group")
	}
	for _, l := range manageSections {
		if strings.Contains(body, `href="`+l.Href+`"`) {
			t.Errorf("non-Admin Overview links to %s", l.Href)
		}
	}
}

func TestShellMarksTheCurrentSection(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	nav := parseShell(t, adm.Get("/").Body)
	for _, links := range [][]navLink{nav.Sidebar, nav.Drawer} {
		var current []string
		for _, l := range links {
			if l.Current {
				current = append(current, l.Label)
			}
		}
		if !slices.Equal(current, []string{"Overview"}) {
			t.Errorf("current sections = %v, want [Overview]", current)
		}
	}
}

func TestShellMenuButtonOpensADrawerWithEverySection(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	who := seed.People[0]
	nav := parseShell(t, adm.Get("/").Body)
	if nav.MenuButton == nil {
		t.Fatal("no menu button controls the drawer")
	}
	if attr(nav.MenuButton, "aria-expanded") != "false" || !strings.Contains(text(nav.MenuButton), "Menu") {
		t.Errorf("menu button isn't a collapsed, labelled toggle: %v", nav.MenuButton.Attr)
	}
	want := append(append([]string(nil), everyoneSections...), manageLabels()...)
	var got []string
	for _, l := range nav.Drawer {
		got = append(got, l.Label)
	}
	if !slices.Equal(got, want) {
		t.Errorf("drawer sections = %v, want %v", got, want)
	}
	for _, s := range []string{who.Name, "Sign out"} {
		if !strings.Contains(nav.DrawerText, s) {
			t.Errorf("drawer is missing %q: %s", s, nav.DrawerText)
		}
	}
}

func TestManageRoutesRefuseNonAdmins(t *testing.T) {
	h := apptest.New(t)
	member := h.Client()
	member.LoginAs(activePerson(t, false).SlackUserID)
	signedOut := h.Client()
	for _, l := range manageSections {
		if res := member.Get(l.Href); res.Status != http.StatusForbidden {
			t.Errorf("non-Admin GET %s: status %d, want 403", l.Href, res.Status)
		}
		if res := signedOut.Get(l.Href); res.Status != http.StatusForbidden || !strings.Contains(res.Body, `href="/login"`) {
			t.Errorf("signed-out GET %s: status %d, want 403 with a sign-in link", l.Href, res.Status)
		}
	}
}

func TestSignedInPagesAreNotStored(t *testing.T) {
	h := apptest.New(t)
	adm := admin(t, h)
	member := h.Client()
	member.LoginAs(activePerson(t, false).SlackUserID)
	for _, c := range []*apptest.Client{adm, member} {
		for _, path := range []string{"/", "/results/summary", "/organization/attrition", "/admin/people", "/settings/snapshot"} {
			if res := c.Get(path); res.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("GET %s (status %d): Cache-Control = %q, want no-store", path, res.Status, res.Header.Get("Cache-Control"))
			}
		}
	}
	// "/" is Overview when signed in and the sign-in page when not, so neither
	// version may be reused for the other.
	if res := h.Client().Get("/"); res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("signed-out GET /: Cache-Control = %q, want no-store", res.Header.Get("Cache-Control"))
	}
	if res := adm.Get("/static/app.css"); res.Header.Get("Cache-Control") == "no-store" {
		t.Error("static files aren't cacheable when signed in")
	}
}

func TestSignedOutPagesCarryTheBrandHeader(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	pages := map[string]string{
		"sign in":          c.Get("/login").Body,
		"sign in required": c.Get("/admin/people").Body,
		"dev login":        c.Get("/dev/login").Body,
		"signed-out home":  c.Get("/").Body,
	}

	cfg := registerOAuthClient(t, h, "Assistant", "https://client.example/callback")
	authURL := cfg.AuthCodeURL("s1", oauth2.S256ChallengeOption(oauth2.GenerateVerifier()))
	page, redirect, err := h.Client().OpenAuthorization(authURL, slackIdentity(activePerson(t, false)))
	if err != nil || page == nil {
		t.Fatalf("no consent page (redirected to %v, %v)", redirect, err)
	}
	pages["MCP consent"] = page.Body

	for name, body := range pages {
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		header := byID(doc, "brand-header")
		if header == nil || header.Data != "header" {
			t.Errorf("%s page has no brand header", name)
			continue
		}
		home := find(header, func(n *html.Node) bool { return n.Data == "a" && attr(n, "href") == "/" })
		if home == nil || !strings.Contains(text(home), "OpenDX") {
			t.Errorf("%s page's brand header doesn't link to OpenDX", name)
		}
		if byID(doc, "app-sidebar") != nil || byID(doc, "app-drawer") != nil {
			t.Errorf("%s page has the app shell's navigation", name)
		}
	}
}

func TestAccessPagesKeepBrandAndReturnAction(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(activePerson(t, false).SlackUserID)
	for _, tc := range []struct {
		path, href string
		status     int
	}{
		{"/survey", "/", 404}, {"/survey/999", "/", 404}, {"/results/999", "/results/summary", 404}, {"/admin/people", "/", 403},
	} {
		res := c.Get(tc.path)
		doc, err := html.Parse(strings.NewReader(res.Body))
		if err != nil {
			t.Fatal(err)
		}
		main := byID(doc, "main")
		if res.Status != tc.status || byID(doc, "brand-header") == nil || main == nil || find(main, func(n *html.Node) bool { return n.Data == "h1" }) == nil || find(main, func(n *html.Node) bool { return n.Data == "a" && attr(n, "href") == tc.href }) == nil {
			t.Errorf("%s: expected %d with brand, heading and action to %s, got %d", tc.path, tc.status, tc.href, res.Status)
		}
	}
}
