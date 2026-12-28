package app_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
)

func TestSlackSandboxChecksBeforeOpeningDatabase(t *testing.T) {
	ctx := context.Background()
	f := slacksim.New(clock.Real{})
	if err := f.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.SetPeople([]slack.Person{{ID: "U1", Name: "Allowed"}, {ID: "U2", Name: "Other"}})
	deps := app.Deps{LogOutput: io.Discard, SlackAPIURL: f.APIURL(), SlackIssuer: f.URL}
	dir := t.TempDir()
	env := map[string]string{
		"OPENDX_SLACK_TEST_WORKSPACE": "TWRONG",
		"OPENDX_SLACK_TEST_USERS":     "U1",
		"OPENDX_DATABASE":             filepath.Join(dir, "opendx-qa.db"),
		"OPENDX_BASE_URL":             "https://qa.example.org",
		"SLACK_BOT_TOKEN":             f.Token,
		"OPENDX_SLACK_CLIENT_ID":      f.ClientID,
		"OPENDX_SLACK_CLIENT_SECRET":  f.ClientSecret,
	}
	load := func() app.Config {
		cfg, err := app.LoadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := load()
	if a, err := app.New(ctx, cfg, deps); err == nil {
		a.Close()
		t.Fatal("started against wrong workspace")
	}
	if _, err := os.Stat(cfg.DatabasePath); !os.IsNotExist(err) {
		t.Fatal("opened DB before validating workspace")
	}
	env["OPENDX_SLACK_TEST_WORKSPACE"] = slacksim.TeamID
	a, err := app.New(ctx, load(), deps)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.Slack().OpenDM(ctx, "U2"); err == nil {
		t.Fatal("opened DM outside sandbox roster")
	}
	a.Close()
	// The scheduler and MCP must never see a previous roster after a restart.
	for _, roster := range []string{"U2", "U1,U2", "U1"} {
		env["OPENDX_SLACK_TEST_USERS"] = roster
		restarted, err := app.New(ctx, load(), deps)
		if err == nil {
			restarted.Close()
		}
		if (err == nil) != (roster == "U1") {
			t.Fatalf("restart with %s: %v", roster, err)
		}
	}
	normal := load()
	normal.DatabasePath = filepath.Join(dir, "opendx.db")
	normal.SlackTestWorkspace = ""
	normal.SlackTestUsers = nil
	if err := os.Rename(cfg.DatabasePath, normal.DatabasePath); err != nil {
		t.Fatal(err)
	}
	if a, err := app.New(ctx, normal, deps); err == nil {
		a.Close()
		t.Fatal("started a renamed QA database without restrictions")
	}
	if len(f.Messages()) != 0 {
		t.Fatal("startup sent unexpected DMs")
	}
}

func TestSlackSandboxRejectsIncompleteSettings(t *testing.T) {
	for _, key := range []string{"OPENDX_SLACK_TEST_WORKSPACE", "OPENDX_SLACK_TEST_USERS", "SLACK_BOT_TOKEN", "OPENDX_SLACK_CLIENT_ID", "OPENDX_SLACK_CLIENT_SECRET", "OPENDX_DATABASE", "OPENDX_BASE_URL"} {
		env := map[string]string{
			"OPENDX_SLACK_TEST_WORKSPACE": "T1",
			"OPENDX_SLACK_TEST_USERS":     "U1",
			"SLACK_BOT_TOKEN":             "test",
			"OPENDX_SLACK_CLIENT_ID":      "test",
			"OPENDX_SLACK_CLIENT_SECRET":  "test",
			"OPENDX_DATABASE":             "opendx-qa.db",
			"OPENDX_BASE_URL":             "https://qa.example.org",
		}
		delete(env, key)
		if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil {
			t.Errorf("accepted missing %s", key)
		}
	}
}

func startSandbox(t *testing.T, path string) (*apptest.Harness, []string) {
	t.Helper()
	var directory []slack.Person
	var ids []string
	for i, p := range seed.People[:4] {
		directory = append(directory, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email})
		if i < 3 {
			ids = append(ids, p.SlackUserID)
		}
	}
	h := apptest.New(t, apptest.WithDatabase(path), apptest.WithSlackSandbox(directory, ids), withBootstrapAdmin(directory[0].Email))
	return h, ids
}

