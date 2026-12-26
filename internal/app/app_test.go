package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestHealthz(t *testing.T) {
	h := apptest.New(t)
	res := h.Client().Get("/healthz")
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Status)
	}
}

func TestFreshDatabaseBootsAndRestarts(t *testing.T) {
	// The harness's default database path is in a directory that doesn't
	// exist yet, like an empty Fly volume.
	h := apptest.New(t, apptest.WithoutSeed())
	if res := h.Client().Get("/dev/login"); res.Status != http.StatusOK {
		t.Fatalf("first boot: GET /dev/login status = %d", res.Status)
	}
	// Booting again on the same database re-runs migrations as a no-op.
	h2 := apptest.New(t, apptest.WithDatabase(h.DatabasePath))
	if res := h2.Client().Get("/healthz"); res.Status != http.StatusOK {
		t.Fatalf("second boot: status = %d", res.Status)
	}
	// Seeding twice doesn't duplicate People.
	h3 := apptest.New(t, apptest.WithDatabase(h.DatabasePath))
	res := h3.Client().Get("/dev/login")
	if n := strings.Count(res.Body, seed.People[0].Email); n != 1 {
		t.Fatalf("seeded Person listed %d times, want 1", n)
	}
}

func TestMetricsExposeHTTPRequests(t *testing.T) {
	h := apptest.New(t)
	h.Client().Get("/healthz")
	res := h.GetMetrics()
	if res.Status != http.StatusOK {
		t.Fatalf("metrics status = %d", res.Status)
	}
	for _, want := range []string{
		`opendx_http_requests_total{code="200",method="GET",route="GET /healthz"} 1`,
		`opendx_http_request_duration_seconds_bucket{method="GET",route="GET /healthz"`,
		`opendx_http_request_duration_seconds_count{method="GET",route="GET /healthz"} 1`,
	} {
		if !strings.Contains(res.Body, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
}

func TestMetricsAreNotServedOnTheWebPort(t *testing.T) {
	h := apptest.New(t)
	if res := h.Client().Get("/metrics"); res.Status != http.StatusNotFound {
		t.Fatalf("GET /metrics on web port: status = %d, want 404", res.Status)
	}
}

func TestLogsAreJSON(t *testing.T) {
	h := apptest.New(t)
	h.Client().Get("/healthz")

	var sawRequest bool
	for _, line := range h.Logs.Lines() {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if entry["msg"] == "http request" && entry["path"] == "/healthz" && entry["status"] == float64(200) {
			sawRequest = true
		}
	}
	if !sawRequest {
		t.Fatalf("no request log for /healthz in:\n%s", strings.Join(h.Logs.Lines(), "\n"))
	}
}

func TestStaticFilesAreEmbedded(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	home := c.Get("/")
	for _, path := range []string{"/static/app.css", "/static/htmx.min.js", "/static/alpine.min.js"} {
		if !strings.Contains(home.Body, path) {
			t.Errorf("home page doesn't reference %s", path)
		}
		if res := c.Get(path); res.Status != http.StatusOK || res.Body == "" {
			t.Errorf("GET %s: status %d, %d bytes", path, res.Status, len(res.Body))
		}
	}
}

func TestDevLoginListsPeopleAndSignsIn(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()

	home := c.Get("/")
	if !strings.Contains(home.Body, `href="/dev/login"`) {
		t.Fatalf("signed-out home page has no dev login link:\n%s", home.Body)
	}

	list := c.Get("/dev/login")
	if list.Status != http.StatusOK {
		t.Fatalf("GET /dev/login status = %d", list.Status)
	}
	for _, p := range seed.People[:3] {
		if !strings.Contains(list.Body, p.Name) || !strings.Contains(list.Body, p.SlackUserID) {
			t.Errorf("dev login page doesn't list %s (%s)", p.Name, p.SlackUserID)
		}
	}

	who := seed.People[1]
	c.LoginAs(who.SlackUserID)
	home = c.Get("/")
	if !strings.Contains(home.Body, "Signed in as") || !strings.Contains(home.Body, who.Name) || !strings.Contains(home.Body, who.Email) {
		t.Fatalf("home page doesn't show who is signed in:\n%s", home.Body)
	}

	// A different browser is not signed in.
	if other := h.Client().Get("/"); strings.Contains(other.Body, who.Name) {
		t.Fatalf("another client sees the signed-in Person")
	}

	// Signing out ends the session.
	if res := c.PostForm("/logout", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("POST /logout status = %d", res.Status)
	}
	if home := c.Get("/"); strings.Contains(home.Body, who.Name) {
		t.Fatalf("still signed in after logout")
	}
}

func TestDevLoginRejectsUnknownPerson(t *testing.T) {
	h := apptest.New(t)
	res := h.Client().PostForm("/dev/login", map[string][]string{"slack_user_id": {"UNKNOWN"}})
	if res.Status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.Status)
	}
}

func TestSessionExpires(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	who := seed.People[0]
	c.LoginAs(who.SlackUserID)

	h.Clock.Advance(29 * 24 * time.Hour)
	if home := c.Get("/"); !strings.Contains(home.Body, who.Name) {
		t.Fatalf("session ended before 30 days")
	}
	h.Clock.Advance(2 * 24 * time.Hour)
	if home := c.Get("/"); strings.Contains(home.Body, who.Name) {
		t.Fatalf("session still valid after 30 days")
	}
}

func TestDevLoginIsOffUnlessEnabled(t *testing.T) {
	h := apptest.New(t, apptest.WithConfig(func(c *app.Config) { c.DevLogin = false }))
	c := h.Client()
	if res := c.Get("/dev/login"); res.Status != http.StatusNotFound {
		t.Fatalf("GET /dev/login status = %d, want 404", res.Status)
	}
	res := c.PostForm("/dev/login", map[string][]string{"slack_user_id": {seed.People[0].SlackUserID}})
	if res.Status != http.StatusNotFound {
		t.Fatalf("POST /dev/login status = %d, want 404", res.Status)
	}
	if home := c.Get("/"); strings.Contains(home.Body, "/dev/login") {
		t.Fatalf("home page links to the dev login when it is off")
	}
}

func TestDevLoginIsRefusedOnFly(t *testing.T) {
	env := map[string]string{
		"OPENDX_DEV_LOGIN": "1",
		"FLY_APP_NAME":     "opendx-prod",
		"OPENDX_DATABASE":  t.TempDir() + "/opendx.db",
	}
	var out bytes.Buffer
	err := app.Run(context.Background(), []string{"serve"}, func(k string) string { return env[k] }, &out)
	if err == nil || !strings.Contains(err.Error(), "FLY_APP_NAME") {
		t.Fatalf("Run with dev login on Fly: err = %v, want refusal mentioning FLY_APP_NAME", err)
	}
}
