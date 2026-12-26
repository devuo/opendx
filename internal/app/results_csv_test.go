package app_test

import (
	"encoding/csv"
	"html"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

var (
	csvLinkPattern  = regexp.MustCompile(`<a href="([^"]+)" download data-csv`)
	tbodyPattern    = regexp.MustCompile(`(?s)<tbody[^>]*>(.*?)</tbody>`)
	rowPattern      = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	rowHeadPattern  = regexp.MustCompile(`(?s)<th[^>]*>(.*?)</th>`)
	cellPattern     = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	tagPattern      = regexp.MustCompile(`<[^>]*>`)
	csvValuePattern = regexp.MustCompile(`[+−-]?[0-9]+(?:\.[0-9]+)?|Hidden|N/A|Unranked`)
)

// csvLinks returns the CSV downloads a page offers, in page order.
func csvLinks(body string) []string {
	var links []string
	for _, m := range csvLinkPattern.FindAllStringSubmatch(body, -1) {
		links = append(links, html.UnescapeString(m[1]))
	}
	return links
}

func getCSV(t *testing.T, c *apptest.Client, path string) [][]string {
	t.Helper()
	res := c.Get(path)
	if res.Status != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, res.Status, res.Body)
	}
	if got := res.Header.Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Fatalf("GET %s: Content-Type %q", path, got)
	}
	if got := res.Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment; filename=opendx-") || !strings.HasSuffix(got, ".csv") {
		t.Fatalf("GET %s: Content-Disposition %q", path, got)
	}
	records, err := csv.NewReader(strings.NewReader(res.Body)).ReadAll()
	if err != nil {
		t.Fatalf("GET %s: invalid CSV: %v\n%s", path, err, res.Body)
	}
	return records
}

// values reduces a cell to the numbers and markers it shows, without units
// or signs, so a page cell and its CSV columns can be compared.
func values(text string) []string {
	found := csvValuePattern.FindAllString(html.UnescapeString(tagPattern.ReplaceAllString(changeScreenReaderSpan.ReplaceAllString(text, ""), " ")), -1)
	for i, v := range found {
		found[i] = strings.ReplaceAll(strings.TrimPrefix(v, "+"), "−", "-")
	}
	return found
}

func rowLabel(th string) string {
	text := strings.NewReplacer("▸", "", "▾", "").Replace(tagPattern.ReplaceAllString(th, "\n"))
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return html.UnescapeString(line)
		}
	}
	return ""
}

// pageTableValues maps each body row of an HTML table to its cell values.
func pageTableValues(t *testing.T, table string) map[string][]string {
	t.Helper()
	body := tbodyPattern.FindStringSubmatch(table)
	if body == nil {
		t.Fatalf("no table body in %s", table)
	}
	rows := make(map[string][]string)
	for _, row := range rowPattern.FindAllStringSubmatch(body[1], -1) {
		head := rowHeadPattern.FindStringSubmatch(row[1])
		if head == nil {
			t.Fatalf("row without header: %s", row[1])
		}
		var cells []string
		for _, cell := range cellPattern.FindAllStringSubmatch(row[1], -1) {
			cells = append(cells, values(cell[1])...)
		}
		rows[rowLabel(head[1])] = cells
	}
	return rows
}

// csvTableValues maps each CSV record to its cell values, leaving out the
// descriptive text columns the page shows elsewhere.
func csvTableValues(records [][]string) map[string][]string {
	text := []string{"Survey item", "Description", "Unit"}
	rows := make(map[string][]string)
	for _, record := range records[1:] {
		var cells []string
		for i, cell := range record[1:] {
			if !slices.Contains(text, records[0][i+1]) {
				cells = append(cells, values(cell)...)
			}
		}
		rows[record[0]] = cells
	}
	return rows
}

// assertCSVMatchesTable checks the CSV has exactly the rows of the page
// table, with the same values, and returns the CSV rows.
func assertCSVMatchesTable(t *testing.T, table string, records [][]string) map[string][]string {
	t.Helper()
	got := assertCSVCoversTable(t, table, records)
	if page := pageTableValues(t, table); len(got) != len(page) || len(records)-1 != len(page) {
		t.Errorf("CSV has %d rows, page shows %d: %v", len(records)-1, len(page), records)
	}
	return got
}

// assertCSVCoversTable checks every row of the page table is in the CSV
// with the same values, and returns the CSV rows. The CSV may have more rows.
func assertCSVCoversTable(t *testing.T, table string, records [][]string) map[string][]string {
	t.Helper()
	page, got := pageTableValues(t, table), csvTableValues(records)
	if len(page) == 0 {
		t.Fatalf("empty page table: %s", table)
	}
	for label, want := range page {
		row, ok := got[label]
		if !ok {
			t.Errorf("CSV is missing row %q: %v", label, records)
			continue
		}
		if !slices.Equal(row, want) {
			t.Errorf("row %q: CSV values %v, page values %v", label, row, want)
		}
	}
	return got
}

