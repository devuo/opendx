package app_test

import (
	"context"
	"errors"
	"github.com/devuo/opendx/internal/seed"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/slack"
)

func TestDevSlackOutbox(t *testing.T) {
	h := apptest.New(t)
	ctx := context.Background()
	channel, err := h.Slack.OpenDM(ctx, "U123")
	if err != nil {
		t.Fatal(err)
	}
	err = h.Slack.PostMessage(ctx, channel, slack.Message{
		Text: "<script>Snapshot opens Monday</script>", SenderName: "Ada",
		SenderAvatarURL: "https://example.com/ada.png",
	})
	if err != nil {
		t.Fatal(err)
	}
	outbox := h.Client().Get("/dev/slack-outbox")
	if outbox.Status != http.StatusOK {
		t.Fatalf("outbox status = %d", outbox.Status)
	}
	for _, want := range []string{"U123", "&lt;script&gt;Snapshot opens Monday&lt;/script&gt;", "Ada", "https://example.com/ada.png"} {
		if !strings.Contains(outbox.Body, want) {
			t.Errorf("outbox missing %q", want)
		}
	}
}

func TestPeopleSync(t *testing.T) {
	h := apptest.New(t)
	admin := h.Client()
	admin.LoginAs(seed.People[0].SlackUserID)
	other := h.Client()
	other.LoginAs(seed.People[1].SlackUserID)
	const path = "/admin/people"
	const syncPath = path + "/sync"
	person := slack.Person{ID: "UNEW", Name: "Robin Silva", Email: "robin@example.com", AvatarURL: "https://example.com/robin.png", Timezone: "Europe/Lisbon"}
	h.Slack.SetPeople([]slack.Person{person})

	if res := admin.Get(path); res.Status != http.StatusOK || !strings.Contains(res.Body, "Sync now") {
		t.Fatalf("Admin People page = %d: %s", res.Status, res.Body)
	}
	for _, browser := range []*apptest.Client{other, h.Client()} {
		if res := browser.Get(path); res.Status != http.StatusForbidden {
			t.Fatalf("unauthorized People page = %d", res.Status)
		}
		if res := browser.PostForm(syncPath, nil); res.Status != http.StatusForbidden {
			t.Fatalf("unauthorized sync = %d", res.Status)
		}
	}
	if strings.Contains(admin.Get(path).Body, person.Name) {
		t.Fatal("People synced before the first hour")
	}
	h.Clock.Advance(time.Hour)
	waitForPage(t, admin, path, person.Name, person.Email, person.AvatarURL, person.Timezone)
	person.Name = "Robin Santos"
	person.Email = "santos@example.com"
	person.AvatarURL = "https://example.com/santos.png"
	person.Timezone = "America/Toronto"
	h.Slack.SetPeople([]slack.Person{person})
	h.Clock.Advance(time.Hour)
	waitForPage(t, admin, path, person.Name, person.Email, person.AvatarURL, person.Timezone)
	robin := h.Client()
	robin.LoginAs(person.ID)

	person.Deactivated = true
	h.Slack.SetPeople([]slack.Person{person})
	deactivated := h.Clock.Now().Format(time.RFC3339)
	if res := admin.PostForm(syncPath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("Admin sync = %d: %s", res.Status, res.Body)
	}
	waitForPage(t, admin, path, "Deactivated", deactivated)
	if res := robin.PostForm("/dev/login", map[string][]string{"slack_user_id": {person.ID}}); res.Status != http.StatusBadRequest {
		t.Fatalf("deactivated Person's dev login = %d", res.Status)
	}
	if strings.Contains(robin.Get("/").Body, "Signed in as") {
		t.Fatal("deactivated Person can still use their session")
	}
	h.Clock.Advance(time.Minute)
	if res := admin.PostForm(syncPath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("repeated sync = %d", res.Status)
	}
	waitForPage(t, admin, path, deactivated)

	person.Deactivated = false
	h.Slack.SetPeople([]slack.Person{person})
	if res := admin.PostForm(syncPath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("reactivation sync = %d", res.Status)
	}
	waitForPage(t, admin, path, "Reactivated", h.Clock.Now().Format(time.RFC3339))
	robin.LoginAs(person.ID)
}

