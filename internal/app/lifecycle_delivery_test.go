package app_test

import (
	"errors"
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

func TestSnapshotKickoffDeliversToEachRespondent(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	scheduleAndOpen(t, h, c)
	snapshotID := strings.Split(snapshotClosePath(t, c), "/")[3]
	waitForPage(t, c, "/dev/slack-outbox", "Take survey")
	waitForDeliveries(t, h, countPeopleInTeams())
	for _, p := range seed.People {
		count := 0
		for _, delivery := range h.Slack.Outbox() {
			if delivery.Recipient != p.SlackUserID {
				continue
			}
			count++
			if !strings.Contains(delivery.Title, "developer experience survey") || !strings.Contains(delivery.Title, strings.Fields(p.Name)[0]) || !strings.Contains(delivery.Context, "Friday, January 15") ||
				!strings.Contains(delivery.Context, "Comments show your name") || !strings.Contains(delivery.Text, "slows you down") {
				t.Errorf("missing personalized kickoff, privacy or deadline: %+v", delivery)
			}
			if delivery.Action == nil || delivery.Action.Label != "Take survey" ||
				delivery.Action.URL != h.URL+"/survey/"+snapshotID {
				t.Errorf("missing survey button for %s: %+v", p.Name, delivery.Action)
			}
		}
		if (p.Team != "" && count != 1) || (p.Team == "" && count != 0) {
			t.Errorf("%s received %d kickoff messages", p.Name, count)
		}
	}
	for _, delivery := range h.Slack.Outbox() {
		if delivery.Action == nil {
			continue
		}
		respondent := h.Client()
		respondent.LoginAs(delivery.Recipient)
		path := strings.TrimPrefix(delivery.Action.URL, h.URL)
		if page := respondent.Get(path); page.Status != http.StatusOK || !strings.Contains(page.Body, "Rate the Drivers") {
			t.Fatalf("opening the kickoff link: %d %s", page.Status, page.Body)
		}
		break
	}
}

func countPeopleInTeams() int {
	count := 0
	for _, p := range seed.People {
		if p.Team != "" {
			count++
		}
	}
	return count
}

func waitForDeliveries(t *testing.T, h *apptest.Harness, count int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.Slack.Outbox()) >= count {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("got %d Slack messages, want %d", len(h.Slack.Outbox()), count)
}

func TestSnapshotCloseDeliversResultsToActivePeopleAfterRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "opendx.db")
	t.Run("kickoff before restart", func(t *testing.T) {
		h := apptest.New(t, apptest.WithDatabase(dbPath))
		scheduleAndOpen(t, h, admin(t, h))
		waitForDeliveries(t, h, countPeopleInTeams())
	})

	h := apptest.New(t, apptest.WithDatabase(dbPath), apptest.WithoutSeed())
	c := admin(t, h)
	workspace := make([]slack.Person, 0, len(seed.People))
	for i, p := range seed.People {
		workspace = append(workspace, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email, Deactivated: i == 1})
	}
	h.Slack.SetPeople(workspace)
	if res := c.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("sync: %d %s", res.Status, res.Body)
	}
	closePath := snapshotClosePath(t, c)
	snapshotID := strings.Split(closePath, "/")[3]
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := c.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close: %d %s", res.Status, res.Body)
	}
	waitForDeliveries(t, h, len(seed.People)-1)
	recipients := map[string]int{}
	for _, delivery := range h.Slack.Outbox() {
		if delivery.Action != nil && delivery.Action.Label == "View results" {
			if delivery.Title != "Developer experience survey results · January 11, 2027" || !strings.Contains(delivery.Text, "everyone who") || !strings.Contains(delivery.Context, "Team") ||
				delivery.Action.URL != h.URL+"/results/"+snapshotID {
				t.Errorf("unexpected close message: %+v", delivery)
			}
			recipients[delivery.Recipient]++
		} else {
			t.Errorf("unexpected Notification after restart: %+v", delivery)
		}
	}
	for i, p := range seed.People {
		want := 1
		if i == 1 {
			want = 0
		}
		if recipients[p.SlackUserID] != want {
			t.Errorf("%s received %d close messages, want %d", p.Name, recipients[p.SlackUserID], want)
		}
	}
}