func onlyTable(t *testing.T, body string) string {
	t.Helper()
	tables := regexp.MustCompile(`(?s)<table.*?</table>`).FindAllString(body, -1)
	if len(tables) != 1 {
		t.Fatalf("want one table, found %d", len(tables))
	}
	return tables[0]
}

func hasHidden(rows map[string][]string) bool {
	for _, row := range rows {
		if slices.Contains(row, "Hidden") {
			return true
		}
	}
	return false
}

func TestResultsTablesDownloadAsCSVWithTheFilter(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	snapshot := resultsSnapshotOptions(t, c.Get("/results").Body, "snapshot")[0][1]

	// Each filter hides some cells, which must stay hidden in the CSV.
	for _, tc := range []struct{ path, filter, encoded string }{
		{"/results", "team:4", "filter=team%3A4"},
		{"/results/workflows", "team:4", "filter=team%3A4"},
		{"/results/csat", "hr:Level:Senior", "filter=hr%3ALevel%3ASenior"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			everyone := c.Get(tc.path + "?snapshot=" + snapshot)
			filtered := c.Get(tc.path + "?snapshot=" + snapshot + "&filter=" + tc.filter)
			for _, res := range []*apptest.Response{everyone, filtered} {
				if res.Status != http.StatusOK {
					t.Fatalf("GET %s: %d", tc.path, res.Status)
				}
			}
			links := csvLinks(filtered.Body)
			if len(links) != 1 || !strings.Contains(links[0], tc.encoded) {
				t.Fatalf("filtered page CSV links: %v", links)
			}
			all := assertCSVMatchesTable(t, onlyTable(t, everyone.Body), getCSV(t, c, csvLinks(everyone.Body)[0]))
			team := assertCSVMatchesTable(t, onlyTable(t, filtered.Body), getCSV(t, c, links[0]))
			same := true
			for label, row := range all {
				same = same && slices.Equal(row, team[label])
			}
			if same {
				t.Fatal("the filter didn't change the CSV")
			}
			if !hasHidden(team) {
				t.Fatalf("expected suppressed cells with %s: %v", tc.filter, team)
			}
		})
	}
}

func TestDriversCSVUsesSelectedComparison(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	defaultPage := c.Get("/results")
	comparisons := resultsSnapshotOptions(t, defaultPage.Body, "compare")
	if len(comparisons) < 2 || !strings.Contains(comparisons[0][0], " selected") {
		t.Fatalf("want the previous Snapshot selected by default and an older option: %v", comparisons)
	}
	oldest := comparisons[len(comparisons)-1][1]
	page := c.Get("/results?compare=" + oldest)
	table := onlyTable(t, page.Body)
	if maps.EqualFunc(pageTableValues(t, table), pageTableValues(t, onlyTable(t, defaultPage.Body)), slices.Equal[[]string]) {
		t.Fatal("expected the oldest comparison Snapshot to change the displayed values")
	}
	links := csvLinks(page.Body)
	if len(links) != 1 {
		t.Fatalf("CSV links: %v", links)
	}
	assertCSVMatchesTable(t, table, getCSV(t, c, links[0]))
}

func TestDriversCSVKeepsTheTableOrder(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	page := c.Get("/results?sort=score&direction=desc")
	links := csvLinks(page.Body)
	if len(links) != 1 || !strings.Contains(links[0], "sort=score") || !strings.Contains(links[0], "direction=desc") {
		t.Fatalf("CSV link drops the sort: %v", links)
	}
	var want []string
	for _, row := range rowPattern.FindAllStringSubmatch(tbodyPattern.FindStringSubmatch(page.Body)[1], -1) {
		want = append(want, rowLabel(rowHeadPattern.FindStringSubmatch(row[1])[1]))
	}
	var got []string
	for _, record := range getCSV(t, c, links[0])[1:] {
		got = append(got, record[0])
	}
	if !slices.Equal(got, want) {
		t.Fatalf("CSV order %v, page order %v", got, want)
	}
}

