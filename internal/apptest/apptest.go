// Package apptest runs the whole opendx app inside a test: the real HTTP server,
// a temporary SQLite database, a fake clock, a fake Slack OpenID Connect
// provider and the dev login. Tests drive it over HTTP, the same way a browser
// would.
package apptest

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
)

// Start is the time the fake clock starts at: a Monday morning.
var Start = time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)

// Harness is a running opendx app.
type Harness struct {
	transport http.RoundTripper
	// Slack is the in-memory workspace used by the app without a token.
	Slack *slack.Memory
	t     *testing.T
	// URL is the base URL of the web server.
	URL string
	// MetricsURL is the base URL of the metrics server.
	MetricsURL string
	// Clock is the app's clock. Move it to control time.
	Clock *clock.Fake
	// Logs collects everything the app writes to its log output.
	Logs *Buffer
	// DatabasePath is where the app's SQLite database lives.
	DatabasePath string
	// SlackOIDC is the fake Slack OpenID Connect provider the app signs in with.
	SlackOIDC *FakeSlackOIDC
}

type options struct {
	sandbox []slack.Person
	cfg     app.Config
	noSeed  bool
	https   bool
}

// Option changes how the harness starts the app.
type Option func(*options)

// WithConfig lets a test change the app config before it starts.
func WithConfig(f func(*app.Config)) Option {
	return func(o *options) { f(&o.cfg) }
}

// WithDatabase makes the app use the database at path instead of a fresh one.
func WithDatabase(path string) Option {
	return WithConfig(func(c *app.Config) { c.DatabasePath = path })
}

// WithoutSeed starts the app with an empty database.
func WithoutSeed() Option {
	return func(o *options) { o.noSeed = true }
}

// WithHTTPS serves opendx over TLS using a trusted loopback test certificate.
func WithHTTPS() Option {
	return func(o *options) { o.https = true }
}

// WithSlackSandbox exercises the opt-in QA deployment against a loopback
// Slack API with real HTTPS cookies, no dev login and an empty database.
func WithSlackSandbox(directory []slack.Person, allowed []string) Option {
	return func(o *options) {
		o.sandbox = directory
		o.https = true
		o.noSeed = true
		o.cfg.DevLogin = false
		o.cfg.DatabasePath = filepath.Join(filepath.Dir(o.cfg.DatabasePath), "opendx-qa.db")
		o.cfg.SlackTestWorkspace = slacksim.TeamID
		o.cfg.SlackTestUsers = allowed
	}
}