func TestSnapshotLifecycleMessageEditingAndSender(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	sender := seed.People[1]
	const avatar = "https://example.com/ben.png"
	workspace := make([]slack.Person, 0, len(seed.People))
	for _, p := range seed.People {
		workspace = append(workspace, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email, AvatarURL: avatar})
	}
	h.Slack.SetPeople(workspace)
	if res := c.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("sync: %d %s", res.Status, res.Body)
	}
	const path = snapshotSettings + "/messages"
	waitForPage(t, c, snapshotSettings, "Snapshot begins", "Snapshot closes", ">Write</button>", ">Preview</button>")
	form := url.Values{
		"sender": {sender.SlackUserID},
		"begins": {"*Ready* to begin!"},
		"closes": {"_Thanks_ for answering!"},
	}
	preview := c.PostForm(path+"/preview", form)
	if preview.Status != http.StatusOK || !strings.Contains(preview.Body, "<strong>Ready</strong>") ||
		!strings.Contains(preview.Body, "<em>Thanks</em>") {
		t.Fatalf("preview: %d %s", preview.Status, preview.Body)
	}
	unsafe := c.PostForm(path+"/preview", url.Values{"begins": {"<script>alert(1)</script> <javascript:alert(1)|click>"}})
	if unsafe.Status != http.StatusOK || strings.Contains(unsafe.Body, "<script>") || strings.Contains(unsafe.Body, "href=") {
		t.Fatalf("unsafe preview: %d %s", unsafe.Status, unsafe.Body)
	}
	if res := c.PostForm(path, form); res.Status != http.StatusSeeOther {
		t.Fatalf("save messages: %d %s", res.Status, res.Body)
	}
	waitForPage(t, c, snapshotSettings, form.Get("begins"), form.Get("closes"), `value="`+sender.SlackUserID+`" selected`)
	scheduleAndOpen(t, h, c)
	waitForDeliveries(t, h, countPeopleInTeams())
	closePath := snapshotClosePath(t, c)
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := c.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close: %d %s", res.Status, res.Body)
	}
	waitForDeliveries(t, h, countPeopleInTeams()+len(seed.People))
	for _, delivery := range h.Slack.Outbox() {
		wantText := form.Get("begins")
		if delivery.Action.Label == "View results" {
			wantText = form.Get("closes")
		} else if delivery.Recipient == seed.People[0].SlackUserID {
			wantText += "\n\nTrack Participation in Snapshot settings."
		}
		if delivery.Text != wantText || delivery.SenderName != sender.Name || delivery.SenderAvatarURL != avatar {
			t.Errorf("unexpected message: %+v", delivery)
		}
	}
}