func openSandboxSnapshot(t *testing.T, h *apptest.Harness, ids []string) *apptest.Client {
	t.Helper()
	founder := slackIdentity(seed.People[0])
	a := h.Client()
	if res := a.SignInWithSlack(founder); res.Status != http.StatusSeeOther {
		t.Fatalf("bootstrap login: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("directory sync: %d", res.Status)
	}
	if strings.Contains(a.Get("/admin/people").Body, seed.People[3].SlackUserID) {
		t.Fatal("unlisted account reached People")
	}
	team := teamID(t, createTeam(t, a, "Rehearsal", ""))
	for _, id := range ids {
		if res := a.PostForm("/admin/people/"+id+"/team", url.Values{"team_id": {team}}); res.Status != http.StatusSeeOther {
			t.Fatalf("assign %s: %d", id, res.Status)
		}
	}
	scheduleAndOpen(t, h, a)
	waitForPage(t, a, "/", "3 confirmed")
	return a
}

// Exercise the entire QA configuration through HTTPS, OIDC and Slack's Web
// API over loopback. Each Respondent has a separate cookie jar.
func TestSandboxRehearsalWithThreeIdentities(t *testing.T) {
	h, ids := startSandbox(t, filepath.Join(t.TempDir(), "opendx-qa.db"))
	founder := slackIdentity(seed.People[0])
	wrong := founder
	wrong.TeamID = "TOTHER"
	if res := h.Client().SignInWithSlack(wrong); res.Status != http.StatusForbidden {
		t.Fatalf("wrong workspace login: %d", res.Status)
	}
	other := slackIdentity(seed.People[3])
	other.Email = founder.Email
	if res := h.Client().SignInWithSlack(other); res.Status != http.StatusForbidden {
		t.Fatalf("unlisted account login: %d", res.Status)
	}
	a := openSandboxSnapshot(t, h, ids)
	for i, p := range seed.People[:3] {
		c := h.Client()
		if res := c.SignInWithSlack(slackIdentity(p)); res.Status != http.StatusSeeOther {
			t.Fatalf("login %d: %d", i, res.Status)
		}
		path, answers := prepareResponse(t, c)
		if res := c.PostForm(path, answers); res.Status != http.StatusSeeOther {
			t.Fatalf("Response %d: %d", i, res.Status)
		}
	}
	waitForPageMetrics(t, h, `opendx_notifications_sent_total{kind="close"} 3`)
	waitForPage(t, a, snapshotSettings, "Closed Snapshot")
	messages := h.SlackOIDC.Messages()
	if len(messages) != 6 {
		t.Fatalf("got %d DMs, want 3 invitations and 3 results", len(messages))
	}
	for _, dm := range messages {
		if !slices.Contains(ids, dm.Recipient) || !strings.HasPrefix(dm.Title, "[OpenDX QA]") || !strings.HasPrefix(dm.ButtonURL, h.URL+"/") {
			t.Fatalf("unexpected test DM: %+v", dm)
		}
	}
}

func TestLocalDevelopmentRefusesInheritedSlackToken(t *testing.T) {
	for _, cmd := range []string{"seed", "serve"} {
		t.Run(cmd, func(t *testing.T) {
			env := map[string]string{"SLACK_BOT_TOKEN": "inherited", "OPENDX_DATABASE": filepath.Join(t.TempDir(), "dev.db")}
			if cmd == "serve" {
				env["OPENDX_DEV_LOGIN"] = "1"
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			err := app.Run(ctx, []string{cmd}, func(k string) string { return env[k] }, io.Discard)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "slack") {
				t.Fatalf("expected refusal before startup, got %v", err)
			}
			if _, err := os.Stat(env["OPENDX_DATABASE"]); !os.IsNotExist(err) {
				t.Fatal("opened database")
			}
		})
	}
}

func TestSandboxRejectsUnsafeOriginsAndSecrets(t *testing.T) {
	for key, values := range map[string][]string{
		"OPENDX_BASE_URL":       {"http://qa.example", "https://user@qa.example", "https://qa.example/path", "https://qa.example/?q=a", "https://qa.example#fragment"},
		"OPENDX_SESSION_SECRET": {"short", strings.Repeat(" ", 32)},
		"OPENDX_DEV_LOGIN":      {"1"},
	} {
		for _, value := range values {
			env := flyEnv()
			delete(env, "FLY_APP_NAME")
			env["OPENDX_SLACK_TEST_WORKSPACE"] = "T1"
			env["OPENDX_SLACK_TEST_USERS"] = "U1"
			env["OPENDX_BASE_URL"] = "https://qa.example"
			env["OPENDX_DATABASE"] = "opendx-qa.db"
			env[key] = value
			if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil {
				t.Errorf("accepted unsafe %s", key)
			}
		}
	}
}

func TestSlackSignInWorkspaceHint(t *testing.T) {
	p := seed.People[0]
	sandbox := apptest.WithSlackSandbox([]slack.Person{{ID: p.SlackUserID, Name: p.Name, Email: p.Email}}, []string{p.SlackUserID})
	for _, tc := range []struct {
		name     string
		options  []apptest.Option
		wantTeam []string
	}{
		{"regular", nil, nil},
		{"sandbox", []apptest.Option{sandbox}, []string{slacksim.TeamID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := apptest.New(t, tc.options...)
			start := h.Client().Get("/auth/slack?team=TOTHER")
			if start.Status != http.StatusFound {
				t.Fatalf("login redirect status: %d", start.Status)
			}
			location, err := url.Parse(start.Header.Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			q := location.Query()
			if !slices.Equal(q["team"], tc.wantTeam) {
				t.Errorf("workspace hint = %q, want %q", q["team"], tc.wantTeam)
			}
			scopes := strings.Fields(q.Get("scope"))
			slices.Sort(scopes)
			if !slices.Equal(scopes, []string{"email", "openid", "profile"}) || q.Has("user_scope") {
				t.Errorf("unexpected login scopes %q, user_scope %q", scopes, q.Get("user_scope"))
			}
		})
	}
}

func TestSandboxConcurrentResponsesAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opendx-qa.db")
	login := func(t *testing.T, h *apptest.Harness, i int) *apptest.Client {
		t.Helper()
		c := h.Client()
		if res := c.SignInWithSlack(slackIdentity(seed.People[i])); res.Status != http.StatusSeeOther {
			t.Fatalf("sign-in %d: %d", i, res.Status)
		}
		return c
	}
	checkDelivery := func(t *testing.T, h *apptest.Harness, ids []string, label string) {
		t.Helper()
		seen := map[string]bool{}
		for _, dm := range h.SlackOIDC.Messages() {
			if dm.ButtonLabel != label || !slices.Contains(ids, dm.Recipient) || seen[dm.Recipient] {
				t.Fatalf("unexpected or repeated %q Notification", dm.ButtonLabel)
			}
			seen[dm.Recipient] = true
		}
		if len(seen) != len(ids) {
			t.Fatalf("got %d distinct recipients for %q", len(seen), label)
		}
	}
	var results string
	t.Run("restart after one Response", func(t *testing.T) {
		h, ids := startSandbox(t, path)
		a := openSandboxSnapshot(t, h, ids)
		checkDelivery(t, h, ids, "Take survey")
		results = "/results/" + strings.Split(snapshotClosePath(t, a), "/")[3]
		finish, answers := prepareResponse(t, a)
		if res := a.PostForm(finish, answers); res.Status != http.StatusSeeOther {
			t.Fatalf("finish: %d", res.Status)
		}
	})
	tick := func(t *testing.T, h *apptest.Harness) {
		h.Clock.Set(time.Date(2027, 1, 11, 0, 1, 12, 0, time.UTC))
		waitForPageMetrics(t, h, "opendx_scheduler_lag_seconds 12")
	}
	t.Run("two simultaneous finishes with retries", func(t *testing.T) {
		h, ids := startSandbox(t, path)
		tick(t, h)
		a := login(t, h, 0)
		waitForPage(t, a, snapshotSettings, participationValue("Overall", 1, 3))
		if a.Get(results).Status != http.StatusNotFound || len(h.SlackOIDC.Messages()) != 0 {
			t.Fatal("published early or repeated invitations")
		}
		var finishers []func()
		for _, i := range []int{1, 2} {
			c := login(t, h, i)
			finish, answers := prepareResponse(t, c)
			finishers = append(finishers, func() {
				if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
					t.Errorf("concurrent finish: %d", res.Status)
				}
			})
		}
		ready := make(chan struct{})
		var wg sync.WaitGroup
		for _, finish := range finishers {
			for range 3 {
				wg.Go(func() { <-ready; finish() })
			}
		}
		close(ready)
		wg.Wait()
		waitForPage(t, a, snapshotSettings, "Closed Snapshot")
		waitForPageMetrics(t, h, "opendx_responses_received_total 2")
		waitForPageMetrics(t, h, `opendx_notifications_sent_total{kind="close"} 3`)
		checkDelivery(t, h, ids, "View results")
	})
	t.Run("restart after publication", func(t *testing.T) {
		h, _ := startSandbox(t, path)
		tick(t, h)
		c := login(t, h, 1)
		if res := c.Get(results); res.Status != http.StatusOK {
			t.Fatalf("published results: %d", res.Status)
		}
		if len(h.SlackOIDC.Messages()) != 0 {
			t.Fatal("replayed Notifications after publication")
		}
		h.Clock.Advance(31 * 24 * time.Hour)
		for _, target := range []string{results, results + "?format=csv", results + "/drivers/documentation/comments"} {
			res := c.Get(target)
			if res.Status != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
				t.Errorf("expired session accessing %s: %d", target, res.Status)
			}
		}
		res := c.SignInWithSlackAt(slackIdentity(seed.People[1]), "/auth/slack?next="+url.QueryEscape(results))
		if res.Status != http.StatusSeeOther || res.Header.Get("Location") != results || c.Get(results).Status != http.StatusOK {
			t.Fatal("fresh Slack sign-in did not restore the results destination")
		}
	})
}

