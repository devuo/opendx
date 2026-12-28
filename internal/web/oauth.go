package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/mcp"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/web/views"
)

// opendx is an OAuth 2.1 authorization server for its own MCP endpoint. People
// authorize an MCP client by signing in with Slack and then approving the
// client on opendx's consent page, which names the client and where it sends
// them back. Clients register dynamically and are public: they prove
// possession of the authorization code with PKCE (S256) instead of a client
// secret.
//
// Client IDs, authorization codes and access tokens are values sealed with the
// session secret, so nothing is stored in the database. Codes are single use:
// the nonce of each redeemed code is remembered in memory until it expires,
// and codes name the process that issued them, so a restart refuses
// outstanding codes rather than forgetting which were used. That is enough
// because opendx runs as exactly one process (ADR 0001); a deploy only makes a
// Person who is mid-authorization start again. Access tokens are checked
// against the Person on every request, so deactivating someone in Slack ends
// their MCP access at once.
const (
	// MCPPath is the MCP endpoint.
	MCPPath = "/mcp"

	oauthClientLifetime = 10 * 365 * 24 * time.Hour
	oauthCodeLifetime   = 10 * time.Minute
	consentLifetime     = 10 * time.Minute

	// Limits that keep the Slack sign-in cookie, which carries the pending
	// authorization, far below browsers' 4 KB cookie limit. They count bytes
	// as JSON-encoded in the cookie, where characters such as < & " and
	// U+2028 take up to six bytes, not characters as typed.
	maxRedirectURILength = 512
	maxStateLength       = 512
	maxClientNameLength  = 200
	// maxPendingLength caps the sealed pending authorization as a whole. The
	// sign-in cookie encodes it once more, with the state and nonce, so this
	// leaves the cookie around 3 KB at most.
	maxPendingLength    = 2200
	accessTokenLifetime = 24 * time.Hour

	// Kinds of sealed value. Each has two fields (kind and payload), so none
	// can pass for a session cookie (one field) or the Slack sign-in cookie
	// (three fields), nor for each other.
	kindOAuthClient = "oauth_client"
	kindOAuthCode   = "oauth_code"
	kindAccessToken = "mcp_access"
	kindPending     = "oauth_pending"
	kindConsent     = "oauth_consent"
)

func (s *server) mcpURL() string { return s.BaseURL + MCPPath }

func (s *server) resourceMetadataURL() string {
	return s.BaseURL + "/.well-known/oauth-protected-resource" + MCPPath
}

func (s *server) oauthRoutes(mux *http.ServeMux) {
	mux.Handle("GET /.well-known/oauth-protected-resource", cors(http.HandlerFunc(s.protectedResourceMetadata)))
	mux.Handle("GET /.well-known/oauth-protected-resource"+MCPPath, cors(http.HandlerFunc(s.protectedResourceMetadata)))
	mux.Handle("GET /.well-known/oauth-authorization-server", cors(http.HandlerFunc(s.authorizationServerMetadata)))
	mux.Handle("POST /oauth/register", cors(http.HandlerFunc(s.registerClient)))
	mux.Handle("OPTIONS /oauth/register", cors(http.HandlerFunc(noContent)))
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.Handle("POST /oauth/consent", http.NewCrossOriginProtection().Handler(http.HandlerFunc(s.answerConsent)))
	mux.Handle("POST /oauth/token", cors(http.HandlerFunc(s.token)))
	mux.Handle("OPTIONS /oauth/token", cors(http.HandlerFunc(noContent)))
	mux.Handle(MCPPath, mcp.Handler(mcp.Options{
		Results:              s.Results,
		Survey:               s.Survey,
		People:               s.People,
		Syncer:               s.Syncer,
		Audit:                s.Audit,
		Clock:                s.Clock,
		NotifySnapshotClosed: s.NotifySnapshotClosed,
		Authenticate:         s.authenticateMCP,
		ResourceMetadataURL:  s.resourceMetadataURL(),
		Origin:               origin(s.BaseURL),
		Logger:               s.Logger,
	}))
}

// cors lets browser-based MCP clients use the discovery, registration and
// token endpoints. None of them read cookies.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
		next.ServeHTTP(w, r)
	})
}

func noContent(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func (s *server) protectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.mcpURL(),
		"resource_name":            "OpenDX",
		"authorization_servers":    []string{s.BaseURL},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *server) authorizationServerMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         s.BaseURL,
		"authorization_endpoint":                         s.BaseURL + "/oauth/authorize",
		"token_endpoint":                                 s.BaseURL + "/oauth/token",
		"registration_endpoint":                          s.BaseURL + "/oauth/register",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// sealJSON seals v as a value of the given kind.
