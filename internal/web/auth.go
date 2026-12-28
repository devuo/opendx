package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/oauth2"

	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/web/views"
)

// SlackCallbackPath is where Slack sends people back after they sign in. The
// Slack app manifest's redirect URL must end in it.
const SlackCallbackPath = "/auth/slack/callback"

const (
	slackAuthCookie   = "opendx_slack_auth"
	slackAuthLifetime = 10 * time.Minute
)

// SlackSignIn configures Sign in with Slack (OpenID Connect). It is off when
// ClientID is empty.
type SlackSignIn struct {
	WorkspaceID string
	TestUsers   []string
	// Issuer is the OpenID Connect issuer: https://slack.com in production.
	Issuer       string
	ClientID     string
	ClientSecret string
	// RedirectURL is the full URL of SlackCallbackPath.
	RedirectURL string
}

// slackAuth runs the OpenID Connect authorization code flow against Slack.
type slackAuth struct {
	cfg  SlackSignIn
	http *http.Client
	now  func() time.Time

	mu       sync.Mutex
	provider *oidc.Provider
	links    *prometheus.CounterVec
}

func (a *slackAuth) registerLinkMetrics(reg prometheus.Registerer) {
	a.links = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "opendx_link_signins_total",
		Help: "Slack sign-ins started with a Snapshot destination and successful page loads after sign-in.",
	}, []string{"destination", "stage"})
	for _, destination := range []string{"results", "survey"} {
		a.links.WithLabelValues(destination, "started")
		a.links.WithLabelValues(destination, "landed")
	}
	reg.MustRegister(a.links)
}

func (a *slackAuth) enabled() bool { return a.cfg.ClientID != "" }

// discover fetches the provider's metadata on first use and caches it, so
// opendx starts even when Slack can't be reached.
func (a *slackAuth) discover(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider == nil {
		p, err := oidc.NewProvider(oidc.ClientContext(ctx, a.http), a.cfg.Issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("discover Slack OpenID Connect: %w", err)
		}
		a.provider = p
	}
	return a.provider, &oauth2.Config{
		ClientID:     a.cfg.ClientID,
		ClientSecret: a.cfg.ClientSecret,
		Endpoint:     a.provider.Endpoint(),
		RedirectURL:  a.cfg.RedirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}, nil
}