func TestDirectoryOmissionRequiresFreshSignIn(t *testing.T) {
	h, _ := startSandbox(t, filepath.Join(t.TempDir(), "opendx-qa.db"))
	admin := h.Client()
	if r := admin.SignInWithSlack(slackIdentity(seed.People[0])); r.Status != http.StatusSeeOther {
		t.Fatal(r.Status)
	}
	var directory []slack.Person
	for _, p := range seed.People[:3] {
		directory = append(directory, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email})
	}
	syncRoster := func(n int) {
		t.Helper()
		h.SlackOIDC.SetPeople(directory[:n])
		if r := admin.PostForm("/admin/people/sync", nil); r.Status != http.StatusSeeOther {
			t.Fatal(r.Status)
		}
	}
	syncRoster(3)
	who := seed.People[2]
	c := h.Client()
	login := func() {
		t.Helper()
		if r := c.SignInWithSlack(slackIdentity(who)); r.Status != http.StatusSeeOther || !signedInAs(t, c, who) {
			t.Fatal("expected current member to sign in")
		}
	}
	login()
	syncRoster(2)
	if signedInAs(t, c, who) {
		t.Error("absent member retained session")
	}
	syncRoster(3)
	if signedInAs(t, c, who) {
		t.Error("restoring membership revived the old session")
	}
	login()
}