func waitForPage(t *testing.T, browser *apptest.Client, path string, wants ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		res := browser.Get(path)
		found := res.Status == http.StatusOK
		for _, want := range wants {
			found = found && strings.Contains(res.Body, want)
		}
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s missing %q (%d): %s", path, wants, res.Status, res.Body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSlackMetrics(t *testing.T) {
	h := apptest.New(t)
	admin := h.Client()
	admin.LoginAs(seed.People[0].SlackUserID)

	if res := admin.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("successful sync = %d", res.Status)
	}
	h.Slack.SetListError(errors.New("workspace unavailable"))
	if res := admin.PostForm("/admin/people/sync", nil); res.Status != http.StatusInternalServerError {
		t.Fatalf("failed sync = %d", res.Status)
	}
	metrics := h.GetMetrics()
	for _, want := range []string{
		`opendx_slack_api_calls_total{method="users.list"} 2`,
		`opendx_slack_api_errors_total{method="users.list"} 1`,
	} {
		if !strings.Contains(metrics.Body, want) {
			t.Errorf("metrics missing %s", want)
		}
	}
	public := h.Client().Get("/metrics")
	if public.Status != http.StatusNotFound {
		t.Fatalf("public metrics = %d", public.Status)
	}
}

func TestSlackOutboxAvailability(t *testing.T) {
	t.Run("with bot token", func(t *testing.T) {
		h := apptest.New(t, apptest.WithConfig(func(c *app.Config) {
			c.DevLogin = false
			c.SlackBotToken = "xoxb-fake-bot-token"
		}))
		if res := h.Client().Get("/dev/slack-outbox"); res.Status != http.StatusNotFound {
			t.Fatalf("outbox with bot token = %d", res.Status)
		}
	})
	t.Run("on Fly", func(t *testing.T) {
		h := apptest.New(t, apptest.WithConfig(func(c *app.Config) {
			c.DevLogin = false
			c.FlyAppName = "opendx-test"
			c.SlackBotToken = "xoxb-fake-bot-token"
			c.SlackClientID = "123.456"
			c.SlackClientSecret = "test-secret"
		}))
		if res := h.Client().Get("/dev/slack-outbox"); res.Status != http.StatusNotFound {
			t.Fatalf("outbox on Fly = %d", res.Status)
		}
	})
}

func TestPeopleSyncBootstrapsAdmin(t *testing.T) {
	h := apptest.New(t, apptest.WithoutSeed(), apptest.WithConfig(func(c *app.Config) {
		c.BootstrapAdminEmail = "Robin@example.com"
	}))
	robin := slack.Person{ID: "UROBIN", Name: "Robin", Email: "robin@example.com"}
	h.Slack.SetPeople([]slack.Person{robin})
	h.Clock.Advance(time.Hour)
	waitForPage(t, h.Client(), "/dev/login", robin.Email)
	admin := h.Client()
	admin.LoginAs(robin.ID)
	if res := admin.Get("/admin/people"); res.Status != http.StatusOK {
		t.Fatalf("bootstrapped Admin People page = %d", res.Status)
	}
}

func TestSeedRetainsDevAdminAfterUpgrade(t *testing.T) {
	h := apptest.New(t, apptest.WithoutSeed())
	first := seed.People[0]
	h.Slack.SetPeople([]slack.Person{{ID: first.SlackUserID, Name: first.Name, Email: first.Email}})
	h.Clock.Advance(time.Hour)
	waitForPage(t, h.Client(), "/dev/login", first.Email)

	restarted := apptest.New(t, apptest.WithDatabase(h.DatabasePath))
	dev := restarted.Client()
	dev.LoginAs(first.SlackUserID)
	if res := dev.Get("/admin/people"); res.Status != http.StatusOK {
		t.Fatalf("seeded Admin after upgrade = %d", res.Status)
	}
}
