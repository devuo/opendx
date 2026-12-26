package app_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/survey"
)

const settingsPath = "/settings/snapshot"

func defaultLibrary(t *testing.T) survey.Library {
	t.Helper()
	lib, err := survey.DefaultLibrary()
	if err != nil {
		t.Fatalf("default library: %v", err)
	}
	return lib
}

// signedIn returns a client signed in as the seeded Admin.
func signedIn(t *testing.T, h *apptest.Harness) *apptest.Client {
	t.Helper()
	c := h.Client()
	c.LoginAs(seed.People[0].SlackUserID)
	return c
}

// checkedDrivers returns the keys of the Driver checkboxes that are checked.
func checkedDrivers(body string) []string {
	re := regexp.MustCompile(`<input[^>]*name="driver"[^>]*>`)
	var keys []string
	for _, tag := range re.FindAllString(body, -1) {
		if !strings.Contains(tag, " checked") {
			continue
		}
		m := regexp.MustCompile(`value="([^"]+)"`).FindStringSubmatch(tag)
		keys = append(keys, m[1])
	}
	return keys
}

func driverCheckboxes(body string) int {
	return len(regexp.MustCompile(`<input[^>]*name="driver"[^>]*>`).FindAllString(body, -1))
}

func TestDefaultLibraryLoadsOnFirstBoot(t *testing.T) {
	lib := defaultLibrary(t)
	if n := len(lib.Drivers); n < 14 || n > 20 {
		t.Errorf("default library has %d Drivers, want about 16", n)
	}
	if n := len(lib.Workflows); n < 10 || n > 16 {
		t.Errorf("default library has %d Workflows, want about 12", n)
	}
	if n := len(lib.Outcomes); n != 5 {
		t.Errorf("default library has %d Outcomes, want 5", n)
	}
	if n := len(lib.AllocationQuestions); n != 2 {
		t.Errorf("default library has %d Allocation questions, want 2", n)
	}
	if len(lib.CSATItems) == 0 {
		t.Errorf("default library has no CSAT examples")
	}

	h := apptest.New(t)
	res := signedIn(t, h).Get(settingsPath)
	if res.Status != http.StatusOK {
		t.Fatalf("GET %s: status %d", settingsPath, res.Status)
	}
	if n := driverCheckboxes(res.Body); n != len(lib.Drivers) {
		t.Errorf("settings page lists %d Drivers, want %d", n, len(lib.Drivers))
	}
	for _, d := range lib.Drivers {
		if !strings.Contains(res.Body, html.EscapeString(d.Name)) {
			t.Errorf("settings page doesn't list Driver %q", d.Name)
		}
	}
	var wantSelected []string
	for _, d := range lib.Drivers {
		if d.Selected {
			wantSelected = append(wantSelected, d.Key)
		}
	}
	if got := checkedDrivers(res.Body); strings.Join(got, ",") != strings.Join(wantSelected, ",") {
		t.Errorf("checked Drivers = %v, want the default selection %v", got, wantSelected)
	}
}

func TestDefaultLibraryIsNotReloadedOverAdminChanges(t *testing.T) {
	lib := defaultLibrary(t)
	h := apptest.New(t)
	c := signedIn(t, h)

	// Keep only the first default-selected Driver.
	var keep string
	for _, d := range lib.Drivers {
		if d.Selected {
			keep = d.Key
			break
		}
	}
	res := c.PostForm(settingsPath+"/drivers", url.Values{"driver": {keep}})
	if res.Status != http.StatusSeeOther {
		t.Fatalf("POST drivers: status %d: %s", res.Status, res.Body)
	}

	// Restart on the same database: the library loads only once.
	h2 := apptest.New(t, apptest.WithDatabase(h.DatabasePath))
	res = signedIn(t, h2).Get(settingsPath)
	if got := checkedDrivers(res.Body); len(got) != 1 || got[0] != keep {
		t.Errorf("after restart checked Drivers = %v, want only %s", got, keep)
	}
	if n := driverCheckboxes(res.Body); n != len(lib.Drivers) {
		t.Errorf("after restart settings page lists %d Drivers, want %d (no duplicates)", n, len(lib.Drivers))
	}
}

func TestLibraryLoadsWithoutFakeData(t *testing.T) {
	// The library is real data: it loads on boot even when the dev seed
	// never runs, as in production.
	h := apptest.New(t, apptest.WithoutSeed())
	h2 := apptest.New(t, apptest.WithDatabase(h.DatabasePath))
	res := signedIn(t, h2).Get(settingsPath)
	if n := driverCheckboxes(res.Body); n != len(defaultLibrary(t).Drivers) {
		t.Errorf("settings page lists %d Drivers, want %d", n, len(defaultLibrary(t).Drivers))
	}
}

