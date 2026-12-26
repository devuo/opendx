package app_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestOverviewDeliveryStatusIsAdminOnly(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	h.Slack.SetDMError(errors.New("temporarily unavailable"), seed.People[1].SlackUserID)
	scheduleAndOpen(t, h, c)
	n := countPeopleInTeams()
	waitForFailedKickoffDMs(t, h, 1)
	waitForPage(t, c, "/", "Slack delivery", fmt.Sprintf("%d confirmed", n-1), "1 pending")
	member := h.Client()
	member.LoginAs(seed.People[1].SlackUserID)
	if strings.Contains(member.Get("/").Body, "Slack delivery") {
		t.Fatal("member saw delivery details")
	}
	h.Slack.SetDMError(nil)
	h.Clock.Advance(time.Minute)
	waitForPage(t, c, "/", fmt.Sprintf("%d confirmed", n), "0 pending")
}

// Upgrade a real pre-status schema. A legacy attempt is ambiguous. A stale
// invitation expires, while outstanding results still have to be sent once.
func TestLegacyDeliveriesAcrossMigrationAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opendx.db")
	old := legacyDatabase(t, path, "_add_snapshot_reschedule_required.sql")
	defer old.Close()
	for _, stmt := range []string{
		"INSERT INTO snapshots (id,state,send_date,weeks,closed_at) VALUES (1,'Closed','2026-09-07',1,'2026-09-12')",
		`INSERT INTO notification_deliveries
    (snapshot_id,kind,recipient,text,sender_name,sender_avatar_url,attempted,attempted_at)
   VALUES (1,'kickoff','U1','attempted','','',1,'2026-09-07'),
          (1,'kickoff','U2','pending','','',0,NULL),
          (1,'close','U1','attempted results','','',1,'2026-09-12'),
          (1,'close','U2','pending results','','',0,NULL)`,
	} {
		if _, err := old.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"upgrade", "restart"} {
		t.Run(name, func(t *testing.T) {
			h := apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
			waitForPageMetrics(t, h, `opendx_latest_invitations{status="expired"} 1`)
			waitForPageMetrics(t, h, `opendx_latest_invitations{status="unconfirmed"} 1`)
			waitForPageMetrics(t, h, `opendx_latest_invitations{status="confirmed"} 0`)
			got := h.Slack.Outbox()
			if len(got) != 1-i || (len(got) > 0 && (got[0].Text != "pending results" || got[0].Action == nil || !strings.HasSuffix(got[0].Action.URL, "/results/1"))) {
				t.Fatalf("unexpected deliveries: %+v", got)
			}
		})
	}
}
