package app_test

import (
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/app"
)

func TestConfigBaseURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"local default", map[string]string{"OPENDX_DEV_LOGIN": "1"}, "http://127.0.0.1:8080"},
		{"local addr", map[string]string{"OPENDX_DEV_LOGIN": "1", "OPENDX_ADDR": "127.0.0.1:9000"}, "http://127.0.0.1:9000"},
		{"fly", flyEnv(), "https://acme-opendx.fly.dev"},
		{"explicit", standaloneEnv(), "https://survey.acme.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := app.LoadConfig(func(k string) string { return tc.env[k] })
			if err != nil {
				t.Fatal(err)
			}
			if cfg.BaseURL != tc.want {
				t.Fatalf("BaseURL = %q, want %q", cfg.BaseURL, tc.want)
			}
		})
	}
}

func TestConfigReadsSlackSignInAndBootstrapAdmin(t *testing.T) {
	env := standaloneEnv()
	env["OPENDX_SLACK_CLIENT_SECRET"] = "s3cret"
	env["OPENDX_BOOTSTRAP_ADMIN_EMAIL"] = "founder@example.com"
	cfg, err := app.LoadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SlackClientID != "123.456" || cfg.SlackClientSecret != "s3cret" || cfg.BootstrapAdminEmail != "founder@example.com" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestConfigNeedsBothSlackCredentials(t *testing.T) {
	env := map[string]string{"OPENDX_SLACK_CLIENT_ID": "123.456"}
	if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), "OPENDX_SLACK_CLIENT_SECRET") {
		t.Fatalf("err = %v, want refusal naming OPENDX_SLACK_CLIENT_SECRET", err)
	}
}

func flyEnv() map[string]string {
	return map[string]string{
		"FLY_APP_NAME":               "acme-opendx",
		"OPENDX_SESSION_SECRET":      strings.Repeat("x", 32),
		"SLACK_BOT_TOKEN":            "test-token",
		"OPENDX_SLACK_CLIENT_ID":     "123.456",
		"OPENDX_SLACK_CLIENT_SECRET": "test-secret",
	}
}

func TestConfigRequiresSlackOnFly(t *testing.T) {
	for _, key := range []string{"SLACK_BOT_TOKEN", "OPENDX_SLACK_CLIENT_ID", "OPENDX_SLACK_CLIENT_SECRET"} {
		t.Run(key, func(t *testing.T) {
			env := flyEnv()
			for _, value := range []string{"", "  "} {
				env[key] = value
				if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), key) {
					t.Fatalf("%s = %q: err = %v, want refusal naming %s", key, value, err, key)
				}
			}
		})
	}
	t.Run("sign in disabled", func(t *testing.T) {
		env := flyEnv()
		delete(env, "OPENDX_SLACK_CLIENT_ID")
		delete(env, "OPENDX_SLACK_CLIENT_SECRET")
		if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil {
			t.Fatal("expected refusal with Sign in with Slack disabled on Fly")
		}
	})
}

func standaloneEnv() map[string]string {
	env := flyEnv()
	delete(env, "FLY_APP_NAME")
	env["OPENDX_BASE_URL"] = "https://survey.acme.com/"
	return env
}

func TestListenerProfiles(t *testing.T) {
	for _, tc := range []struct {
		name         string
		env          map[string]string
		web, metrics string
	}{
		{"development", map[string]string{"OPENDX_DEV_LOGIN": "1"}, "127.0.0.1:8080", "127.0.0.1:9091"},
		{"standalone", standaloneEnv(), "127.0.0.1:8080", "127.0.0.1:9091"},
		{"Fly", flyEnv(), ":8080", ":9091"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := app.LoadConfig(func(k string) string { return tc.env[k] })
			if err != nil || c.Addr != tc.web || c.MetricsAddr != tc.metrics {
				t.Fatalf("listeners %q %q, err=%v", c.Addr, c.MetricsAddr, err)
			}
		})
	}
	for _, addr := range []string{"0.0.0.0:8080", ":8080", "[::]:8080", "public.example:8080"} {
		env := map[string]string{"OPENDX_DEV_LOGIN": "1", "OPENDX_ADDR": addr}
		if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil {
			t.Errorf("accepted dev login on %q", addr)
		}
	}
}

func TestStandaloneRequiresRealDeploymentCredentials(t *testing.T) {
	for key, value := range map[string]string{"SLACK_BOT_TOKEN": " ", "OPENDX_BASE_URL": "http://example.org", "OPENDX_SLACK_CLIENT_ID": "", "OPENDX_SLACK_CLIENT_SECRET": "", "OPENDX_SESSION_SECRET": "short"} {
		env := standaloneEnv()
		env[key] = value
		if _, err := app.LoadConfig(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("invalid %s accepted or misleading error: %v", key, err)
		}
	}
}