func TestSelectDriversForNextSnapshot(t *testing.T) {
	lib := defaultLibrary(t)
	h := apptest.New(t)
	c := signedIn(t, h)

	res := c.Get(settingsPath)
	if !strings.Contains(res.Body, "Select 12 to 14") {
		t.Errorf("settings page has no \"Select 12 to 14\" hint")
	}

	var pick []string
	for _, d := range lib.Drivers[:13] {
		pick = append(pick, d.Key)
	}
	res = c.PostForm(settingsPath+"/drivers", url.Values{"driver": pick})
	if res.Status != http.StatusSeeOther {
		t.Fatalf("POST drivers: status %d: %s", res.Status, res.Body)
	}
	res = c.Get(res.Header.Get("Location"))
	if got := checkedDrivers(res.Body); strings.Join(got, ",") != strings.Join(pick, ",") {
		t.Errorf("checked Drivers = %v, want %v", got, pick)
	}
	if !strings.Contains(res.Body, "13 selected") {
		t.Errorf("settings page doesn't show \"13 selected\"")
	}

	// Unknown keys are refused rather than silently dropped.
	res = c.PostForm(settingsPath+"/drivers", url.Values{"driver": {"no_such_driver"}})
	if res.Status != http.StatusBadRequest {
		t.Errorf("POST unknown Driver: status %d, want 400", res.Status)
	}
}

func TestSettingsAreForAdminsOnly(t *testing.T) {
	lib := defaultLibrary(t)
	h := apptest.New(t)
	nonAdmin := h.Client()
	nonAdmin.LoginAs(seed.People[1].SlackUserID)
	for name, c := range map[string]*apptest.Client{"signed out": h.Client(), "non-Admin": nonAdmin} {
		if res := c.Get(settingsPath); res.Status != http.StatusForbidden {
			t.Errorf("%s GET %s: status %d, want 403", name, settingsPath, res.Status)
		}
		for _, p := range []string{settingsPath + "/drivers", "/settings/organization"} {
			res := c.PostForm(p, url.Values{"driver": {lib.Drivers[0].Key}, "organization_name": {"X"}})
			if res.Status != http.StatusForbidden {
				t.Errorf("%s POST %s: status %d, want 403", name, p, res.Status)
			}
		}
	}
	// Nothing the refused requests sent was saved.
	res := signedIn(t, h).Get(settingsPath)
	if strings.Contains(res.Body, `value="X"`) {
		t.Errorf("a refused request changed the organization name")
	}
	if got := checkedDrivers(res.Body); len(got) == 1 {
		t.Errorf("a refused request changed the Driver selection to %v", got)
	}
}

func TestDriverTooltips(t *testing.T) {
	lib := defaultLibrary(t)
	h := apptest.New(t)
	c := signedIn(t, h)
	workflowNames := map[string]string{}
	for _, w := range lib.Workflows {
		workflowNames[w.Key] = w.Name
	}

	for _, view := range []string{"compact", "detailed"} {
		res := c.Get(settingsPath + "?view=" + view)
		for _, d := range lib.Drivers {
			tip := tooltip(t, res.Body, d.Key)
			for _, want := range []string{"Never", "Rarely", "Sometimes", "Very often", "Always", "I don&#39;t know / Not applicable"} {
				if !strings.Contains(tip, want) {
					t.Errorf("%s view: tooltip for %s has no option %q", view, d.Key, want)
				}
			}
			if strings.Contains(tip, "Audience") || strings.Contains(tip, "Writes code") {
				t.Errorf("%s view: tooltip for %s still shows an Audience", view, d.Key)
			}
			// The survey item, with no placeholder left in.
			first, _, _ := strings.Cut(strings.TrimPrefix(d.SurveyItem, "At {company}, "), "{company}")
			if !strings.Contains(tip, html.EscapeString(first)) {
				t.Errorf("%s view: tooltip for %s doesn't show the survey item", view, d.Key)
			}
			for _, wk := range d.Workflows {
				if !strings.Contains(tip, html.EscapeString(workflowNames[wk])) {
					t.Errorf("%s view: tooltip for %s doesn't list related Workflow %q", view, d.Key, workflowNames[wk])
				}
			}
		}
	}
}

// tooltip returns the HTML of the tooltip for the Driver with key.
func tooltip(t *testing.T, body, key string) string {
	t.Helper()
	start := strings.Index(body, `id="tip-`+key+`"`)
	if start < 0 {
		t.Fatalf("no tooltip for Driver %s", key)
	}
	end := strings.Index(body[start:], "</div><!-- /tip -->")
	if end < 0 {
		t.Fatalf("unterminated tooltip for Driver %s", key)
	}
	return body[start : start+end]
}

