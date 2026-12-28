package app_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

func TestLifecyclePreviewShowsSlackMessageStructure(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	preview := c.PostForm(snapshotSettings+"/messages/preview", url.Values{
		"begins": {"*Your input* matters."},
		"closes": {"Read the _highlights_."},
	})
	if preview.Status != http.StatusOK {
		t.Fatalf("preview: %d %s", preview.Status, preview.Body)
	}
	remaining := preview.Body
	for _, part := range []string{
		"OpenDX", "Alex, the developer experience survey is open", "<strong>Your input</strong> matters.",
		"Due on the survey deadline", "Ratings appear in groups. Comments show your name.", "Take survey",
		"OpenDX", "Developer experience survey results",
		"Read the <em>highlights</em>.", "Review the results with your Team and choose one thing to improve.", "View results",
	} {
		var found bool
		_, remaining, found = strings.Cut(remaining, part)
		if !found {
			t.Fatalf("missing or misplaced %q in preview: %s", part, preview.Body)
		}
	}
}

func TestLifecyclePreviewUsesActiveSender(t *testing.T) {
	h := apptest.New(t)
	c := admin(t, h)
	sender := seed.People[1]
	const avatar = "https://example.com/ben.png"
	workspace := make([]slack.Person, 0, len(seed.People))
	for _, p := range seed.People {
		workspace = append(workspace, slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email})
	}
	workspace[1].AvatarURL = avatar
	workspace[2].AvatarURL = "javascript:alert(1)"
	const path = snapshotSettings + "/messages/preview"
	for _, inactive := range []bool{false, true} {
		workspace[1].Deactivated = inactive
		h.Slack.SetPeople(workspace)
		if res := c.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
			t.Fatalf("sync: %d %s", res.Status, res.Body)
		}
		if !inactive {
			badAvatar := c.PostForm(path, url.Values{"sender": {workspace[2].ID}})
			if badAvatar.Status != http.StatusOK || strings.Contains(badAvatar.Body, "javascript:") || !strings.Contains(badAvatar.Body, workspace[2].Name) {
				t.Fatalf("expected sender without unsafe avatar: %s", badAvatar.Body)
			}
		}
		res := c.PostForm(path, url.Values{"sender": {sender.SlackUserID}, "begins": {" "}, "closes": {"Thanks!"}})
		if res.Status != http.StatusOK || !strings.Contains(res.Body, "Enter a message") {
			t.Fatalf("blank draft: %d %s", res.Status, res.Body)
		}
		if inactive {
			if strings.Contains(res.Body, sender.Name) || strings.Contains(res.Body, avatar) || !strings.Contains(res.Body, "OpenDX") {
				t.Fatalf("expected bot fallback: %s", res.Body)
			}
		} else if strings.Count(res.Body, sender.Name) != 2 || strings.Count(res.Body, `src="`+avatar+`"`) != 2 {
			t.Fatalf("expected selected sender on both messages: %s", res.Body)
		}
	}
}