func (s signer) sealJSON(kind string, exp time.Time, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return s.seal(exp, kind, base64.RawURLEncoding.EncodeToString(b))
}

// openJSON opens a value made by sealJSON with the same kind.
func (s signer) openJSON(kind, value string, v any) bool {
	fields, ok := s.open(value)
	if !ok || len(fields) != 2 || fields[0] != kind {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(fields[1])
	return err == nil && json.Unmarshal(b, v) == nil
}

// oauthClient is a registered MCP client, carried in its client ID.
type oauthClient struct {
	Name         string   `json:"n,omitempty"`
	RedirectURIs []string `json:"r"`
}

func (s *server) client(clientID string) (oauthClient, bool) {
	var c oauthClient
	return c, s.sessions.openJSON(kindOAuthClient, clientID, &c)
}

// validRedirectURI accepts https URLs, http URLs on the loopback interface, and
// the private-use URI schemes of native apps. It refuses fragments and
// schemes that run code in the browser.
func validRedirectURI(raw string) bool {
	if jsonLength(raw) > maxRedirectURILength {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || strings.Contains(raw, "#") || u.Scheme == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Host != ""
	case "http":
		return isLoopbackHost(u.Hostname())
	case "javascript", "data", "file", "vbscript", "blob", "about":
		return false
	default:
		return true
	}
}

// registerClient is dynamic client registration (RFC 7591) for public clients.
func (s *server) registerClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "The request body must be JSON client metadata.")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 10 {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "Register between 1 and 10 redirect URIs.")
		return
	}
	for _, u := range req.RedirectURIs {
		if !validRedirectURI(u) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri",
				fmt.Sprintf("%q isn't allowed: use https, http on localhost, or an app's own scheme, with no fragment and at most %d bytes as JSON.", u, maxRedirectURILength))
			return
		}
	}
	name := clientName(req.ClientName)
	now := s.Clock.Now()
	clientID := s.sessions.sealJSON(kindOAuthClient, now.Add(oauthClientLifetime), oauthClient{Name: name, RedirectURIs: req.RedirectURIs})
	s.Logger.InfoContext(r.Context(), "registered MCP client", "client_name", name)
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  clientID,
		"client_id_issued_at":        now.Unix(),
		"client_name":                name,
		"redirect_uris":              req.RedirectURIs,
		"grant_types":                []string{"authorization_code"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// origin returns the scheme://host[:port] of a URL.
func origin(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return u.Scheme + "://" + u.Host
}

// redirectAllowed reports whether requested is one of a client's registered
// redirect URIs. It matches exactly, except that an http redirect URI on the
// loopback interface may use any port (RFC 8252 §7.3): native apps register
// it once and listen on whatever port is free when they authorize. The
// scheme, host, path and query must still match.
func redirectAllowed(registered []string, requested string) bool {
	if slices.Contains(registered, requested) {
		return true
	}
	req, err := url.Parse(requested)
	if err != nil || req.Scheme != "http" || !isLoopbackHost(req.Hostname()) || strings.Contains(requested, "#") {
		return false
	}
	for _, r := range registered {
		reg, err := url.Parse(r)
		if err == nil && reg.Scheme == "http" && reg.Hostname() == req.Hostname() &&
			reg.EscapedPath() == req.EscapedPath() && reg.RawQuery == req.RawQuery && reg.User == nil && req.User == nil {
			return true
		}
	}
	return false
}

// isLoopbackHost reports whether host is localhost or a loopback IP address.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// clientHash identifies a client ID in values that must stay small, such as
// the Slack sign-in cookie.
func clientHash(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// validCodeChallenge reports whether c looks like an S256 PKCE challenge or
// verifier: 43 to 128 unreserved characters (RFC 7636).
func validCodeChallenge(c string) bool {
	if len(c) < 43 || len(c) > 128 {
		return false
	}
	for _, r := range c {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("-._~", r)) {
			return false
		}
	}
	return true
}

// pendingAuthorization is an MCP client's authorization request, carried
// through Sign in with Slack in the sign-in cookie and then in the consent
// form. Every field is bounded, so the cookie stays well under browsers'
// 4 KB limit.
type pendingAuthorization struct {
	ClientHash    string `json:"c"`
	ClientName    string `json:"n,omitempty"`
	RedirectURI   string `json:"r"`
	State         string `json:"s,omitempty"`
	CodeChallenge string `json:"p"`
}

// consent is a pending authorization after the Person signed in with Slack,
// waiting for them to approve or deny it.
type consent struct {
	Activation string `json:"v"`
	pendingAuthorization
	SlackUserID  string `json:"u"`
	AdminOffered bool   `json:"m,omitempty"`
}

// authorize checks an MCP client's authorization request and hands off to
// Sign in with Slack. Requests that can't be traced to a registered client
// and redirect URI get an error page, never a redirect.
func (s *server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	client, ok := s.client(q.Get("client_id"))
	if !ok {
		s.renderStatus(w, r, http.StatusBadRequest, views.Message("Unknown MCP client",
			"This MCP client isn't registered with OpenDX. Remove OpenDX from the client and add it again."))
		return
	}
	redirectURI := q.Get("redirect_uri")
	if redirectURI == "" && len(client.RedirectURIs) == 1 {
		redirectURI = client.RedirectURIs[0]
	}
	if !redirectAllowed(client.RedirectURIs, redirectURI) {
		s.renderStatus(w, r, http.StatusBadRequest, views.Message("Wrong redirect URI",
			"This MCP client asked OpenDX to send you somewhere it didn't register."))
		return
	}
	state := q.Get("state")
	fail := func(code, description string) {
		s.redirectToClient(w, r, redirectURI, state, url.Values{"error": {code}, "error_description": {description}})
	}
	switch {
	case q.Get("response_type") != "code":
		fail("unsupported_response_type", "response_type must be code")
		return
	case q.Get("code_challenge_method") != "S256" || !validCodeChallenge(q.Get("code_challenge")):
		fail("invalid_request", "PKCE with code_challenge_method S256 is required")
		return
	case jsonLength(state) > maxStateLength:
		fail("invalid_request", fmt.Sprintf("state must be at most %d bytes as JSON", maxStateLength))
		return
	case q.Get("resource") != "" && q.Get("resource") != s.mcpURL():
		fail("invalid_target", "resource must be "+s.mcpURL())
		return
	}
	pending := s.sessions.sealJSON(kindPending, s.Clock.Now().Add(slackAuthLifetime), pendingAuthorization{
		ClientHash: clientHash(q.Get("client_id")), ClientName: clientName(client.Name),
		RedirectURI: redirectURI, State: state, CodeChallenge: q.Get("code_challenge"),
	})
	if len(pending) > maxPendingLength {
		// The field limits make this unreachable; it guards the cookie if
		// they ever change.
		fail("invalid_request", "the authorization request is too large")
		return
	}
	s.beginSlackSignIn(w, r, pending)
}

// jsonLength is the number of bytes s takes once JSON-encoded.
func jsonLength(s string) int {
	b, _ := json.Marshal(s)
	return len(b)
}

// clientName trims a client's name and shortens it until it fits
// maxClientNameLength once JSON-encoded. Every rune takes at least one byte
// and the quotes take two, so it first cuts the name to the most runes that
// could fit; the loop then works on a few hundred bytes at most, however long
// the name sent to the unauthenticated registration endpoint.
func clientName(name string) string {
	r := []rune(strings.TrimSpace(name))
	if limit := maxClientNameLength - 2; len(r) > limit {
		r = r[:limit]
	}
	for len(r) > 0 && jsonLength(string(r)) > maxClientNameLength {
		r = r[:len(r)-1]
	}
	return string(r)
}

// redirectToClient sends the browser to the client's redirect URI with the
// given parameters, the state and opendx's issuer (RFC 9207).
func (s *server) redirectToClient(w http.ResponseWriter, r *http.Request, redirectURI, state string, params url.Values) {
	u, _ := url.Parse(redirectURI)
	v := u.Query()
	for k, vs := range params {
		v[k] = vs
	}
	if state != "" {
		v.Set("state", state)
	}
	v.Set("iss", s.BaseURL)
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// askConsent shows the Person who just signed in with Slack which client is
// asking for access, and where opendx will send them, so they can approve or
// deny it. Slack only says who the Person is; it doesn't know the client.
func (s *server) askConsent(w http.ResponseWriter, r *http.Request, pending string, person *ent.Person) {
	var p pendingAuthorization
	if !s.sessions.openJSON(kindPending, pending, &p) {
		s.renderStatus(w, r, http.StatusBadRequest, views.Message("Authorization failed",
			"OpenDX couldn't finish connecting your MCP client. Please try again from the client."))
		return
	}
	value := s.sessions.sealJSON(kindConsent, s.Clock.Now().Add(consentLifetime), consent{Activation: activation(person), pendingAuthorization: p, SlackUserID: person.SlackUserID, AdminOffered: person.Admin})
	destination := p.RedirectURI
	if u, err := url.Parse(p.RedirectURI); err == nil && u.Host != "" {
		destination = u.Scheme + "://" + u.Host
	}
	name := p.ClientName
	if name == "" {
		name = "An unnamed MCP client"
	}
	noFraming(w)
	s.render(w, r, views.OAuthConsent(name, destination, person.Name, value, person.Admin))
}

// failAuthorization ends an MCP authorization that can't go on, by sending
// the browser back to the client's redirect URI with an OAuth error and the
// client's state, so the client isn't left waiting. The redirect URI was
// checked against the client's registration before the pending
// authorization was sealed. If the pending authorization has expired, there
// is nowhere safe to send the browser, so it shows page instead.
func (s *server) failAuthorization(w http.ResponseWriter, r *http.Request, pending, code, description string, status int, page templ.Component) {
	var p pendingAuthorization
	if !s.sessions.openJSON(kindPending, pending, &p) {
		s.renderStatus(w, r, status, page)
		return
	}
	s.Logger.InfoContext(r.Context(), "MCP client authorization failed", "client_name", p.ClientName, "error", code)
	s.redirectToClient(w, r, p.RedirectURI, p.State, url.Values{"error": {code}, "error_description": {description}})
}

// noFraming stops other sites from showing a page in a frame, so they can't
// trick someone into clicking its buttons.
func noFraming(w http.ResponseWriter) {
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
}

// answerConsent records the Person's decision. Approving sends the browser
// back to the client with an authorization code; denying sends it back with
// access_denied.
func (s *server) answerConsent(w http.ResponseWriter, r *http.Request) {
	noFraming(w)
	var c consent
	if !s.sessions.openJSON(kindConsent, r.PostFormValue("consent"), &c) {
		s.renderStatus(w, r, http.StatusBadRequest, views.Message("Authorization expired",
			"This request to connect an MCP client has expired. Please try again from the client."))
		return
	}
	decision := r.PostFormValue("decision")
	switch decision {
	case "approve", "approve_admin":
	case "deny":
		s.Logger.InfoContext(r.Context(), "denied MCP client", "slack_user_id", c.SlackUserID, "client_name", c.ClientName)
		s.redirectToClient(w, r, c.RedirectURI, c.State, url.Values{"error": {"access_denied"}, "error_description": {"The Person denied access."}})
		return
	default:
		http.Error(w, "invalid consent decision", http.StatusBadRequest)
		return
	}
	person, err := s.People.Active(r.Context(), c.SlackUserID)
	if errors.Is(err, people.ErrNotAPerson) || errors.Is(err, people.ErrDeactivated) || (err == nil && activation(person) != c.Activation) {
		s.Logger.InfoContext(r.Context(), "MCP client authorization failed", "client_name", c.ClientName, "error", "access_denied")
		s.redirectToClient(w, r, c.RedirectURI, c.State, url.Values{"error": {"access_denied"},
			"error_description": {"The Person isn't an active Person in this OpenDX organization."}})
		return
	}
	if err != nil {
		s.Logger.ErrorContext(r.Context(), "checking the Person failed", "error", err)
		s.redirectToClient(w, r, c.RedirectURI, c.State, url.Values{"error": {"server_error"}, "error_description": {"OpenDX couldn't check the Person."}})
		return
	}
	adminAccess := decision == "approve_admin"
	if adminAccess && (!c.AdminOffered || !person.Admin) {
		s.redirectToClient(w, r, c.RedirectURI, c.State, url.Values{"error": {"access_denied"},
			"error_description": {"Admin access requires approval by a current Admin."}})
		return
	}
	code := s.sessions.sealJSON(kindOAuthCode, s.Clock.Now().Add(oauthCodeLifetime), authorizationCode{
		ClientHash: c.ClientHash, RedirectURI: c.RedirectURI, CodeChallenge: c.CodeChallenge,
		Activation: c.Activation, SlackUserID: c.SlackUserID, AdminAccess: adminAccess, Nonce: rand.Text(), Instance: s.instance,
	})
	s.Logger.InfoContext(r.Context(), "authorized MCP client", "slack_user_id", c.SlackUserID, "client_name", c.ClientName)
	s.redirectToClient(w, r, c.RedirectURI, c.State, url.Values{"code": {code}})
}

// authorizationCode is what an authorization code carries.
type authorizationCode struct {
	Activation    string `json:"v"`
	ClientHash    string `json:"c"`
	RedirectURI   string `json:"r"`
	CodeChallenge string `json:"p"`
	SlackUserID   string `json:"u"`
	AdminAccess   bool   `json:"m,omitempty"`
	// Nonce makes each code unique; redemption is tracked by it, so the same
	// code spelled differently can't be redeemed twice.
	Nonce string `json:"n"`
	// Instance is the opendx process that issued the code. Redeemed codes are
	// remembered in memory, so a restarted process refuses every code issued
	// before it started instead of forgetting which were used.
	Instance string `json:"i"`
}

// redeemedCodes remembers the nonces of authorization codes that were
// exchanged, until the codes expire, so each code works once.
type redeemedCodes struct {
	mu     sync.Mutex
	nonces map[string]time.Time
}

// redeem marks the code with nonce as used and reports whether it was unused.
func (c *redeemedCodes) redeem(nonce string, exp, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nonces == nil {
		c.nonces = map[string]time.Time{}
	}
	for k, e := range c.nonces {
		if now.After(e) {
			delete(c.nonces, k)
		}
	}
	if _, used := c.nonces[nonce]; used {
		return false
	}
	c.nonces[nonce] = exp
	return true
}

type accessToken struct {
	Activation  string `json:"v"`
	SlackUserID string `json:"u"`
	Resource    string `json:"a"`
	AdminAccess bool   `json:"m,omitempty"`
}

// token exchanges an authorization code for an access token.
func (s *server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "The request must be a form.")
		return
	}
	f := r.PostForm
	if f.Get("grant_type") != "authorization_code" {
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "Only authorization_code is supported.")
		return
	}
	if _, ok := s.client(f.Get("client_id")); !ok {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "Unknown client_id.")
		return
	}
	if res := f.Get("resource"); res != "" && res != s.mcpURL() {
		oauthError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.mcpURL())
		return
	}
	var code authorizationCode
	invalid := func() {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "The code is invalid, expired or already used.")
	}
	if !s.sessions.openJSON(kindOAuthCode, f.Get("code"), &code) || code.Instance != s.instance || code.Nonce == "" ||
		code.ClientHash != clientHash(f.Get("client_id")) ||
		// OAuth 2.1 clients omit redirect_uri, since PKCE binds the code to
		// them; one that is sent must match the authorization request's.
		f.Has("redirect_uri") && f.Get("redirect_uri") != code.RedirectURI {
		invalid()
		return
	}
	verifier := f.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	if len(verifier) < 43 || len(verifier) > 128 ||
		subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(code.CodeChallenge)) != 1 {
		invalid()
		return
	}
	now := s.Clock.Now()
	if !s.redeemed.redeem(code.Nonce, now.Add(oauthCodeLifetime), now) {
		invalid()
		return
	}
	person, err := s.People.Active(r.Context(), code.SlackUserID)
	if errors.Is(err, people.ErrNotAPerson) || errors.Is(err, people.ErrDeactivated) || (err == nil && activation(person) != code.Activation) {
		invalid()
		return
	}
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "OpenDX couldn't check the Person.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": s.sessions.sealJSON(kindAccessToken, now.Add(accessTokenLifetime), accessToken{Activation: code.Activation, SlackUserID: code.SlackUserID, Resource: s.mcpURL(), AdminAccess: code.AdminAccess}),
		"token_type":   "Bearer",
		"expires_in":   int(accessTokenLifetime.Seconds()),
	})
}

// authenticateMCP checks an MCP request's access token and returns the
// Person it was issued to, who must still be active.
func (s *server) authenticateMCP(ctx context.Context, token string) (mcp.Caller, error) {
	var t accessToken
	if !s.sessions.openJSON(kindAccessToken, token, &t) || t.Resource != s.mcpURL() {
		return mcp.Caller{}, fmt.Errorf("%w: unknown or expired access token", mcp.ErrInvalidToken)
	}
	p, err := s.People.Active(ctx, t.SlackUserID)
	if errors.Is(err, people.ErrNotAPerson) || errors.Is(err, people.ErrDeactivated) || (err == nil && activation(p) != t.Activation) {
		return mcp.Caller{}, fmt.Errorf("%w: the Person can't sign in", mcp.ErrInvalidToken)
	}
	if err != nil {
		return mcp.Caller{}, err
	}
	return mcp.Caller{PersonID: p.ID, SlackUserID: p.SlackUserID, AdminAccess: t.AdminAccess}, nil
}
