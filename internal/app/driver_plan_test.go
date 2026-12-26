package app_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/seed"
)

func TestDriverPlanDownload(t *testing.T) {
	h, ids := driverDetailFixture(t)
	c := h.Client()
	c.LoginAs(seed.People[8].SlackUserID)
	base := "/results/" + ids[2] + "/drivers/documentation"
	link := regexp.MustCompile(`href="([^"]+)" download data-driver-plan`)
	for _, tc := range []struct{ filter, scope, baseline string }{
		{"", "Organization", "50.0% · 10 applicable ratings"},
		{"team:2", "Selected Team", "100.0% · 3 applicable ratings"},
		{"team:3", "Selected Team", "Hidden"},
		{"hr:Level:Senior", "Selected Attribute", "Hidden"},
	} {
		q := url.Values{}
		if tc.filter != "" {
			q.Set("filter", tc.filter)
		}
		detail := base
		if tc.filter != "" {
			detail += "?" + q.Encode()
		}
		list := c.Get("/results/" + ids[2] + "?" + q.Encode())
		if !strings.Contains(list.Body, `href="`+detail+`"`) {
			t.Fatalf("Drivers list lost scope %q", tc.filter)
		}
		page := c.Get(detail)
		if !strings.Contains(page.Body, tc.scope+" · "+tc.baseline) {
			t.Errorf("missing baseline on detail for %q", tc.filter)
		}
		match := link.FindStringSubmatch(page.Body)
		if len(match) != 2 {
			t.Fatalf("missing plan download for %q: %d", tc.filter, page.Status)
		}
		q.Set("format", "markdown")
		path := html.UnescapeString(match[1])
		if path != base+"?"+q.Encode() {
			t.Fatalf("link %q lost scope %q", path, tc.filter)
		}
		res := c.Get(path)
		if res.Status != http.StatusOK || res.Header.Get("Content-Type") != "text/markdown; charset=utf-8" || res.Header.Get("Content-Disposition") != "attachment; filename=opendx-driver-plan.md" || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unexpected download: %d %v", res.Status, res.Header)
		}
		for _, want := range []string{"Documentation", "2026-11-02", tc.scope, tc.baseline, "Accountable role", "Next review"} {
			if !strings.Contains(res.Body, want) {
				t.Errorf("filter %q: missing %s in %s", tc.filter, want, res.Body)
			}
		}
		for _, forbidden := range []string{"Search is slow", "Product docs are thin", seed.People[7].Name, "Level", "Senior", "Comment", "When I work on"} {
			if strings.Contains(res.Body, forbidden) {
				t.Errorf("export includes %q", forbidden)
			}
		}
		if tc.baseline == "Hidden" && (strings.Contains(res.Body, "%") || strings.Contains(res.Body, "applicable ratings")) {
			t.Errorf("small group exposed: %s", res.Body)
		}
	}
	for _, query := range []string{"filter=invalid", "filter=team:2&filter=team:3"} {
		if res := c.Get(base + "?format=markdown&" + query); res.Status != http.StatusBadRequest {
			t.Errorf("%s returned %d", query, res.Status)
		}
	}
	if res := h.Client().Get(base + "?format=markdown"); res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login" || res.Header.Get("Content-Disposition") != "" {
		t.Errorf("signed out: %d", res.Status)
	}
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	id := strings.TrimSuffix(strings.TrimPrefix(snapshotClosePath(t, a), snapshotSettings+"/"), "/close")
	if res := a.Get("/results/" + id + "/drivers/documentation?format=markdown"); res.Status != http.StatusNotFound {
		t.Errorf("Open Snapshot: %d", res.Status)
	}
}

func TestDriverPlanSanitizesCustomName(t *testing.T) {
	h := apptest.New(t)
	driver := documentationDriver
	driver.Name = "Documentation\n# [test](https://example.org) <img src=x> @everyone"
	ids := publishWorkflowHistory(t, h, []workflowSnapshot{{sendDate: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), questions: []schema.SnapshotQuestion{driver}}})
	res := admin(t, h).Get("/results/" + ids[0] + "/drivers/documentation?format=markdown")
	if res.Status != http.StatusOK || !strings.Contains(res.Body, "Documentation") {
		t.Fatalf("unexpected result %d", res.Status)
	}
	for _, s := range []string{"https://", "example.org", "<img", "@everyone", "\n# [test]"} {
		if strings.Contains(res.Body, s) {
			t.Errorf("unsafe Markdown %q", res.Body)
		}
	}
}
