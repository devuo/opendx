package apptest

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/devuo/opendx/internal/slacksim"
)

// MCPRedirectURL is the loopback redirect URL the test MCP client registers.
// Nothing listens on it: the browser stops at the redirect and hands the code
// to the client.
const MCPRedirectURL = "http://127.0.0.1/callback"

// MCPURL is the URL of opendx's MCP endpoint.
func (h *Harness) MCPURL() string { return h.URL + "/mcp" }

// ConnectMCP connects a real MCP client to opendx over streamable HTTP. The
// client finds opendx's OAuth metadata from the server's 401, registers itself
// dynamically and authorizes with PKCE, sending a browser that is signed in to
// (fake) Slack as id through the authorization. The session is closed when the
// test ends.
func (h *Harness) ConnectMCP(id SlackIdentity) (*mcp.ClientSession, error) {
	return h.connectMCP(id, "approve")
}

// ConnectMCPAdmin connects a client after the Person explicitly approves Admin access.
func (h *Harness) ConnectMCPAdmin(id SlackIdentity) (*mcp.ClientSession, error) {
	return h.connectMCP(id, "approve_admin")
}

func (h *Harness) connectMCP(id SlackIdentity, decision string) (*mcp.ClientSession, error) {
	h.t.Helper()
	handler, err := h.mcpOAuthHandler(id, decision)
	if err != nil {
		return nil, err
	}
	return h.ConnectMCPWith(&mcp.StreamableClientTransport{Endpoint: h.MCPURL(), OAuthHandler: handler})
}

// ConnectMCPWith connects a real MCP client over the given transport.
func (h *Harness) ConnectMCPWith(transport mcp.Transport) (*mcp.ClientSession, error) {
	h.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "opendx-test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		return nil, err
	}
	h.t.Cleanup(func() { _ = session.Close() })
	return session, nil
}

// MCPAccessToken runs the same OAuth flow as ConnectMCP and returns the access
// token opendx issued, for tests that send raw HTTP requests.
func (h *Harness) MCPAccessToken(id SlackIdentity) (string, error) {
	h.t.Helper()
	handler, err := h.mcpOAuthHandler(id, "approve")
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, h.MCPURL(), strings.NewReader(`{}`))
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusUnauthorized {
		res.Body.Close()
		return "", fmt.Errorf("unauthenticated MCP request: status %d, want 401", res.StatusCode)
	}
	if err := handler.Authorize(context.Background(), req, res); err != nil {
		return "", err
	}
	ts, err := handler.TokenSource(context.Background())
	if err != nil {
		return "", err
	}
	tok, err := ts.Token()
	if err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

func (h *Harness) mcpOAuthHandler(id SlackIdentity, decision string) (*auth.AuthorizationCodeHandler, error) {
	return auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName:   "opendx test client",
				RedirectURIs: []string{MCPRedirectURL},
			},
		},
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			c := h.Client()
			page, redirect, err := c.OpenAuthorization(args.URL, id)
			if err == nil && page != nil {
				redirect, err = c.AnswerConsent(page, decision)
			}
			if err != nil {
				return nil, err
			}
			q := redirect.Query()
			if e := q.Get("error"); e != "" {
				return nil, fmt.Errorf("authorization refused: %s", e)
			}
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
}

// Authorize plays the browser in an OAuth authorization: it opens authURL
// while signed in to (fake) Slack as id, approves the request on opendx's
// consent page, and returns the URL opendx finally redirects to outside opendx and
// Slack, without fetching it. It fails if a page answers with anything other
// than a redirect or the consent page.
func (c *Client) Authorize(authURL string, id SlackIdentity) (*url.URL, error) {
	c.h.t.Helper()
	page, redirect, err := c.OpenAuthorization(authURL, id)
	if err != nil || page == nil {
		return redirect, err
	}
	return c.AnswerConsent(page, "approve")
}

// OpenAuthorization opens authURL while signed in to (fake) Slack as id and
// follows redirects. It returns opendx's consent page, or the URL outside opendx
// and Slack it was redirected to before reaching one.
func (c *Client) OpenAuthorization(authURL string, id SlackIdentity) (*Response, *url.URL, error) {
	c.h.t.Helper()
	c.h.SlackOIDC.AddIdentity(id)
	slackURL, _ := url.Parse(c.h.SlackOIDC.URL)
	c.http.Jar.SetCookies(slackURL, []*http.Cookie{slacksim.SignInCookie(id.UserID)})
	return c.follow(http.MethodGet, authURL, nil)
}

var consentField = regexp.MustCompile(`name="consent" value="([^"]+)"`)

// AnswerConsent submits opendx's consent page with the given decision
// ("approve" or "deny") and returns the URL opendx redirects to.
func (c *Client) AnswerConsent(page *Response, decision string) (*url.URL, error) {
	c.h.t.Helper()
	m := consentField.FindStringSubmatch(page.Body)
	if m == nil {
		return nil, fmt.Errorf("no consent form on page: %s", page.Body)
	}
	form := url.Values{"consent": {html.UnescapeString(m[1])}, "decision": {decision}}
	next, redirect, err := c.follow(http.MethodPost, c.h.URL+"/oauth/consent", form)
	if err == nil && next != nil {
		err = fmt.Errorf("consent answered with a page: %s", next.Body)
	}
	return redirect, err
}

// follow makes a request and follows redirects within opendx and Slack. It
// returns a page answered with 200, or the first URL outside opendx and Slack.
func (c *Client) follow(method, next string, form url.Values) (*Response, *url.URL, error) {
	for range 6 {
		if !strings.HasPrefix(next, c.h.URL+"/") && !strings.HasPrefix(next, c.h.SlackOIDC.URL+"/") {
			u, err := url.Parse(next)
			return nil, u, err
		}
		res := c.do(method, next, form)
		method, form = http.MethodGet, nil
		if res.Status == http.StatusOK {
			return res, nil, nil
		}
		if res.Status != http.StatusFound && res.Status != http.StatusSeeOther {
			return nil, nil, fmt.Errorf("%s: status %d: %s", next, res.Status, res.Body)
		}
		loc, err := url.Parse(next)
		if err != nil {
			return nil, nil, err
		}
		target, err := loc.Parse(res.Header.Get("Location"))
		if err != nil {
			return nil, nil, err
		}
		next = target.String()
	}
	return nil, nil, errors.New("too many redirects")
}
