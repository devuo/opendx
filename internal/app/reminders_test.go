package app_test

import (
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

func TestRespondentRemindersStopAfterResponse(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	waitForDeliveries(t, h, countPeopleInTeams())
	form := url.Values{"frequency": {"daily"}, "delivery_time": {"13:30"}}
	if res := a.PostForm(snapshotSettings+"/reminders", form); res.Status != http.StatusSeeOther {
		t.Fatalf("saving reminder settings: %d %s", res.Status, res.Body)
	}
	waitForPage(t, a, snapshotSettings, "Respondent reminders", "13:30")

	responded := seed.People[1].SlackUserID
	c := h.Client()
	c.LoginAs(responded)
	finish, answers := prepareResponse(t, c)
	if res := c.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("recording Response: %d %s", res.Status, res.Body)
	}

	h.Clock.Set(time.Date(2027, 1, 12, 13, 30, 25, 0, time.UTC))
	waitForDeliveries(t, h, 2*countPeopleInTeams()-1)
	for _, delivery := range h.Slack.Outbox()[countPeopleInTeams():] {
		if delivery.Recipient == responded || delivery.Action == nil || !strings.Contains(delivery.Action.URL, "/survey/") {
			t.Errorf("unexpected reminder: %+v", delivery)
		}
	}
	waitForPageMetrics(t, h, reminderCountMetric(countPeopleInTeams()-2))
	waitForPageMetrics(t, h, "opendx_scheduler_lag_seconds 25")
}

func reminderCountMetric(count int) string {
	return fmt.Sprintf(`opendx_notifications_sent_total{kind="reminder"} %d`, count)
}

func waitForPageMetrics(t *testing.T, h *apptest.Harness, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(h.GetMetrics().Body, "\n"+want+"\n") {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("missing metric %q", want)
}

func TestRespondentRemindersAreNotRepeatedAfterRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "opendx.db")
	var west string
	t.Run("deliver to Respondents whose local time is due", func(t *testing.T) {
		h := apptest.New(t, apptest.WithDatabase(dbPath))
		a := admin(t, h)
		for _, p := range seed.People {
			if p.Team != "" {
				west = p.SlackUserID
				break
			}
		}
		workspace := make([]slack.Person, 0, len(seed.People))
		for _, p := range seed.People {
			person := slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email}
			if person.ID == west {
				person.Timezone = "America/Los_Angeles"
			}
			workspace = append(workspace, person)
		}
		h.Slack.SetPeople(workspace)
		if res := a.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
			t.Fatalf("sync: %d %s", res.Status, res.Body)
		}
		form := url.Values{"frequency": {"daily"}, "delivery_time": {"09:00"}}
		if res := a.PostForm(snapshotSettings+"/reminders", form); res.Status != http.StatusSeeOther {
			t.Fatalf("saving reminder settings: %d %s", res.Status, res.Body)
		}
		scheduleAndOpen(t, h, a)
		waitForDeliveries(t, h, countPeopleInTeams())
		h.Clock.Set(time.Date(2027, 1, 12, 9, 0, 0, 0, time.UTC))
		waitForDeliveries(t, h, 2*countPeopleInTeams()-1)
		for _, delivery := range h.Slack.Outbox()[countPeopleInTeams():] {
			if delivery.Recipient == west {
				t.Fatalf("reminder delivered before recipient’s local delivery time")
			}
		}
	})

	h := apptest.New(t, apptest.WithDatabase(dbPath), apptest.WithoutSeed())
	h.Clock.Set(time.Date(2027, 1, 12, 17, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, 1)
	h.Clock.Set(time.Date(2027, 1, 13, 17, 0, 0, 0, time.UTC))
	waitForDeliveries(t, h, 1+countPeopleInTeams())
	waitForPageMetrics(t, h, reminderCountMetric(countPeopleInTeams()-1))
	deliveries := h.Slack.Outbox()
	if len(deliveries) != 1+countPeopleInTeams() || deliveries[0].Recipient != west {
		t.Fatalf("expected one reminder on restart for %s and a new day of reminders, got %d messages", west, len(deliveries))
	}
}
