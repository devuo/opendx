package app_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

func TestAttrition(t *testing.T) {
	h := apptest.New(t)
	h.Clock.Set(time.Date(2027, time.January, 15, 11, 0, 0, 0, time.UTC))
	a := admin(t, h)
	reader := h.Client()
	reader.LoginAs(activePerson(t, false).SlackUserID)

	const path = "/organization/attrition"
	if got := h.Client().Get(path); got.Status != http.StatusForbidden {
		t.Fatalf("signed-out status = %d", got.Status)
	}
	for _, c := range []*apptest.Client{a, reader} {
		if !navHas(t, c.Get("/").Body, "/organization/attrition") {
			t.Fatal("the navigation is missing Organization")
		}
		if got := c.Get(path); got.Status != http.StatusOK || !strings.Contains(got.Body, "No Team deactivations were recorded") {
			t.Fatalf("signed-in empty view = %d: %s", got.Status, got.Body)
		}
	}

	platform := createTeam(t, a, "Platform Attrition", "")
	delivery := createTeam(t, a, "Delivery Attrition", platform)
	who := seed.People[2]
	assign := func(team string) {
		t.Helper()
		if got := a.PostForm("/admin/people/"+who.SlackUserID+"/team", url.Values{"team_id": {teamID(t, team)}}); got.Status != http.StatusSeeOther {
			t.Fatalf("assign Team: %d %s", got.Status, got.Body)
		}
	}
	assign(platform)
	sync := func(month time.Month, deactivated bool) {
		t.Helper()
		h.Slack.SetPeople([]slack.Person{
			{ID: who.SlackUserID, Name: who.Name, Email: who.Email, Deactivated: deactivated},
			{ID: "UNOATTRITION", Name: "Unassigned Person", Deactivated: true},
		})
		h.Clock.Set(time.Date(2027, month, 15, 12, 0, 0, 0, time.UTC))
		a.LoginAs(activePerson(t, true).SlackUserID)
		if got := a.PostForm("/admin/people/sync", nil); got.Status != http.StatusSeeOther {
			t.Fatalf("Slack sync: %d %s", got.Status, got.Body)
		}
	}
	sync(time.January, true)
	sync(time.February, false)
	sync(time.April, true)
	sync(time.May, false)
	assign(delivery)
	sync(time.July, true)
	sync(time.August, true)
	sync(time.September, false)
	sync(time.October, true)
	sync(time.November, true)
	reader.LoginAs(activePerson(t, false).SlackUserID)

	for _, query := range []string{"?months=5", "?grouping=weekly"} {
		if got := reader.Get(path + query); got.Status != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", query, got.Status)
		}
	}

	for _, tc := range []struct {
		query string
		want  []string
		omit  []string
	}{
		{"", []string{"Sep 2027", "Oct 2027", "Nov 2027", "Delivery Attrition</th><td>0</td><td>0</td><td>1</td><td>0</td>"}, []string{"Jul 2027", "Platform Attrition"}},
		{"?months=3&grouping=quarterly", []string{"Q3 2027", "Q4 2027", "Delivery Attrition</th><td>0</td><td>1</td>"}, []string{"Q2 2027"}},
		{"?months=6&grouping=monthly", []string{"May 2027", "Nov 2027", "Delivery Attrition</th><td>0</td><td>0</td><td>1</td><td>0</td><td>0</td><td>1</td><td>0</td>"}, []string{"Apr 2027"}},
		{"?months=6&grouping=quarterly", []string{"Q2 2027", "Q3 2027", "Q4 2027", "Delivery Attrition</th><td>0</td><td>1</td><td>1</td>"}, []string{"Q1 2027", "Platform Attrition"}},
		{"?months=12&grouping=monthly", []string{"Nov 2026", "Jan 2027", "Nov 2027", "Platform Attrition</th><td>0</td><td>0</td><td>1</td><td>0</td><td>0</td><td>1</td>"}, []string{"Oct 2026"}},
		{"?months=12&grouping=quarterly", []string{"Q1 2027", "Platform Attrition</th><td>0</td><td>1</td><td>1</td><td>0</td><td>0</td>", "Delivery Attrition</th><td>0</td><td>0</td><td>0</td><td>1</td><td>1</td>"}, nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			got := reader.Get(path + tc.query)
			if got.Status != http.StatusOK {
				t.Fatalf("status = %d", got.Status)
			}
			for _, want := range tc.want {
				if !strings.Contains(got.Body, want) {
					t.Errorf("missing %q in %s", want, got.Body)
				}
			}
			for _, omit := range append(tc.omit, who.Name, "Unassigned Person") {
				if strings.Contains(got.Body, omit) {
					t.Errorf("unexpected %q", omit)
				}
			}
		})
	}
}
