package app_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestOverviewAndSummaryFormatTheSameSnapshot(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	overview := c.Get("/").Body
	summary := c.Get("/results/summary").Body
	snapshots := resultsSnapshotOptions(t, summary, "snapshot")
	heading := regexp.MustCompile(`<h2 id="results-heading"[^>]*>\s*Latest results\s*<time [^>]+>([^<]+)</time>`).FindStringSubmatch(overview)
	if len(snapshots) == 0 || !regexp.MustCompile(`^[0-9]{1,2} [A-Z][a-z]{2} [0-9]{4}$`).MatchString(snapshots[0][2]) ||
		len(heading) != 2 || heading[1] != snapshots[0][2] {
		t.Errorf("Summary dates %v should use Overview's Snapshot date", snapshots)
	}
	for _, label := range []string{"Experience Index", "Participation"} {
		value := regexp.MustCompile(`tabular-nums[^"]*">([0-9]+%?)<`).FindStringSubmatch(summaryCard(t, summary, label))
		headline := regexp.MustCompile(`>` + label + `</p>\s*(?:<div[^>]*>\s*)?<(?:p|span)[^>]*>([0-9]+%?)<`).FindStringSubmatch(overview)
		if len(value) != 2 || len(headline) != 2 || value[1] != headline[1] {
			t.Errorf("%s on Summary = %v, on Overview = %v", label, value, headline)
		}
	}
	indexChange := regexp.MustCompile(`title="(Experience Index [^"]+ comparison Snapshot)"`).FindString(overview)
	if indexChange == "" || !strings.Contains(summaryCard(t, summary, "Experience Index"), indexChange) {
		t.Errorf("Summary should show Overview's Experience Index Change %q", indexChange)
	}
}

func TestResultsUseSharedChangeBadges(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	c.LoginAs(seed.People[1].SlackUserID)

	for _, path := range []string{
		"/results/summary", "/results", "/results/workflows",
		"/results/csat", "/results/heatmap", "/results/heatmap?metric=outcomes",
	} {
		body := mainContent(t, c.Get(path).Body)
		if strings.Contains(body, " pp") || !strings.Contains(body, "ring-inset") ||
			!regexp.MustCompile(`title="[^"]+ (?:up|down|unchanged on) [^"]*Snapshot"`).MatchString(body) {
			t.Errorf("%s should show Change as a shared badge", path)
		}
	}
}
