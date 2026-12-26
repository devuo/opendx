package app_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
)

func TestPilotLinkSignIns(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	id := strings.Split(snapshotClosePath(t, a), "/")[3]
	who := slackIdentity(activePerson(t, false))
	signIn := func(path string) *apptest.Client {
		t.Helper()
		c := h.Client()
		res := c.SignInWithSlackAt(who, "/auth/slack?next="+url.QueryEscape(path))
		if res.Status != http.StatusSeeOther || res.Header.Get("Location") != path {
			t.Fatalf("redirect to %s failed: %d", path, res.Status)
		}
		return c
	}
	check := func(destination string, started, landed int) {
		t.Helper()
		for stage, n := range map[string]int{"started": started, "landed": landed} {
			waitForPageMetrics(t, h, fmt.Sprintf(`opendx_link_signins_total{destination="%s",stage="%s"} %d`, destination, stage, n))
		}
	}
	survey := "/survey/" + id
	c := signIn(survey)
	check("survey", 1, 0)
	for range 2 {
		if got := c.Get(survey); got.Status != http.StatusOK {
			t.Fatal(got.Status)
		}
	}
	check("survey", 1, 1)
	missing := "/results/99999"
	if got := signIn(missing).Get(missing); got.Status == http.StatusOK {
		t.Fatal("missing Snapshot loaded")
	}
	check("results", 1, 0)
	results := "/results/1"
	if got := signIn(results).Get(results); got.Status != http.StatusOK {
		t.Fatal(got.Status)
	}
	check("results", 2, 1)
	expired := signIn(survey)
	h.Clock.Advance(2 * time.Minute)
	expired.Get(survey)
	h.Client().SignInWithSlack(who)
	h.Client().SignInWithSlackAt(who, "/auth/slack?next=/admin/people")
	h.SlackOIDC.CancelSignIns()
	h.Client().SignInWithSlackAt(who, "/auth/slack?next="+url.QueryEscape(survey))
	check("survey", 3, 1)
	check("results", 2, 1)
}

func TestPilotExchangeErrorIsPrivate(t *testing.T) {
	h := apptest.New(t)
	const secret = "private-fake-token-error-content"
	h.SlackOIDC.FailTokenExchange(secret)
	res := h.Client().SignInWithSlack(slackIdentity(activePerson(t, false)))
	if res.Status != http.StatusBadRequest {
		t.Fatal(res.Status)
	}
	if strings.Contains(strings.Join(h.Logs.Lines(), "\n")+res.Body+h.GetMetrics().Body, secret) {
		t.Fatal("Slack token error body escaped into logs, response or metrics")
	}
}

func TestPilotSnapshotIndicators(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	setEligiblePeople(t, h, a, 4)
	scheduleAndOpen(t, h, a)
	waitForPageMetrics(t, h, `opendx_latest_invitations{status="confirmed"} 4`)
	finishSeededResponse(t, h, activePerson(t, false).SlackUserID)
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(snapshotClosePath(t, a), nil); res.Status != http.StatusSeeOther {
		t.Fatal(res.Status)
	}
	waitForPageMetrics(t, h, "opendx_last_closed_participation_ratio 0.25")
	waitForPageMetrics(t, h, "opendx_snapshots_below_minimum 0")
	waitForPageMetrics(t, h, "opendx_confirmed_late_kickoffs 0")
}

// Current opendx cannot create a closed Snapshot with no Respondents or send
// after close. Exercise the historical checks using a pre-existing database.
func TestPilotHistoryUsesInstantsAndConfirmedAttempts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	t.Run("initialize", func(t *testing.T) {
		apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
	})
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	closed := time.Date(2026, 12, 19, 0, 0, 0, 100, time.UTC)
	if _, err := db.Exec(`INSERT INTO snapshots (id,state,send_date,weeks,closed_at)
		VALUES (1,'Closed',?,1,?)`, closed.AddDate(0, 0, -5), closed); err != nil {
		t.Fatal(err)
	}
	for i, attempt := range []struct {
		status string
		at     time.Time
	}{
		{"sent", closed.Add(-time.Nanosecond).In(time.FixedZone("EET", 2*3600))},
		{"sent", closed},
		{"sent", closed.Add(time.Nanosecond).In(time.FixedZone("EST", -5*3600))},
		{"uncertain", closed.Add(time.Hour)},
		{"failed", closed.Add(time.Hour)},
		{"", closed.Add(time.Hour)},
	} {
		if _, err := db.Exec(`INSERT INTO notification_deliveries
			(snapshot_id,kind,recipient,text,sender_name,sender_avatar_url,attempted,attempted_at,status)
			VALUES (1,'kickoff',?,'','','',true,?,?)`, fmt.Sprintf("test-%d", i), attempt.at, attempt.status); err != nil {
			t.Fatal(err)
		}
	}
	h := apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
	waitForPageMetrics(t, h, "opendx_snapshots_below_minimum 1")
	waitForPageMetrics(t, h, "opendx_confirmed_late_kickoffs 1")
	waitForPageMetrics(t, h, "opendx_last_closed_participation_ratio NaN")
	waitForPageMetrics(t, h, `opendx_latest_invitations{status="unconfirmed"} 2`)
}
