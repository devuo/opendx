// Package slacksim is a loopback stand-in for slack.com. It serves Sign in
// with Slack (OpenID Connect) and the Web API methods opendx calls, captures
// every Web API request, and can answer with rate limits. The whole-app test
// harness and the local release simulator both use it, so opendx's real Slack
// clients run against it unchanged.
package slacksim

import (
	"cmp"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/slack"
)

// TeamID is the Slack workspace ID the fake reports.
const TeamID = "T0000001"

// Identity is a Slack account as Sign in with Slack reports it.
type Identity struct {
	UserID        string
	TeamID        string
	Name          string
	Email         string
	EmailVerified bool
}

// Server is the fake Slack. Its zero value is not usable; call New.
type Server struct {
	// URL is the base URL: the OpenID Connect issuer and the parent of the
	// Web API at APIURL. It is set by Start.
	URL          string
	ClientID     string
	ClientSecret string
	// Token is the bot token the Web API accepts.
	Token string

	clock clock.Clock
	key   *rsa.PrivateKey
	srv   *http.Server

	mu         sync.Mutex
	people     []slack.Person
	identities map[string]Identity // added explicitly, by Slack user ID
	codes      map[string]grant    // by authorization code
	wrongNonce bool
	tokenError string
	cancel     bool
	pageSize   int
	rateLimit  int
	requests   []Request
	messages   []Message
}

type grant struct {
	identity    Identity
	nonce       string
	redirectURI string
}

// CookieName is the fake Slack's cookie that says which Slack user ID the
// browser is signed in to Slack as.
const CookieName = "fake_slack_user"

// RequiredScope is the exact scope Sign in with Slack must request.
const RequiredScope = "openid email profile"

// New returns a fake Slack that stamps tokens and captured requests with c.
func New(c clock.Clock) *Server {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return &Server{
		ClientID:     "fake-client-id",
		ClientSecret: "fake-client-secret",
		Token:        "xoxb-fake-bot-token",
		clock:        c,
		key:          key,
		identities:   map[string]Identity{},
		codes:        map[string]grant{},
		pageSize:     8,
	}
}

// Start listens on addr (such as "127.0.0.1:0") and serves until Close.
func (s *Server) Start(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("GET /openid/connect/authorize", s.authorize)
	mux.HandleFunc("POST /openid/connect/choose", s.choose)
	mux.HandleFunc("GET /signout", s.signOut)
	mux.HandleFunc("POST /api/openid.connect.token", s.token)
	mux.HandleFunc("GET /openid/connect/keys", s.keys)
	mux.HandleFunc("POST /api/auth.test", s.api(func(*http.Request, []byte) apiResult {
		return ok(map[string]any{"team_id": TeamID, "bot_id": "B0000001"})
	}))
	mux.HandleFunc("GET /api/users.list", s.api(s.usersList))
	mux.HandleFunc("POST /api/conversations.open", s.api(s.conversationsOpen))
	mux.HandleFunc("POST /api/chat.postMessage", s.api(s.chatPostMessage))
	// Keep the configured host name, so a browser's cookies for the fake
	// Slack match the URLs opendx redirects it to.
	host, _, _ := net.SplitHostPort(addr)
	_, port, _ := net.SplitHostPort(l.Addr().String())
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	s.URL = "http://" + net.JoinHostPort(host, port)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(l) }()
	return nil
}

// Close stops the server.
func (s *Server) Close() error {
	if s.srv == nil {
		return nil
	}
	return s.srv.Close()
}

// APIURL is the base URL of the fake Web API, for slack.NewWebAPI.
func (s *Server) APIURL() string { return s.URL + "/api" }

// SetPeople replaces the workspace directory. Its active People can also
// sign in.
func (s *Server) SetPeople(people []slack.Person) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.people = slices.Clone(people)
}

// AddIdentity lets a Slack account that may not be in the directory sign in.
func (s *Server) AddIdentity(id Identity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.identities[id.UserID] = id
}