// slackClaims are the ID token claims opendx reads.
type slackClaims struct {
	TeamID        string `json:"https://slack.com/team_id"`
	Subject       string `json:"sub"`
	UserID        string `json:"https://slack.com/user_id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
}

// Only preserve the two Snapshot URLs sent in Slack DMs. Never carry query
// parameters, arbitrary local routes or external URLs through sign-in.
var deliveredPath = regexp.MustCompile(`^/(survey|results)/([1-9][0-9]*)$`)

func deliveredDestination(path string) string {
	match := deliveredPath.FindStringSubmatch(path)
	if match == nil {
		return ""
	}
	if _, err := strconv.Atoi(match[2]); err != nil {
		return ""
	}
	return path
}

func signInURL(path, next string) string {
	if next = deliveredDestination(next); next != "" {
		return path + "?next=" + url.QueryEscape(next)
	}
	return path
}

func (s *server) loginPage(w http.ResponseWriter, r *http.Request) {
	next := deliveredDestination(r.URL.Query().Get("next"))
	var destination string
	if next != "" {
		destination = deliveredPath.FindStringSubmatch(next)[1]
	}
	s.render(w, r, views.Login(s.slack.enabled(), s.DevLogin, signInURL("/auth/slack", next), destination))
}

// slackStart sends the browser to Slack to sign in to the web app.
func (s *server) slackStart(w http.ResponseWriter, r *http.Request) {
	s.beginSlackSignIn(w, r, "")
}

// beginSlackSignIn sends the browser to Slack, remembering a state, a nonce
// and an optional pending MCP authorization in a short-lived signed cookie.
// With a pending authorization, the callback finishes it instead of signing
// in to the web app.
func (s *server) beginSlackSignIn(w http.ResponseWriter, r *http.Request, pending string) {
	if !s.slack.enabled() {
		s.renderStatus(w, r, http.StatusServiceUnavailable, views.Message("Sign in with Slack is off",
			"This OpenDX has no Slack app configured. Set OPENDX_SLACK_CLIENT_ID and OPENDX_SLACK_CLIENT_SECRET."))
		return
	}
	_, oauth, err := s.slack.discover(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	state, nonce := rand.Text(), rand.Text()
	exp := s.Clock.Now().Add(slackAuthLifetime)
	fields := []string{state, nonce, pending}
	if pending == "" {
		if next := deliveredDestination(r.URL.Query().Get("next")); next != "" {
			fields = append(fields, next)
			s.slack.links.WithLabelValues(deliveredPath.FindStringSubmatch(next)[1], "started").Inc()
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     slackAuthCookie,
		Value:    s.sessions.seal(exp, fields...),
		Path:     "/auth/slack",
		MaxAge:   int(slackAuthLifetime.Seconds()),
		HttpOnly: true,
		Secure:   s.SecureCookies,
		// Lax, so the cookie comes back on Slack's top-level redirect.
		SameSite: http.SameSiteLaxMode,
	})
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce)}
	if team := s.slack.cfg.WorkspaceID; team != "" {
		// This only guides workspace selection. The callback still checks
		// the signed team ID and the test roster.
		options = append(options, oauth2.SetAuthURLParam("team", team))
	}
	http.Redirect(w, r, oauth.AuthCodeURL(state, options...), http.StatusFound)
}

// slackCallback finishes the sign-in: it checks the state, exchanges the code
// for an ID token, verifies it, and signs the Person in.
func (s *server) slackCallback(w http.ResponseWriter, r *http.Request) {
	if !s.slack.enabled() {
		http.NotFound(w, r)
		return
	}
	badRequest := func() {
		s.renderStatus(w, r, http.StatusBadRequest, views.Message("Sign-in failed",
			"The sign-in didn't match one started from this browser. Please try again."))
	}
	c, err := r.Cookie(slackAuthCookie)
	if err != nil {
		badRequest()
		return
	}
	http.SetCookie(w, &http.Cookie{Name: slackAuthCookie, Value: "", Path: "/auth/slack", MaxAge: -1, HttpOnly: true, Secure: s.SecureCookies})
	fields, ok := s.sessions.open(c.Value)
	q := r.URL.Query()
	if !ok || (len(fields) != 3 && len(fields) != 4) || subtle.ConstantTimeCompare([]byte(fields[0]), []byte(q.Get("state"))) != 1 {
		badRequest()
		return
	}
	nonce, pending := fields[1], fields[2]
	// refuse ends the sign-in. For an MCP authorization, the waiting client
	// gets the OAuth error at its redirect URI; otherwise the browser gets
	// the page.
	refuse := func(code, description string, status int, page templ.Component) {
		if pending != "" {
			s.failAuthorization(w, r, pending, code, description, status, page)
			return
		}
		s.renderStatus(w, r, status, page)
	}
	if q.Get("error") != "" {
		refuse("access_denied", "Sign in with Slack was cancelled.", http.StatusForbidden,
			views.Message("Sign-in cancelled", "Slack didn't sign you in. Please try again."))
		return
	}

	claims, err := s.exchange(r.Context(), q.Get("code"), nonce)
	if err != nil {
		// Token exchange and verification errors can embed provider response
		// bodies. Keep the error and its details out of telemetry.
		s.Logger.WarnContext(r.Context(), "Sign in with Slack failed")
		refuse("server_error", "Sign in with Slack failed.", http.StatusBadRequest, views.Message("Sign-in failed",
			"The sign-in didn't match one started from this browser. Please try again."))
		return
	}
	id := claims.UserID
	if id == "" {
		id = claims.Subject
	}
	if team := s.slack.cfg.WorkspaceID; team != "" && claims.TeamID != team {
		refuse("access_denied", "Account outside the configured Slack workspace.", http.StatusForbidden, views.Message("You can't sign in", "Choose an account from the configured Slack workspace."))
		return
	}
	if roster := s.slack.cfg.TestUsers; len(roster) > 0 && !slices.Contains(roster, id) {
		refuse("access_denied", "Account outside the test workspace roster.", http.StatusForbidden, views.Message("You can't sign in", "Choose an account from the Slack test workspace roster."))
		return
	}
	p, err := s.People.SignIn(r.Context(), people.Identity{
		SlackUserID: id, Name: claims.Name, Email: claims.Email, EmailVerified: claims.EmailVerified,
	})
	switch {
	case errors.Is(err, people.ErrNotAPerson):
		refuse("access_denied", "This Slack account isn't one of the People in this OpenDX organization.", http.StatusForbidden,
			views.Message("You can't sign in", "Your Slack account isn't one of the People in this OpenDX organization."))
		return
	case errors.Is(err, people.ErrDeactivated):
		refuse("access_denied", "This Slack account has been deactivated.", http.StatusForbidden,
			views.Message("You can't sign in", "Your Slack account has been deactivated."))
		return
	case err != nil && pending != "":
		s.Logger.ErrorContext(r.Context(), "Sign in with Slack failed", "error", err)
		s.failAuthorization(w, r, pending, "server_error", "OpenDX couldn't sign the Person in.", http.StatusInternalServerError,
			views.Message("Something went wrong", "OpenDX couldn't sign you in. Please try again."))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if pending != "" {
		s.askConsent(w, r, pending, p)
		return
	}
	s.Logger.InfoContext(r.Context(), "signed in with Slack")
	s.sessions.set(w, p)
	next := "/"
	if len(fields) == 4 {
		next = fields[3]
		http.SetCookie(w, &http.Cookie{
			Name: landingCookie, Path: next, MaxAge: 60, HttpOnly: true, Secure: s.SecureCookies, SameSite: http.SameSiteLaxMode,
			Value: s.sessions.seal(s.Clock.Now().Add(time.Minute), "landing", next),
		})
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

const landingCookie = "opendx_landing"

// A redirect alone does not establish a successful visit. Consume the
// short-lived signed destination on its first GET, including on a 404.
// This marker carries no Person, session identifier or answer data.
func (s *server) measureLanding(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(landingCookie)
		if err != nil || r.Method != http.MethodGet {
			next(w, r)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: landingCookie, Path: r.URL.Path, MaxAge: -1, HttpOnly: true, Secure: s.SecureCookies})
		fields, ok := s.sessions.open(c.Value)
		match := deliveredPath.FindStringSubmatch(r.URL.Path)
		if !ok || len(fields) != 2 || fields[0] != "landing" || fields[1] != r.URL.Path || match == nil {
			next(w, r)
			return
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next(rec, r)
		if rec.status == http.StatusOK {
			s.slack.links.WithLabelValues(match[1], "landed").Inc()
		}
	}
}

func (s *server) exchange(ctx context.Context, code, nonce string) (*slackClaims, error) {
	provider, oauth, err := s.slack.discover(ctx)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, s.slack.http)
	tok, err := oauth.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchange code: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, errors.New("token response has no id_token")
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: s.slack.cfg.ClientID, Now: s.slack.now}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("verify ID token: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return nil, errors.New("ID token nonce doesn't match")
	}
	var claims slackClaims
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("read ID token claims: %w", err)
	}
	return &claims, nil
}
