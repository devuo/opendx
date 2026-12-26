package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
)

func TestSurveyResumeAndCompletionNavigation(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	scheduleAndOpen(t, h, a)
	person := seed.People[1].SlackUserID
	first := h.Client()
	first.LoginAs(person)
	path := surveyPath(t, first)
	finish, answers := prepareResponse(t, first)

	// A new session resumes the same draft, including from the original DM.
	second := h.Client()
	second.LoginAs(person)
	checkInvitation := func(c *apptest.Client, want bool) {
		t.Helper()
		home := c.Get("/")
		if home.Status != http.StatusOK {
			t.Fatalf("Overview: HTTP %d", home.Status)
		}
		nav := parseShell(t, home.Body)
		for _, links := range [][]navLink{nav.Drawer, nav.Sidebar} {
			if got := slices.Contains(labels(links, ""), "Survey"); got != want {
				t.Errorf("Survey in navigation = %t, want %t", got, want)
			}
		}
		if got := strings.Contains(home.Body, `href="/survey"`); got != want {
			t.Errorf("Overview invites this Person to answer = %t, want %t", got, want)
		}
	}
	checkInvitation(second, true)
	for _, link := range []string{"/survey", path} {
		if page := second.Get(link); page.Status != http.StatusOK || surveyFormAction(t, page) != finish || !strings.Contains(page.Body, "Last few questions") {
			t.Fatalf("%s did not resume the saved draft", link)
		}
	}
	if res := second.PostForm(finish, answers); res.Status != http.StatusSeeOther {
		t.Fatalf("finish: HTTP %d", res.Status)
	}
	checkInvitation(first, false)
	other := h.Client()
	other.LoginAs(seed.People[2].SlackUserID)
	checkInvitation(other, true)

	// The original link still confirms completion without showing answers.
	checkReceipt := func() {
		t.Helper()
		page := first.Get(path)
		if page.Status != http.StatusOK || !strings.Contains(page.Body, "Your Response was recorded") || strings.Contains(page.Body, "Improve this Driver") || strings.Contains(page.Body, "<form") {
			t.Fatalf("expected a confirmation only at %s, HTTP %d", path, page.Status)
		}
	}
	checkReceipt()
	closePath := snapshotClosePath(t, a)
	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close: HTTP %d", res.Status)
	}
	checkReceipt()
}
