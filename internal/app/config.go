package app

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// Config is everything opendx reads from its environment.
type Config struct {
	// SlackBotToken enables the Slack Web API (SLACK_BOT_TOKEN). Required on Fly.
	SlackBotToken string
	// Optional, paired restrictions for a real Slack test workspace.
	SlackTestWorkspace string
	SlackTestUsers     []string
	// BootstrapAdminEmail identifies the initial Admin (OPENDX_BOOTSTRAP_ADMIN_EMAIL).
	// People sync makes the active Person with this Slack email Admin if there
	// is no Admin yet, and so does their first Sign in with Slack.
	BootstrapAdminEmail string
	// Addr is where the web app listens (OPENDX_ADDR, default ":8080").
	Addr string
	// MetricsAddr is where Prometheus metrics are served
	// (OPENDX_METRICS_ADDR, default ":9091"). It is kept off the public port.
	MetricsAddr string
	// DatabasePath is the SQLite file (OPENDX_DATABASE, default "/data/opendx.db").
	DatabasePath string
	// SessionSecret signs session cookies (OPENDX_SESSION_SECRET). Required on Fly.
	SessionSecret string
	// DevLogin turns on the dev login (OPENDX_DEV_LOGIN=1). Refused on Fly.
	DevLogin bool
	// FlyAppName is set by Fly on every Machine (FLY_APP_NAME).
	FlyAppName string
	// BaseURL is opendx's public URL, the base of the Slack redirect URL
	// (OPENDX_BASE_URL). It defaults to https://<FLY_APP_NAME>.fly.dev on Fly
	// and to http://localhost<OPENDX_ADDR> otherwise.
	BaseURL string
	// SlackClientID and SlackClientSecret are the Slack app's credentials for
	// Sign in with Slack (OPENDX_SLACK_CLIENT_ID, OPENDX_SLACK_CLIENT_SECRET).
	// Both are required on Fly. Locally, omit both to disable Sign in with Slack.
	SlackClientID     string
	SlackClientSecret string
}

// OnFly reports whether opendx is running on Fly.io.
func (c Config) OnFly() bool { return c.FlyAppName != "" }

// LoadConfig reads the config from environment variables through getenv.
func LoadConfig(getenv func(string) string) (Config, error) {
	c := Config{
		SlackBotToken:       getenv("SLACK_BOT_TOKEN"),
		SlackTestWorkspace:  getenv("OPENDX_SLACK_TEST_WORKSPACE"),
		BootstrapAdminEmail: getenv("OPENDX_BOOTSTRAP_ADMIN_EMAIL"),
		Addr:                getenv("OPENDX_ADDR"),
		MetricsAddr:         getenv("OPENDX_METRICS_ADDR"),
		DatabasePath:        getenv("OPENDX_DATABASE"),
		SessionSecret:       getenv("OPENDX_SESSION_SECRET"),
		FlyAppName:          getenv("FLY_APP_NAME"),
		BaseURL:             getenv("OPENDX_BASE_URL"),
		SlackClientID:       getenv("OPENDX_SLACK_CLIENT_ID"),
		SlackClientSecret:   getenv("OPENDX_SLACK_CLIENT_SECRET"),
	}
	if roster := getenv("OPENDX_SLACK_TEST_USERS"); roster != "" {
		c.SlackTestUsers = strings.Split(roster, ",")
		for i := range c.SlackTestUsers {
			c.SlackTestUsers[i] = strings.TrimSpace(c.SlackTestUsers[i])
		}
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}
	if c.MetricsAddr == "" {
		c.MetricsAddr = ":9091"
	}
	if c.DatabasePath == "" {
		c.DatabasePath = "/data/opendx.db"
	}
	if c.BaseURL == "" {
		switch {
		case c.OnFly():
			c.BaseURL = "https://" + c.FlyAppName + ".fly.dev"
		case strings.HasPrefix(c.Addr, ":"):
			c.BaseURL = "http://localhost" + c.Addr
		default:
			c.BaseURL = "http://" + c.Addr
		}
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	switch v := strings.ToLower(getenv("OPENDX_DEV_LOGIN")); v {
	case "", "0", "false":
	case "1", "true":
		c.DevLogin = true
	default:
		return Config{}, fmt.Errorf("OPENDX_DEV_LOGIN must be 1 or 0, got %q", v)
	}
	return c, c.validate()
}

func (c Config) validate() error {
	qaFile := filepath.Base(c.DatabasePath) == "opendx-qa.db"
	if c.SlackTestWorkspace != "" || len(c.SlackTestUsers) > 0 || qaFile {
		if !qaFile || c.SlackTestWorkspace == "" || len(c.SlackTestUsers) == 0 {
			return errors.New("test runs require OPENDX_SLACK_TEST_WORKSPACE, OPENDX_SLACK_TEST_USERS and a dedicated OPENDX_DATABASE ending in opendx-qa.db")
		}
		if c.DevLogin || strings.TrimSpace(c.SlackBotToken) == "" || strings.TrimSpace(c.SlackClientID) == "" || strings.TrimSpace(c.SlackClientSecret) == "" {
			return errors.New("Slack test runs require bot and sign-in credentials and refuse dev login")
		}
		if c.SessionSecret != "" && len(strings.TrimSpace(c.SessionSecret)) < 32 {
			return errors.New("use at least 32 non-padding characters for OPENDX_SESSION_SECRET")
		}
		u, err := url.Parse(c.BaseURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("set OPENDX_BASE_URL to the HTTPS origin of the test deployment")
		}
	}
	if c.DevLogin && c.OnFly() {
		return errors.New("refusing to start: OPENDX_DEV_LOGIN is set but FLY_APP_NAME says this is running on Fly; the dev login must never run in production")
	}
	if c.DevLogin && c.SlackBotToken != "" {
		return errors.New("unset SLACK_BOT_TOKEN before using dev login")
	}
	if c.OnFly() && len(strings.TrimSpace(c.SessionSecret)) < 32 {
		return errors.New("OPENDX_SESSION_SECRET must be set to at least 32 characters when running on Fly")
	}
	if c.OnFly() && strings.TrimSpace(c.SlackBotToken) == "" {
		return errors.New("SLACK_BOT_TOKEN must be set when running on Fly")
	}
	if c.OnFly() && (strings.TrimSpace(c.SlackClientID) == "" || strings.TrimSpace(c.SlackClientSecret) == "") {
		return errors.New("OPENDX_SLACK_CLIENT_ID and OPENDX_SLACK_CLIENT_SECRET must both be set when running on Fly")
	}
	if (c.SlackClientID == "") != (c.SlackClientSecret == "") {
		return errors.New("set both OPENDX_SLACK_CLIENT_ID and OPENDX_SLACK_CLIENT_SECRET, or neither")
	}
	return nil
}
