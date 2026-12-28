package app_test

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"gopkg.in/yaml.v3"
)

func TestSchedulerPassAgeDuringBlockedSlack(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	opened, resume := h.Slack.PauseNextOpenDM()
	t.Cleanup(resume)
	scheduleAndOpen(t, h, a)
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not reach Slack")
	}
	age := func() int64 {
		t.Helper()
		for line := range strings.SplitSeq(h.GetMetrics().Body, "\n") {
			var value int64
			if _, err := fmt.Sscanf(line, "opendx_scheduler_pass_age_seconds %d", &value); err == nil {
				return value
			}
		}
		t.Fatal("missing scheduler pass age")
		return 0
	}
	before := age()
	h.Clock.Advance(5 * time.Minute)
	if elapsed := age() - before; elapsed != 300 {
		t.Fatalf("age grew by %d seconds while Slack was blocked, want 300", elapsed)
	}
	resume()
	waitForDeliveries(t, h, countPeopleInTeams())
	waitForPageMetrics(t, h, "opendx_scheduler_pass_age_seconds 0")
}

// Keep the Grafana and Prometheus assets tied to samples from the real
// metrics handler. Prometheus adds up, app and job at scrape time.
func TestOperationsQueriesMatchExporter(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	waitForPageMetrics(t, h, fmt.Sprintf(`opendx_latest_invitations{status="confirmed"} %d`, countPeopleInTeams()))
	metrics := h.GetMetrics().Body
	if !strings.Contains(metrics, "\nopendx_directory_sync_age_seconds 0\n") {
		t.Fatal("offline mode has no external directory to refresh")
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile("../../docs/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	name := regexp.MustCompile(`\bopendx_[a-z0-9_]+\b`)
	disallowed := regexp.MustCompile(`(?i)\b(instance|url|path|route|recipient|person|email|slack_user_id|team|snapshot_id)\b|https?://`)
	check := func(expr string) {
		t.Helper()
		if expr == "" || disallowed.MatchString(expr) {
			t.Errorf("empty query or identifying label in %q", expr)
		}
		for _, metric := range name.FindAllString(expr, -1) {
			if !strings.Contains(metrics, "\n"+metric+"{") && !strings.Contains(metrics, "\n"+metric+" ") {
				t.Errorf("missing sample for %q", metric)
			}
		}
	}
	var board struct {
		Panels []struct {
			Targets []struct{ Expr string }
		}
	}
	if err := json.Unmarshal(read("grafana/opendx.json"), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Panels) == 0 {
		t.Fatal("empty dashboard")
	}
	for _, p := range board.Panels {
		if len(p.Targets) == 0 {
			t.Fatal("missing panel query")
		}
		for _, q := range p.Targets {
			check(q.Expr)
			if !strings.Contains(q.Expr, `app=~"${app:regex}"`) {
				t.Errorf("missing app selector in %q", q.Expr)
			}
		}
	}
	var rules struct {
		Groups []struct {
			Rules []struct{ Alert, Expr string }
		}
	}
	if err := yaml.Unmarshal(read("prometheus/opendx.rules.yml"), &rules); err != nil {
		t.Fatal(err)
	}
	if len(rules.Groups) == 0 {
		t.Fatal("missing alert groups")
	}
	for _, g := range rules.Groups {
		if len(g.Rules) == 0 {
			t.Fatal("missing alert rules")
		}
		for _, r := range g.Rules {
			check(r.Expr)
			if r.Alert == "" || !strings.Contains(r.Expr, `job="opendx"`) {
				t.Errorf("unscoped or unnamed alert %q", r.Alert)
			}
		}
	}
}