// SignInCookie is the cookie a browser carries when it is signed in to the
// fake Slack as userID.
func SignInCookie(userID string) *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: userID, Path: "/"}
}

// CancelSignIns makes the provider act as if the Person pressed Cancel on
// Slack's sign-in screen from now on: it sends them back with
// error=access_denied instead of a code.
func (s *Server) CancelSignIns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = true
}

// FailTokenExchange returns a synthetic OAuth error body to the client.
func (s *Server) FailTokenExchange(description string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenError = description
}

// IssueWrongNonce makes the provider put a different nonce in the ID tokens
// it issues from now on, as a replayed token would have.
func (s *Server) IssueWrongNonce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wrongNonce = true
}

// identity finds who may sign in as userID: an added identity, or an active
// Person in the directory.
func (s *Server) identity(userID string) (Identity, bool) {
	if id, ok := s.identities[userID]; ok {
		return id, true
	}
	for _, p := range s.people {
		if p.ID == userID && !p.Deactivated {
			return Identity{UserID: p.ID, TeamID: TeamID, Name: p.Name, Email: p.Email, EmailVerified: true}, true
		}
	}
	return Identity{}, false
}

// signInChoices are the accounts the authorize page offers a browser: the
// directory's active People in order, then any added identities.
func (s *Server) signInChoices() []Identity {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []Identity
	seen := map[string]bool{}
	for _, p := range s.people {
		if id, ok := s.identity(p.ID); ok {
			ids = append(ids, id)
			seen[id.UserID] = true
		}
	}
	var extra []Identity
	for _, id := range s.identities {
		if !seen[id.UserID] {
			extra = append(extra, id)
		}
	}
	slices.SortFunc(extra, func(a, b Identity) int { return cmp.Compare(a.UserID, b.UserID) })
	return append(ids, extra...)
}

func (s *Server) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                s.URL,
		"authorization_endpoint":                s.URL + "/openid/connect/authorize",
		"token_endpoint":                        s.URL + "/api/openid.connect.token",
		"jwks_uri":                              s.URL + "/openid/connect/keys",
		"response_types_supported":              []string{"code"},
		"scopes_supported":                      []string{"openid", "profile", "email"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"subject_types_supported":               []string{"public"},
	})
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	}
	if id != s.ClientID || secret != s.ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_client"})
		return
	}
	s.mu.Lock()
	if s.tokenError != "" {
		description := s.tokenError
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": description})
		return
	}
	g, ok := s.codes[r.PostFormValue("code")]
	delete(s.codes, r.PostFormValue("code"))
	if s.wrongNonce {
		g.nonce = "replayed-" + g.nonce
	}
	s.mu.Unlock()
	if !ok || g.redirectURI != r.PostFormValue("redirect_uri") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_code"})
		return
	}
	now := s.clock.Now()
	idToken, err := s.sign(map[string]any{
		"iss":                         s.URL,
		"sub":                         g.identity.UserID,
		"aud":                         s.ClientID,
		"exp":                         now.Add(time.Hour).Unix(),
		"iat":                         now.Unix(),
		"auth_time":                   now.Unix(),
		"nonce":                       g.nonce,
		"https://slack.com/user_id":   g.identity.UserID,
		"https://slack.com/team_id":   g.identity.TeamID,
		"email":                       g.identity.Email,
		"email_verified":              g.identity.EmailVerified,
		"name":                        g.identity.Name,
		"https://slack.com/team_name": "Example",
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"access_token": "xoxp-fake-" + rand.Text(),
		"token_type":   "Bearer",
		"id_token":     idToken,
	})
}

func (s *Server) keys(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key: &s.key.PublicKey, KeyID: "fake", Algorithm: string(jose.RS256), Use: "sig",
	}}})
}

func (s *Server) sign(claims map[string]any) (string, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: s.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "fake"))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	obj, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	return obj.CompactSerialize()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
