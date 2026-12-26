package app_test

import (
	"net/url"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestSlackManifestScopes pins the Slack app manifest to exactly the agreed
// scopes, so a new scope can't be added without changing this test.
func TestSlackManifestScopes(t *testing.T) {
	raw, err := os.ReadFile("../../slack-manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Features struct {
			BotUser *struct {
				DisplayName string `yaml:"display_name"`
			} `yaml:"bot_user"`
		} `yaml:"features"`
		OAuth struct {
			RedirectURLs []string `yaml:"redirect_urls"`
			Scopes       struct {
				Bot  []string `yaml:"bot"`
				User []string `yaml:"user"`
			} `yaml:"scopes"`
		} `yaml:"oauth_config"`
		Settings map[string]any `yaml:"settings"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest isn't valid YAML: %v", err)
	}

	sameSet := func(name string, got, want []string) {
		t.Helper()
		got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
		if !slices.Equal(got, want) {
			t.Errorf("%s scopes = %v, want exactly %v", name, got, want)
		}
	}
	sameSet("bot", m.OAuth.Scopes.Bot, []string{"chat:write", "chat:write.customize", "im:write", "users:read", "users:read.email"})
	sameSet("user at bot installation", m.OAuth.Scopes.User, nil)

	if m.Features.BotUser == nil || m.Features.BotUser.DisplayName == "" {
		t.Error("manifest has no bot user")
	}
	if len(m.OAuth.RedirectURLs) != 1 {
		t.Fatalf("redirect URLs = %v, want exactly one", m.OAuth.RedirectURLs)
	}
	u, err := url.Parse(m.OAuth.RedirectURLs[0])
	if err != nil || u.Path != "/auth/slack/callback" {
		t.Errorf("redirect URL %q doesn't point at /auth/slack/callback", m.OAuth.RedirectURLs[0])
	}

	// No Events API, interactivity or Socket Mode.
	for _, k := range []string{"event_subscriptions", "interactivity"} {
		if _, ok := m.Settings[k]; ok {
			t.Errorf("manifest turns on %s", k)
		}
	}
	if m.Settings["socket_mode_enabled"] != false {
		t.Errorf("socket_mode_enabled = %v, want false", m.Settings["socket_mode_enabled"])
	}
}