// New starts the app and stops it when the test ends. By default the database
// is fresh and seeded, the dev login is on, and Sign in with Slack talks to
// the harness's fake Slack provider.
func New(t *testing.T, opts ...Option) *Harness {
	t.Helper()
	fakeClock := clock.NewFake(Start)
	oidc := slacksim.New(fakeClock)
	if err := oidc.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start fake Slack: %v", err)
	}
	t.Cleanup(func() { _ = oidc.Close() })

	// The web server's address must be known before the app starts, because
	// it is the base of the Slack redirect URL.
	var handler http.Handler
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
	}))
	baseURL := "http://" + web.Listener.Addr().String()

	o := options{cfg: app.Config{
		DatabasePath:      filepath.Join(t.TempDir(), "data", "opendx.db"),
		DevLogin:          true,
		SessionSecret:     "test-session-secret-test-session-secret",
		BaseURL:           baseURL,
		SlackClientID:     oidc.ClientID,
		SlackClientSecret: oidc.ClientSecret,
	}}
	for _, opt := range opts {
		opt(&o)
	}
	if o.sandbox != nil {
		oidc.SetPeople(o.sandbox)
		o.cfg.SlackBotToken = oidc.Token
	}
	if o.https {
		o.cfg.BaseURL = "https://" + web.Listener.Addr().String()
	}
	h := &Harness{t: t, Clock: fakeClock, Logs: &Buffer{}, DatabasePath: o.cfg.DatabasePath, SlackOIDC: oidc}

	ctx := context.Background()
	a, err := app.New(ctx, o.cfg, app.Deps{Clock: h.Clock, LogOutput: h.Logs, SlackIssuer: oidc.URL, SlackAPIURL: oidc.APIURL()})
	if err != nil {
		t.Fatalf("start app: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	h.Slack, _ = a.Slack().(*slack.Memory)
	if !o.noSeed {
		if err := a.Seed(ctx); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	handler = a.Handler()
	if o.https {
		web.StartTLS()
		h.transport = web.Client().Transport
	} else {
		web.Start()
	}
	t.Cleanup(web.Close)
	metrics := httptest.NewServer(a.MetricsHandler())
	t.Cleanup(metrics.Close)
	h.URL, h.MetricsURL = web.URL, metrics.URL
	return h
}

// Client is a browser-like HTTP client with its own cookies.
type Client struct {
	h    *Harness
	http *http.Client
}

// Client returns a new client with an empty cookie jar.
func (h *Harness) Client() *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{h: h, http: &http.Client{
		Jar:       jar,
		Transport: h.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// Response is a completed HTTP response with its body read.
type Response struct {
	Status int
	Header http.Header
	Body   string
}

// Get requests path on the web server.
func (c *Client) Get(path string) *Response {
	c.h.t.Helper()
	return c.do(http.MethodGet, c.h.URL+path, nil)
}

// PostForm posts form values to path on the web server.
func (c *Client) PostForm(path string, values url.Values) *Response {
	c.h.t.Helper()
	return c.do(http.MethodPost, c.h.URL+path, values)
}

// PostJSON posts a JSON body to path on the web server.
func (c *Client) PostJSON(path, body string) *Response {
	c.h.t.Helper()
	return c.request(http.MethodPost, c.h.URL+path, "application/json", strings.NewReader(body))
}

// Cookies returns the cookies the client would send to u.
func (c *Client) Cookies(u *url.URL) []*http.Cookie { return c.http.Jar.Cookies(u) }

// UploadCSV posts a CSV file as a multipart form.
func (c *Client) UploadCSV(path, contents string) *Response {
	c.h.t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("csv", "teams.csv")
	if err != nil {
		c.h.t.Fatal(err)
	}
	if _, err := io.WriteString(part, contents); err != nil {
		c.h.t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		c.h.t.Fatal(err)
	}
	return c.request(http.MethodPost, c.h.URL+path, writer.FormDataContentType(), &body)
}

// LoginAs signs in through the dev login as the Person with the given Slack user ID.
func (c *Client) LoginAs(slackUserID string) {
	c.h.t.Helper()
	res := c.PostForm("/dev/login", url.Values{"slack_user_id": {slackUserID}})
	if res.Status != http.StatusSeeOther {
		c.h.t.Fatalf("dev login as %s: status %d: %s", slackUserID, res.Status, res.Body)
	}
}

// SignInWithSlack goes through Sign in with Slack as the given Slack account,
// the way a browser would: opendx redirects to the (fake) Slack authorize page,
// Slack redirects back with a code, and opendx finishes the sign-in. It returns
// opendx's response to the callback.
func (c *Client) SignInWithSlack(id SlackIdentity) *Response {
	c.h.t.Helper()
	return c.SignInWithSlackAt(id, "/auth/slack")
}

// SignInWithSlackAt follows the Slack sign-in link on a specific login page.
func (c *Client) SignInWithSlackAt(id SlackIdentity, path string) *Response {
	c.h.t.Helper()
	c.h.SlackOIDC.AddIdentity(id)
	slackURL, _ := url.Parse(c.h.SlackOIDC.URL)
	c.http.Jar.SetCookies(slackURL, []*http.Cookie{slacksim.SignInCookie(id.UserID)})

	start := c.Get(path)
	if start.Status != http.StatusFound && start.Status != http.StatusSeeOther {
		c.h.t.Fatalf("GET /auth/slack: status %d: %s", start.Status, start.Body)
	}
	authorize := c.do(http.MethodGet, start.Header.Get("Location"), nil)
	if authorize.Status != http.StatusFound {
		c.h.t.Fatalf("Slack authorize: status %d: %s", authorize.Status, authorize.Body)
	}
	return c.do(http.MethodGet, authorize.Header.Get("Location"), nil)
}

// GetMetrics fetches the Prometheus metrics page.
func (h *Harness) GetMetrics() *Response {
	h.t.Helper()
	return h.Client().do(http.MethodGet, h.MetricsURL+"/metrics", nil)
}

func (c *Client) do(method, u string, form url.Values) *Response {
	c.h.t.Helper()
	if form == nil {
		return c.request(method, u, "", nil)
	}
	return c.request(method, u, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
}

func (c *Client) request(method, u, contentType string, body io.Reader) *Response {
	c.h.t.Helper()
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		c.h.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.h.t.Fatalf("%s %s: %v", method, u, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		c.h.t.Fatal(err)
	}
	return &Response{Status: res.StatusCode, Header: res.Header, Body: string(b)}
}

// Buffer is a concurrency-safe log sink.
type Buffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// Lines returns every complete line written so far.
func (b *Buffer) Lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimRight(b.buf.String(), "\n"), "\n")
}