func TestCompactAndDetailedViews(t *testing.T) {
	lib := defaultLibrary(t)
	d := lib.Drivers[0]
	h := apptest.New(t)
	c := signedIn(t, h)

	compact := c.Get(settingsPath)
	if !strings.Contains(compact.Body, `data-view="compact"`) {
		t.Errorf("default view is not compact")
	}
	if strings.Contains(compact.Body, html.EscapeString(d.VoteLabel)) {
		t.Errorf("compact view shows the Vote label %q", d.VoteLabel)
	}
	if !strings.Contains(compact.Body, `href="`+settingsPath+`?view=detailed"`) {
		t.Errorf("compact view has no link to the detailed view")
	}

	detailed := c.Get(settingsPath + "?view=detailed")
	if !strings.Contains(detailed.Body, `data-view="detailed"`) {
		t.Errorf("?view=detailed is not the detailed view")
	}
	if !strings.Contains(detailed.Body, html.EscapeString(d.VoteLabel)) {
		t.Errorf("detailed view doesn't show the Vote label %q", d.VoteLabel)
	}
	if !strings.Contains(detailed.Body, `href="`+settingsPath+`?view=compact"`) {
		t.Errorf("detailed view has no link to the compact view")
	}

	// Saving the selection keeps the view.
	res := c.PostForm(settingsPath+"/drivers", url.Values{"driver": {d.Key}, "view": {"detailed"}})
	if loc := res.Header.Get("Location"); loc != settingsPath+"?view=detailed" {
		t.Errorf("after saving in detailed view, redirect to %q", loc)
	}
}

func TestOrganizationNameFillsCompanyPlaceholder(t *testing.T) {
	lib := defaultLibrary(t)
	var withPlaceholder survey.DriverSeed
	for _, d := range lib.Drivers {
		if strings.Contains(d.SurveyItem, "{company}") {
			withPlaceholder = d
			break
		}
	}
	if withPlaceholder.Key == "" {
		t.Fatal("no default Driver uses the {company} placeholder")
	}
	h := apptest.New(t)
	c := signedIn(t, h)

	res := c.PostForm("/settings/organization", url.Values{"organization_name": {"Acme & Co"}})
	if res.Status != http.StatusSeeOther {
		t.Fatalf("POST organization name: status %d: %s", res.Status, res.Body)
	}
	for _, view := range []string{"compact", "detailed"} {
		page := c.Get(settingsPath + "?view=" + view)
		if strings.Contains(page.Body, "{company}") {
			t.Errorf("%s view still shows the {company} placeholder", view)
		}
		want := html.EscapeString(strings.ReplaceAll(withPlaceholder.SurveyItem, "{company}", "Acme & Co"))
		if !strings.Contains(tooltip(t, page.Body, withPlaceholder.Key), want) {
			t.Errorf("%s view: tooltip doesn't show %q", view, want)
		}
		if !strings.Contains(page.Body, `value="Acme &amp; Co"`) {
			t.Errorf("%s view: organization name field doesn't show the saved name", view)
		}
	}

	// Before a name is set, the text still reads naturally.
	h2 := apptest.New(t)
	page := signedIn(t, h2).Get(settingsPath)
	if strings.Contains(page.Body, "{company}") {
		t.Errorf("with no organization name the page shows the {company} placeholder")
	}
}

func TestDefaultLibraryUsesProductNeutralWording(t *testing.T) {
	// Default questions must work across organizations and tool providers.
	lib := defaultLibrary(t)
	re := regexp.MustCompile(`(?i)\b(?:opendx|https?://|www\.)`)
	check := func(where, s string) {
		if re.MatchString(s) {
			t.Errorf("%s contains branding or a URL: %q", where, s)
		}
	}
	for _, d := range lib.Drivers {
		check(d.Key, d.Name+" "+d.SurveyItem+" "+d.VoteLabel)
	}
	for _, w := range lib.Workflows {
		check(w.Key, w.Name+" "+w.SurveyItem)
	}
	for _, o := range lib.Outcomes {
		check(o.Key, o.Name+" "+o.SurveyItem)
	}
	for _, q := range lib.AllocationQuestions {
		check(q.Key, q.Name+" "+q.SurveyItem+" "+strings.Join(q.Categories, " "))
	}
	for _, i := range lib.CSATItems {
		check(i.Key, i.Name+" "+i.Description)
	}
}