func TestAllocationTablesDownloadAsCSV(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	hidden := false
	for _, filter := range []string{"", "team:4"} {
		page := c.Get("/results/allocation?filter=" + filter)
		links := csvLinks(page.Body)
		// Every rendered table has its own download, and nothing else does.
		var tables []string
		for _, section := range regexp.MustCompile(`(?s)<section id="allocation-([a-z_]+)".*?</section>`).FindAllStringSubmatch(page.Body, -1) {
			for _, m := range regexp.MustCompile(`<table data-([a-z]+)`).FindAllStringSubmatch(section[0], -1) {
				tables = append(tables, section[1]+"/"+m[1])
			}
		}
		var linked []string
		for _, link := range links {
			key := regexp.MustCompile(`question=([a-z_]+)`).FindStringSubmatch(link)[1]
			table := regexp.MustCompile(`table=([a-z]+)`).FindStringSubmatch(link)[1]
			linked = append(linked, key+"/"+table)
		}
		if len(tables) < 3 || !slices.Equal(linked, tables) {
			t.Fatalf("filter %q: tables %v, CSV links %v", filter, tables, linked)
		}
		for _, link := range links {
			if filter != "" && !strings.Contains(link, "filter=team%3A4") {
				t.Fatalf("CSV link drops the filter: %s", link)
			}
			key := regexp.MustCompile(`question=([a-z_]+)`).FindStringSubmatch(link)[1]
			table := regexp.MustCompile(`table=([a-z]+)`).FindStringSubmatch(link)[1]
			section := regexp.MustCompile(`(?s)<section id="allocation-` + key + `".*?</section>`).FindString(page.Body)
			html := regexp.MustCompile(`(?s)<table data-` + table + `.*?</table>`).FindString(section)
			if html == "" {
				t.Fatalf("no %s table for %s", table, key)
			}
			rows := assertCSVMatchesTable(t, html, getCSV(t, c, link))
			hidden = hidden || hasHidden(rows)
		}
	}
	if !hidden {
		t.Fatal("expected a suppressed Allocation split")
	}
	for _, path := range []string{
		"/results/allocation?format=csv&question=work_types&table=chart",
		"/results/allocation?format=csv&question=unknown&table=split",
	} {
		if res := c.Get(path); res.Status != http.StatusNotFound {
			t.Fatalf("GET %s: %d", path, res.Status)
		}
	}
}

func TestHeatmapDownloadsEveryRowAsCSV(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	for _, query := range []string{
		"metric=drivers",
		"metric=drivers&expand=1",
		"metric=workflow-average&expand=1",
		"metric=votes&by=hr:Level",
		"metric=csat&by=hr:Level",
	} {
		t.Run(query, func(t *testing.T) {
			page := c.Get("/results/heatmap?" + query)
			links := csvLinks(page.Body)
			if len(links) != 1 {
				t.Fatalf("CSV links: %v", links)
			}
			for _, param := range strings.Split(strings.Split(query, "&expand")[0], "&") {
				name, value, _ := strings.Cut(param, "=")
				if !strings.Contains(links[0], name+"="+strings.ReplaceAll(value, ":", "%3A")) {
					t.Fatalf("CSV link %s drops %s", links[0], param)
				}
			}
			// The seeded Team tree is fully visible with expand=1.
			collapsed := query == "metric=drivers"
			check := assertCSVMatchesTable
			if collapsed {
				check = assertCSVCoversTable
			}
			rows := check(t, onlyTable(t, page.Body), getCSV(t, c, links[0]))
			if !hasHidden(rows) {
				t.Fatalf("expected suppressed Heatmap cells: %v", rows)
			}
			if collapsed {
				// Sub-Teams collapsed on the page are still in the CSV.
				if _, ok := rows["Platform"]; !ok {
					t.Fatalf("CSV is missing a collapsed sub-Team: %v", rows)
				}
			}
		})
	}
}

func TestDetailBreakdownsDownloadAsCSV(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)
	snapshot := resultsSnapshotOptions(t, c.Get("/results").Body, "snapshot")[0][1]
	for _, base := range []string{
		"/results/" + snapshot + "/drivers/documentation",
		"/results/" + snapshot + "/workflows/ci_wait",
		"/results/" + snapshot + "/csat/source_control",
	} {
		t.Run(base, func(t *testing.T) {
			page := c.Get(base + "/breakdowns")
			if page.Status != http.StatusOK {
				t.Fatalf("breakdowns: %d", page.Status)
			}
			links := csvLinks(page.Body)
			if len(links) != 1 || links[0] != base+"/breakdowns?format=csv" {
				t.Fatalf("CSV links: %v", links)
			}
			assertCSVMatchesTable(t, onlyTable(t, page.Body), getCSV(t, c, links[0]))
			if res := c.Get(base + "?format=csv"); res.Status != http.StatusNotFound {
				t.Fatalf("CSV of the Overview tab: %d", res.Status)
			}
		})
	}
}

func TestResultsCSVNeedsSignIn(t *testing.T) {
	h := apptest.New(t)
	res := h.Client().Get("/results?format=csv")
	if res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("signed-out CSV: %d %s", res.Status, res.Header.Get("Location"))
	}
}