// A stale batch can include every kickoff even though the Snapshot has
// closed while the scheduler was waiting for the first DM to open.
func TestCloseWhileOpeningKickoffDM(t *testing.T) {
	for _, via := range []string{"web", "MCP", "last Response"} {
		t.Run(via, func(t *testing.T) {
			h := apptest.New(t)
			a := admin(t, h)
			opened, resume := h.Slack.PauseNextOpenDM()
			t.Cleanup(resume)
			scheduleAndOpen(t, h, a)
			select {
			case <-opened:
			case <-time.After(5 * time.Second):
				t.Fatal("scheduler did not open a DM")
			}
			if via == "last Response" {
				for _, p := range seed.People {
					if p.Team != "" {
						finishSeededResponse(t, h, p.SlackUserID)
					}
				}
			} else {
				h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
				if via == "MCP" {
					s := connectMCPAdmin(t, h, activePerson(t, true))
					var status struct {
						SnapshotID int `json:"snapshot_id"`
					}
					mustCall(t, s, "get_response_rate", nil, &status)
					mustCall(t, s, "close_snapshot", map[string]any{"snapshot_id": status.SnapshotID, "confirm": true}, nil)
				} else if res := a.PostForm(snapshotClosePath(t, a), nil); res.Status != http.StatusSeeOther {
					t.Fatalf("close: %d %s", res.Status, res.Body)
				}
			}
			waitForPage(t, a, snapshotSettings, "Closed Snapshot")
			waitForPage(t, a, "/", fmt.Sprintf("%d expired", countPeopleInTeams()))
			resume()
			waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="close"} %d`, len(seed.People)))
			for _, dm := range h.Slack.Outbox() {
				if dm.Action == nil || dm.Action.Label != "View results" {
					t.Fatalf("unexpected Notification after close: %+v", dm)
				}
			}
		})
	}
}

func TestKickoffPostFailureAcrossRestart(t *testing.T) {
	for _, tc := range []struct {
		name        string
		err         error
		wantRetried int
		wantStatus  string
	}{
		{"rate limit", slack.ErrRateLimited, countPeopleInTeams(), fmt.Sprintf("%d pending", countPeopleInTeams())},
		{"lost response", errors.New("connection reset"), 0, "1 unconfirmed"},
		{"rejected", slack.ErrRejected, 0, "1 failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "opendx.db")
			t.Run("before restart", func(t *testing.T) {
				h := apptest.New(t, apptest.WithDatabase(path))
				h.Slack.FailNextPost(tc.err)
				a := admin(t, h)
				scheduleAndOpen(t, h, a)
				waitForPageMetrics(t, h, `opendx_slack_api_errors_total{method="chat.postMessage"} 1`)
				if tc.wantRetried == 0 {
					waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="kickoff"} %d`, countPeopleInTeams()-1))
				}
				waitForPage(t, a, "/", tc.wantStatus)
			})
			h := apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
			// Closing the Snapshot produces an observable end of the pending pass.
			a := admin(t, h)
			if tc.wantRetried > 0 {
				waitForDeliveries(t, h, tc.wantRetried)
			}
			h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
			if res := a.PostForm(snapshotClosePath(t, a), nil); res.Status != http.StatusSeeOther {
				t.Fatalf("close: %d %s", res.Status, res.Body)
			}
			waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="close"} %d`, len(seed.People)))
			waitForPageMetrics(t, h, fmt.Sprintf(`opendx_notifications_sent_total{kind="kickoff"} %d`, tc.wantRetried))
		})
	}
}

// A slow chat.postMessage must not keep the SQLite write lock.
func TestKickoffPostAllowsUnrelatedWrite(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	posting, resume := h.Slack.PauseNextPost()
	t.Cleanup(resume)
	scheduleAndOpen(t, h, a)
	select {
	case <-posting:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not post a DM")
	}
	if res := scheduleSnapshot(a, "2027-01-18", "1"); res.Status != http.StatusSeeOther {
		t.Fatalf("scheduling a Draft during a post: %d %s", res.Status, res.Body)
	}
	resume()
	waitForDeliveries(t, h, countPeopleInTeams())
}

func TestScheduledReminderUsesChosenSender(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	sender := seed.People[1]
	if res := c.PostForm(snapshotSettings+"/messages", url.Values{"sender": {sender.SlackUserID}, "begins": {"Let's begin"}, "closes": {"Thanks"}}); res.Status != http.StatusSeeOther {
		t.Fatal(res.Status)
	}
	scheduleAndOpenForWeeks(t, h, c, "2")
	waitForDeliveries(t, h, countPeopleInTeams())
	if !strings.Contains(h.Slack.Outbox()[0].Context, "Friday, January 22") {
		t.Fatal("missing second Friday")
	}
	if res := c.PostForm(snapshotSettings+"/reminders", url.Values{"frequency": {"daily"}, "delivery_time": {"13:30"}}); res.Status != http.StatusSeeOther {
		t.Fatal(res.Status)
	}
	h.Clock.Set(time.Date(2027, 1, 12, 13, 30, 25, 0, time.UTC))
	waitForDeliveries(t, h, 2*countPeopleInTeams())
	for _, dm := range h.Slack.Outbox()[countPeopleInTeams():] {
		if dm.SenderName != sender.Name {
			t.Errorf("reminder from %q, want %q", dm.SenderName, sender.Name)
		}
	}
}
