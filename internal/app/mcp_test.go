package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

type mcpSnapshots struct {
	Snapshots []struct {
		ID       int    `json:"id"`
		SendDate string `json:"send_date"`
	} `json:"snapshots"`
}

type mcpDriverResults struct {
	SnapshotID       int      `json:"snapshot_id"`
	SendDate         string   `json:"send_date"`
	ExperienceIndex  *float64 `json:"experience_index"`
	MinimumGroupSize int      `json:"minimum_group_size"`
	Drivers          []struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		SurveyItem string   `json:"survey_item"`
		Score      *float64 `json:"score"`
		Responses  *int     `json:"responses"`
	} `json:"drivers"`
}

type mcpOption struct {
	Label string   `json:"label"`
	Value *float64 `json:"value"`
}

// optionValue returns the value of the option with the given label, and
// whether the option exists and has a value.
func optionValue(options []mcpOption, label string) (float64, bool) {
	for _, o := range options {
		if o.Label == label && o.Value != nil {
			return *o.Value, true
		}
	}
	return 0, false
}

type mcpLibrary struct {
	Drivers []struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		SurveyItem string   `json:"survey_item"`
		Workflows  []string `json:"workflows"`
		Options    []struct {
			Label string   `json:"label"`
			Value *float64 `json:"value"`
		} `json:"options"`
	} `json:"drivers"`
	Workflows []struct {
		Key        string      `json:"key"`
		Unit       string      `json:"unit"`
		OptimalMin *float64    `json:"optimal_min"`
		OptimalMax *float64    `json:"optimal_max"`
		Options    []mcpOption `json:"options"`
	} `json:"workflows"`
	Outcomes []struct {
		Key     string      `json:"key"`
		Options []mcpOption `json:"options"`
	} `json:"outcomes"`
	AllocationQuestions []struct{ Key string } `json:"allocation_questions"`
	DriverScale         struct {
		Options    []string `json:"options"`
		Favorable  []string `json:"favorable"`
		Excluded   []string `json:"excluded"`
		Definition string   `json:"definition"`
	} `json:"driver_scale"`
	ExperienceIndex  string `json:"experience_index"`
	MinimumGroupSize int    `json:"minimum_group_size"`
	Attributes       []struct {
		Key          string      `json:"key"`
		Name         string      `json:"name"`
		SurveyItem   string      `json:"survey_item"`
		SelfReported bool        `json:"self_reported"`
		Definition   string      `json:"definition"`
		Options      []mcpOption `json:"options"`
	} `json:"attributes"`
}

// callTool calls an MCP tool and decodes its structured result into out.
func callTool(t *testing.T, s *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	if out != nil && !res.IsError {
		b, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("decode %s result %s: %v", name, b, err)
		}
	}
	return res
}

func connectMCP(t *testing.T, h *apptest.Harness, p seed.FakePerson) *mcp.ClientSession {
	t.Helper()
	s, err := h.ConnectMCP(slackIdentity(p))
	if err != nil {
		t.Fatalf("connect MCP client as %s: %v", p.Name, err)
	}
	return s
}

func TestMCPClientAuthorizesThroughSlackAndListsTools(t *testing.T) {
	h := apptest.New(t)
	s := connectMCP(t, h, activePerson(t, false))

	tools, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" {
			t.Errorf("tool %s has no description", tool.Name)
		}
	}
	for _, tool := range tools.Tools {
		if tool.Name == "get_overview" &&
			(!strings.Contains(tool.Description, "Participation") || strings.Contains(strings.ToLower(tool.Description), "response rate")) {
			t.Errorf("Results Summary tool should describe Participation: %s", tool.Description)
		}
	}

	for _, want := range []string{"list_snapshots", "get_driver_results", "describe_question_library"} {
		if !slices.Contains(names, want) {
			t.Errorf("tools %v are missing %s", names, want)
		}
	}
	if !slices.ContainsFunc(h.Logs.Lines(), func(l string) bool {
		return strings.Contains(l, "authorized MCP client") && strings.Contains(l, activePerson(t, false).SlackUserID)
	}) {
		t.Error("no log line records the MCP authorization")
	}
}

func TestMCPAuthorizationRefusesPeopleWhoCantSignIn(t *testing.T) {
	h := apptest.New(t)
	stranger := apptest.SlackIdentity{UserID: "U9STRANGER", TeamID: "T0000001", Name: "Stranger", Email: "stranger@example.com", EmailVerified: true}
	if _, err := h.ConnectMCP(stranger); err == nil {
		t.Error("someone who isn't a Person connected an MCP client")
	}
	gone := deactivatedPerson(t)
	deactivateInSlack(t, h, gone)
	if _, err := h.ConnectMCP(slackIdentity(gone)); err == nil {
		t.Error("a deactivated Person connected an MCP client")
	}

	// The client is told, at its redirect URI, rather than left waiting.
	cfg := registerOAuthClient(t, h, "client", apptest.MCPRedirectURL)
	for name, id := range map[string]apptest.SlackIdentity{"not a Person": stranger, "deactivated": slackIdentity(gone)} {
		redirect, err := h.Client().Authorize(cfg.AuthCodeURL("s-"+name, oauth2.S256ChallengeOption(oauth2.GenerateVerifier())), id)
		if err != nil || !strings.HasPrefix(redirect.String(), apptest.MCPRedirectURL+"?") ||
			redirect.Query().Get("error") != "access_denied" || redirect.Query().Get("state") != "s-"+name ||
			redirect.Query().Get("iss") != h.URL || redirect.Query().Get("code") != "" {
			t.Errorf("%s: authorization went to %v (%v)", name, redirect, err)
		}
	}

	// Someone deactivated after reaching the consent page is refused when
	// they approve, and the client is told.
	who := activePerson(t, false)
	page, _, err := h.Client().OpenAuthorization(cfg.AuthCodeURL("s-late", oauth2.S256ChallengeOption(oauth2.GenerateVerifier())), slackIdentity(who))
	if err != nil || page == nil {
		t.Fatalf("open consent page: %v", err)
	}
	deactivateInSlack(t, h, who)
	redirect, err := h.Client().AnswerConsent(page, "approve")
	if err != nil || redirect.Query().Get("error") != "access_denied" || redirect.Query().Get("state") != "s-late" || redirect.Query().Get("code") != "" {
		t.Errorf("approve after deactivation went to %v (%v)", redirect, err)
	}

	// A failed exchange with Slack is reported to the client too.
	h.SlackOIDC.IssueWrongNonce()
	redirect, err = h.Client().Authorize(cfg.AuthCodeURL("s-nonce", oauth2.S256ChallengeOption(oauth2.GenerateVerifier())), slackIdentity(activePerson(t, true)))
	if err != nil || redirect.Query().Get("error") != "server_error" || redirect.Query().Get("state") != "s-nonce" || redirect.Query().Get("code") != "" {
		t.Errorf("failed Slack exchange went to %v (%v)", redirect, err)
	}
}

// webDriverRow is a Driver row as the web app's Drivers page renders it: its
// Driver score and Responses cells.
type webDriverRow struct{ score, responses string }

var webDriverRows = regexp.MustCompile(`(?s)<th scope="row"[^>]*>\s*(?:<a [^>]*>)?([^<]+?)(?:</a>)?\s*<p[^>]*>.*?</p>\s*</th>(.*?)</tr>`)
var webCells = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
var webTags = regexp.MustCompile(`(?s)<[^>]*>`)

func webDrivers(t *testing.T, body string) map[string]webDriverRow {
	t.Helper()
	rows := map[string]webDriverRow{}
	for _, m := range webDriverRows.FindAllStringSubmatch(body, -1) {
		cells := webCells.FindAllStringSubmatch(m[2], -1)
		if len(cells) < 2 {
			t.Fatalf("Driver row %q has %d cells", m[1], len(cells))
		}
		text := func(i int) string { return strings.TrimSpace(webTags.ReplaceAllString(cells[i][1], "")) }
		rows[html.UnescapeString(m[1])] = webDriverRow{score: text(0), responses: text(1)}
	}
	return rows
}

var webExperienceIndex = regexp.MustCompile(`(?s)Experience Index</h2>\s*<p[^>]*>([^<]+)</p>`)

func TestMCPDriverResultsMatchTheWebApp(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm(snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time", "feedback_loop"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("select Drivers: %d %s", res.Status, res.Body)
	}
	scheduleAndOpen(t, h, a)
	viewer := activePerson(t, false)
	for i, ratings := range []struct{ documentation, focus, feedback string }{
		{"5", "3", "5"}, {"4", "3", "5"}, {"2", "3", "0"}, {"0", "3", "0"},
	} {
		c := h.Client()
		c.LoginAs(seed.People[i+1].SlackUserID)
		path := surveyPath(t, c)
		values := url.Values{"driver:documentation": {ratings.documentation}, "driver:focus_time": {ratings.focus}, "driver:feedback_loop": {ratings.feedback}}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), values); res.Status != http.StatusSeeOther {
			t.Fatalf("save ratings: %d %s", res.Status, res.Body)
		}
		if res := c.PostForm(surveyFormAction(t, c.Get(path)), oneVote("documentation", "Improve documentation", "global")); res.Status != http.StatusSeeOther {
			t.Fatalf("save Votes: %d %s", res.Status, res.Body)
		}
		if res := finishOutcomes(t, c, path, outcomeAnswers()); res.Status != http.StatusSeeOther {
			t.Fatalf("finish Response: %d %s", res.Status, res.Body)
		}
	}
	closePath := snapshotClosePath(t, a)
	openID, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(closePath, snapshotSettings+"/"), "/close"))

	s := connectMCP(t, h, viewer)
	var listed mcpSnapshots
	callTool(t, s, "list_snapshots", nil, &listed)
	if len(listed.Snapshots) != 3 || slices.ContainsFunc(listed.Snapshots, func(sn struct {
		ID       int    `json:"id"`
		SendDate string `json:"send_date"`
	}) bool {
		return sn.ID == openID
	}) {
		t.Fatalf("list_snapshots before close = %+v, want the 3 seeded closed Snapshots only", listed)
	}
	if res := callTool(t, s, "get_driver_results", map[string]any{"snapshot_id": openID}, nil); !res.IsError {
		t.Fatalf("get_driver_results returned an Open Snapshot: %+v", res.StructuredContent)
	}

	h.Clock.Set(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC))
	if res := a.PostForm(closePath, nil); res.Status != http.StatusSeeOther {
		t.Fatalf("close Snapshot: %d %s", res.Status, res.Body)
	}

	browser := h.Client()
	browser.LoginAs(viewer.SlackUserID)
	webPage := browser.Get("/results")
	options := resultsSnapshotOptions(t, webPage.Body, "snapshot")
	callTool(t, s, "list_snapshots", nil, &listed)
	if len(listed.Snapshots) != len(options) {
		t.Fatalf("list_snapshots = %+v, web app lists %v", listed, options)
	}
	for i, sn := range listed.Snapshots {
		date, err := time.Parse(time.DateOnly, sn.SendDate)
		if err != nil || strconv.Itoa(sn.ID) != options[i][1] || date.Format("2 Jan 2006") != options[i][2] {
			t.Errorf("Snapshot %d: MCP %d %s, web %s %s", i, sn.ID, sn.SendDate, options[i][1], options[i][2])
		}
	}
	if listed.Snapshots[0].ID != openID {
		t.Fatalf("closed Snapshot %d isn't the latest listed: %+v", openID, listed)
	}

	if res := callTool(t, s, "get_driver_results", map[string]any{"filter": "writes-code:yes"}, nil); !res.IsError {
		t.Fatal("get_driver_results accepted the removed filter")
	}
	var latest mcpDriverResults
	callTool(t, s, "get_driver_results", nil, &latest)
	if latest.SnapshotID != openID {
		t.Errorf("get_driver_results without snapshot_id returned Snapshot %d, want the latest (%d)", latest.SnapshotID, openID)
	}

	sawSuppressed := false
	for _, sn := range listed.Snapshots {
		var got mcpDriverResults
		callTool(t, s, "get_driver_results", map[string]any{"snapshot_id": sn.ID}, &got)
		page := browser.Get(fmt.Sprintf("/results/%d", sn.ID)).Body
		web := webDrivers(t, page)
		if got.SnapshotID != sn.ID || got.SendDate != sn.SendDate || got.MinimumGroupSize != 3 || len(got.Drivers) != len(web) || len(web) == 0 {
			t.Fatalf("Snapshot %d: MCP %+v, web rows %v", sn.ID, got, web)
		}
		wantIndex := webIndex(got.ExperienceIndex)
		if m := webExperienceIndex.FindStringSubmatch(page); m == nil || strings.TrimSpace(m[1]) != wantIndex {
			t.Errorf("Snapshot %d: MCP Experience Index %s, web %v", sn.ID, wantIndex, m)
		}
		for _, d := range got.Drivers {
			want := webDriverRow{score: "Hidden", responses: "Hidden"}
			if d.Score != nil && d.Responses != nil {
				want = webDriverRow{score: fmt.Sprintf("%.1f%%", *d.Score), responses: strconv.Itoa(*d.Responses)}
			} else if d.Score != nil || d.Responses != nil {
				t.Errorf("Snapshot %d Driver %s shows a score or count but not both: %+v", sn.ID, d.Name, d)
			} else {
				sawSuppressed = true
			}
			if web[d.Name] != want {
				t.Errorf("Snapshot %d Driver %s: MCP %+v, web %+v", sn.ID, d.Name, want, web[d.Name])
			}
			if d.Key == "" || d.SurveyItem == "" {
				t.Errorf("Snapshot %d Driver %s has no key or survey item", sn.ID, d.Name)
			}
		}
	}
	if !sawSuppressed {
		t.Error("no Driver was suppressed, so suppression wasn't compared")
	}

	byKey := map[string]*float64{}
	for _, d := range latest.Drivers {
		byKey[d.Key] = d.Score
	}
	if byKey["documentation"] == nil || fmt.Sprintf("%.1f", *byKey["documentation"]) != "66.7" ||
		byKey["focus_time"] == nil || *byKey["focus_time"] != 0 || byKey["feedback_loop"] != nil {
		t.Errorf("closed Snapshot Driver scores = %+v, want documentation 66.7, focus time 0 and feedback loop hidden", latest)
	}

	if res := callTool(t, s, "get_driver_results", map[string]any{"snapshot_id": 99999}, nil); !res.IsError {
		t.Error("get_driver_results returned an unknown Snapshot")
	}
}

func TestMCPDescribesTheQuestionLibrary(t *testing.T) {
	h := apptest.New(t)
	a := admin(t, h)
	if res := a.PostForm("/settings/organization", url.Values{"organization_name": {"Example Org"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("set organization: %d %s", res.Status, res.Body)
	}
	lib := defaultLibrary(t)
	// Archive the first Driver and relabel the second one's "Always" option.
	archived, relabeled := lib.Drivers[0], lib.Drivers[1]
	if res := a.PostForm(questionLibraryPath+"/driver/"+archived.Key+"/archive", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("archive Driver: %d %s", res.Status, res.Body)
	}
	if res := a.PostForm(questionLibraryPath+"/driver/"+relabeled.Key, driverEditForm()); res.Status != http.StatusSeeOther {
		t.Fatalf("relabel Driver: %d %s", res.Status, res.Body)
	}
	lib.Drivers = lib.Drivers[1:]
	lib.Drivers[0].Name = "Updated Driver"
	s := connectMCP(t, h, activePerson(t, false))

	var got mcpLibrary
	result := callTool(t, s, "describe_question_library", nil, &got)
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "writes_code") || strings.Contains(string(raw), "Writes code") || len(got.Attributes) != 0 {
		t.Fatalf("library includes the removed Attribute: %s", raw)
	}
	if len(got.Drivers) != len(lib.Drivers) || len(got.Workflows) != len(lib.Workflows) ||
		len(got.Outcomes) != len(lib.Outcomes) || len(got.AllocationQuestions) != len(lib.AllocationQuestions) {
		t.Fatalf("library sizes differ from the default library: %+v", got)
	}
	for i, d := range got.Drivers {
		want := lib.Drivers[i]
		related := slices.Sorted(slices.Values(d.Workflows))
		if d.Key != want.Key || d.Name != want.Name || !slices.Equal(related, slices.Sorted(slices.Values(want.Workflows))) {
			t.Errorf("Driver %d = %+v, want %+v", i, d, want)
		}
		if d.Key == relabeled.Key {
			var labels []string
			for _, o := range d.Options {
				labels = append(labels, o.Label)
			}
			last := d.Options[len(d.Options)-1]
			if !slices.Contains(labels, "Every time") || slices.Contains(labels, "Always") || last.Value != nil || d.Options[4].Value == nil || *d.Options[4].Value != 5 {
				t.Errorf("relabeled Driver options = %+v", d.Options)
			}
		}
		if d.Key == "documentation" && !strings.Contains(d.SurveyItem, "At Example Org,") {
			t.Errorf("documentation survey item isn't rendered for the organization: %q", d.SurveyItem)
		}
	}
	for i, w := range got.Workflows {
		want := lib.Workflows[i]
		for _, o := range want.Options {
			if v, ok := optionValue(w.Options, o.Label); !ok || v != o.Value {
				t.Errorf("Workflow %s option %q = %v (present %v), want %v", w.Key, o.Label, v, ok, o.Value)
			}
		}
		if w.Key != want.Key || w.Unit != want.Unit || (w.OptimalMin == nil) != (want.OptimalMin == nil) || (w.OptimalMax == nil) != (want.OptimalMax == nil) {
			t.Errorf("Workflow %d = %+v, want %+v", i, w, want)
		}
	}
	for i, o := range got.Outcomes {
		for _, want := range lib.Outcomes[i].Options {
			if v, ok := optionValue(o.Options, want.Label); !ok || v != want.Value {
				t.Errorf("Outcome %s option %q = %v (present %v), want %v", o.Key, want.Label, v, ok, want.Value)
			}
		}
	}
	if !slices.Equal(got.DriverScale.Options, []string{"Never", "Rarely", "Sometimes", "Very often", "Always", "I don't know / Not applicable"}) ||
		!slices.Equal(got.DriverScale.Favorable, []string{"Very often", "Always"}) ||
		!slices.Equal(got.DriverScale.Excluded, []string{"I don't know / Not applicable"}) ||
		got.DriverScale.Definition == "" || got.ExperienceIndex == "" || got.MinimumGroupSize != 3 {
		t.Errorf("scale and scoring definitions = %+v", got)
	}
}

// bearerTransport adds a fixed bearer token to every request.
type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connectWithToken(h *apptest.Harness, token string) error {
	_, err := h.ConnectMCPWith(&mcp.StreamableClientTransport{
		Endpoint: h.MCPURL(), HTTPClient: &http.Client{Transport: bearerTransport{token}}, MaxRetries: -1,
	})
	return err
}

func postMCP(t *testing.T, h *apptest.Harness, header http.Header) *http.Response {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	req, _ := http.NewRequest(http.MethodPost, h.MCPURL(), strings.NewReader(body))
	req.Header = header
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func TestMCPRefusesUnauthenticatedCalls(t *testing.T) {
	h := apptest.New(t)
	who := activePerson(t, false)

	res := postMCP(t, h, http.Header{})
	wantMetadata := `resource_metadata="` + h.URL + `/.well-known/oauth-protected-resource/mcp"`
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(res.Header.Get("WWW-Authenticate"), wantMetadata) {
		t.Fatalf("no token: status %d, WWW-Authenticate %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
	if _, err := h.ConnectMCPWith(&mcp.StreamableClientTransport{Endpoint: h.MCPURL(), MaxRetries: -1}); err == nil {
		t.Error("an MCP client without a token connected")
	}

	// A signed-in browser's session cookie isn't an MCP credential.
	browser := h.Client()
	browser.LoginAs(who.SlackUserID)
	jarURL, _ := url.Parse(h.URL)
	header := http.Header{}
	for _, c := range browserCookies(t, browser, jarURL) {
		header.Add("Cookie", c.Name+"="+c.Value)
		if res := postMCP(t, h, http.Header{"Authorization": {"Bearer " + c.Value}}); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("session cookie as bearer token: status %d", res.StatusCode)
		}
	}
	if res := postMCP(t, h, header); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("session cookie: status %d", res.StatusCode)
	}
	if err := connectWithToken(h, "not-a-token"); err == nil {
		t.Error("a made-up token was accepted")
	}

	token, err := h.MCPAccessToken(slackIdentity(who))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if err := connectWithToken(h, token); err != nil {
		t.Fatalf("valid token refused: %v", err)
	}
	if err := connectWithToken(h, token[:len(token)-2]+"xx"); err == nil {
		t.Error("a tampered token was accepted")
	}

	h.Clock.Advance(25 * time.Hour)
	if err := connectWithToken(h, token); err == nil {
		t.Error("an expired token was accepted")
	}

	fresh, err := h.MCPAccessToken(slackIdentity(who))
	if err != nil {
		t.Fatalf("authorize again: %v", err)
	}
	deactivateInSlack(t, h, who)
	if err := connectWithToken(h, fresh); err == nil {
		t.Error("a deactivated Person's token was accepted")
	}
}

func browserCookies(t *testing.T, c *apptest.Client, u *url.URL) []*http.Cookie {
	t.Helper()
	cookies := c.Cookies(u)
	if len(cookies) == 0 {
		t.Fatal("signed-in browser has no cookies")
	}
	return cookies
}

func TestOAuthAuthorizationServer(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	c := h.Client()

	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	getJSON(t, c, "/.well-known/oauth-protected-resource/mcp", &prm)
	if prm.Resource != h.MCPURL() || !slices.Equal(prm.AuthorizationServers, []string{h.URL}) {
		t.Fatalf("protected resource metadata = %+v", prm)
	}
	var asm struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RegistrationEndpoint  string   `json:"registration_endpoint"`
		CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
		AuthMethods           []string `json:"token_endpoint_auth_methods_supported"`
	}
	getJSON(t, c, "/.well-known/oauth-authorization-server", &asm)
	if asm.Issuer != h.URL || asm.RegistrationEndpoint == "" || !slices.Equal(asm.CodeChallengeMethods, []string{"S256"}) || !slices.Equal(asm.AuthMethods, []string{"none"}) {
		t.Fatalf("authorization server metadata = %+v", asm)
	}

	register := func(redirectURIs ...string) (int, map[string]any) {
		b, _ := json.Marshal(map[string]any{"client_name": "manual", "redirect_uris": redirectURIs})
		res := c.PostJSON("/oauth/register", string(b))
		var out map[string]any
		_ = json.Unmarshal([]byte(res.Body), &out)
		return res.Status, out
	}
	tooLong := "https://example.com/" + strings.Repeat("a", 493)
	for _, bad := range [][]string{{"http://evil.example/callback"}, {"javascript:alert(1)"}, {}, {tooLong}} {
		if status, out := register(bad...); status != http.StatusBadRequest || out["error"] != "invalid_redirect_uri" && out["error"] != "invalid_client_metadata" {
			t.Errorf("register %v: %d %v", bad, status, out)
		}
	}
	status, client := register(apptest.MCPRedirectURL)
	clientID, _ := client["client_id"].(string)
	if status != http.StatusCreated || clientID == "" || client["token_endpoint_auth_method"] != "none" {
		t.Fatalf("register: %d %v", status, client)
	}

	cfg := &oauth2.Config{
		ClientID:    clientID,
		Endpoint:    oauth2.Endpoint{AuthURL: asm.AuthorizationEndpoint, TokenURL: asm.TokenEndpoint, AuthStyle: oauth2.AuthStyleInParams},
		RedirectURL: apptest.MCPRedirectURL,
	}
	resource := oauth2.SetAuthURLParam("resource", h.MCPURL())

	// Without PKCE, the client gets an error back instead of a sign-in.
	redirect, err := h.Client().Authorize(cfg.AuthCodeURL("s1", resource), who)
	if err != nil || redirect.Query().Get("error") != "invalid_request" || redirect.Query().Get("state") != "s1" {
		t.Errorf("authorize without PKCE: %v %v", redirect, err)
	}
	// An unregistered redirect URI is never redirected to.
	other := *cfg
	other.RedirectURL = "http://127.0.0.1/elsewhere"
	if redirect, err := h.Client().Authorize(other.AuthCodeURL("s2", oauth2.S256ChallengeOption("v")), who); err == nil {
		t.Errorf("authorize with an unregistered redirect URI went to %v", redirect)
	}
	if redirect, err := h.Client().Authorize(strings.Replace(cfg.AuthCodeURL("s3", oauth2.S256ChallengeOption("v")), "client_id=", "client_id=x", 1), who); err == nil {
		t.Errorf("authorize with an unknown client went to %v", redirect)
	}

	verifier := oauth2.GenerateVerifier()
	redirect, err = h.Client().Authorize(cfg.AuthCodeURL("s4", oauth2.S256ChallengeOption(verifier), resource), who)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	q := redirect.Query()
	if q.Get("state") != "s4" || q.Get("code") == "" || q.Get("iss") != h.URL {
		t.Fatalf("authorization response = %v", redirect)
	}
	ctx := context.Background()
	if _, err := cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(oauth2.GenerateVerifier())); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("exchange with the wrong verifier: %v", err)
	}
	tok, err := cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier), resource)
	if err != nil || tok.AccessToken == "" || tok.TokenType != "Bearer" || tok.Expiry.IsZero() {
		t.Fatalf("exchange: %+v %v", tok, err)
	}
	if err := connectWithToken(h, tok.AccessToken); err != nil {
		t.Errorf("issued token refused: %v", err)
	}
	if _, err := cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier)); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("reusing a code: %v", err)
	}
	// The same code spelled differently is still the same code.
	code := q.Get("code")
	if _, err := cfg.Exchange(ctx, code[:1]+"\n"+code[1:], oauth2.VerifierOption(verifier)); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("reusing a code with a different encoding: %v", err)
	}

	// Codes expire quickly.
	verifier = oauth2.GenerateVerifier()
	redirect, err = h.Client().Authorize(cfg.AuthCodeURL("s5", oauth2.S256ChallengeOption(verifier)), who)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	h.Clock.Advance(11 * time.Minute)
	if _, err := cfg.Exchange(ctx, redirect.Query().Get("code"), oauth2.VerifierOption(verifier)); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("exchanging an expired code: %v", err)
	}
}

func getJSON(t *testing.T, c *apptest.Client, path string, out any) {
	t.Helper()
	res := c.Get(path)
	if res.Status != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, res.Status, res.Body)
	}
	if err := json.Unmarshal([]byte(res.Body), out); err != nil {
		t.Fatalf("GET %s: %v: %s", path, err, res.Body)
	}
}

// registerOAuthClient registers a client through dynamic client registration
// and returns its OAuth config.
func registerOAuthClient(t *testing.T, h *apptest.Harness, name, redirectURI string) *oauth2.Config {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"client_name": name, "redirect_uris": []string{redirectURI}})
	res := h.Client().PostJSON("/oauth/register", string(b))
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal([]byte(res.Body), &out); err != nil || res.Status != http.StatusCreated || out.ClientID == "" {
		t.Fatalf("register: %d %s", res.Status, res.Body)
	}
	return &oauth2.Config{
		ClientID:    out.ClientID,
		Endpoint:    oauth2.Endpoint{AuthURL: h.URL + "/oauth/authorize", TokenURL: h.URL + "/oauth/token", AuthStyle: oauth2.AuthStyleInParams},
		RedirectURL: redirectURI,
	}
}

func TestOAuthAsksThePersonToApproveTheClient(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	cfg := registerOAuthClient(t, h, "Evil <b>Assistant</b>", "https://evil.example/callback")
	verifier := oauth2.GenerateVerifier()
	authURL := cfg.AuthCodeURL("s1", oauth2.S256ChallengeOption(verifier))

	browser := h.Client()
	page, redirect, err := browser.OpenAuthorization(authURL, who)
	if err != nil || page == nil {
		t.Fatalf("authorization went to %v without asking (%v)", redirect, err)
	}
	for _, want := range []string{"Evil &lt;b&gt;Assistant&lt;/b&gt;", "evil.example", "Approve", "Deny", activePerson(t, false).Name} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("consent page is missing %q:\n%s", want, page.Body)
		}
	}
	if page.Header.Get("X-Frame-Options") != "DENY" || !strings.Contains(page.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("consent page can be framed: %v", page.Header)
	}
	if slices.ContainsFunc(h.Logs.Lines(), func(l string) bool { return strings.Contains(l, "authorized MCP client") }) {
		t.Error("the client was authorized before the Person approved")
	}

	// A form posted from another site is refused.
	consent := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(page.Body)
	if consent == nil {
		t.Fatal("no consent value")
	}
	req, _ := http.NewRequest(http.MethodPost, h.URL+"/oauth/consent", strings.NewReader(url.Values{
		"consent": {html.UnescapeString(consent[1])}, "decision": {"approve"},
	}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site consent: status %d", res.StatusCode)
	}
	if r := browser.PostForm("/oauth/consent", url.Values{"consent": {"forged"}, "decision": {"approve"}}); r.Status != http.StatusBadRequest {
		t.Errorf("forged consent: status %d", r.Status)
	}

	if strings.Contains(page.Body, "approve_admin") {
		t.Error("consent offers Admin access to a non-Admin")
	}
	escalated, err := browser.AnswerConsent(page, "approve_admin")
	if err != nil || escalated.Query().Get("error") != "access_denied" || escalated.Query().Get("code") != "" {
		t.Errorf("Admin consent for a non-Admin went to %v (%v)", escalated, err)
	}

	denied, err := browser.AnswerConsent(page, "deny")
	if err != nil || denied.Host != "evil.example" || denied.Query().Get("error") != "access_denied" ||
		denied.Query().Get("state") != "s1" || denied.Query().Get("code") != "" {
		t.Fatalf("deny went to %v (%v)", denied, err)
	}

	approved, err := browser.AnswerConsent(page, "approve")
	if err != nil || approved.Query().Get("code") == "" || approved.Query().Get("state") != "s1" {
		t.Fatalf("approve went to %v (%v)", approved, err)
	}
	if _, err := cfg.Exchange(context.Background(), approved.Query().Get("code"), oauth2.VerifierOption(verifier)); err != nil {
		t.Errorf("exchange approved code: %v", err)
	}

	// The consent page expires.
	page, _, err = h.Client().OpenAuthorization(authURL, who)
	if err != nil || page == nil {
		t.Fatalf("open authorization: %v", err)
	}
	h.Clock.Advance(11 * time.Minute)
	if _, err := h.Client().AnswerConsent(page, "approve"); err == nil {
		t.Error("an expired consent page was accepted")
	}
}

func TestOAuthCodesDontSurviveARestart(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	cfg := registerOAuthClient(t, h, "client", apptest.MCPRedirectURL)
	verifier := oauth2.GenerateVerifier()
	redirect, err := h.Client().Authorize(cfg.AuthCodeURL("s", oauth2.S256ChallengeOption(verifier)), who)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	code := redirect.Query().Get("code")
	if _, err := cfg.Exchange(context.Background(), code, oauth2.VerifierOption(verifier)); err != nil {
		t.Fatalf("exchange: %v", err)
	}

	// The same database and session secret, served by a new process.
	restarted := apptest.New(t, apptest.WithDatabase(h.DatabasePath), apptest.WithoutSeed())
	again := *cfg
	again.Endpoint.TokenURL = restarted.URL + "/oauth/token"
	if _, err := again.Exchange(context.Background(), code, oauth2.VerifierOption(verifier)); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("a redeemed code worked again after a restart: %v", err)
	}
}

func TestOAuthSignInCookieStaysSmall(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	registers := func(name, redirectURI string) bool {
		b, _ := json.Marshal(map[string]any{"client_name": name, "redirect_uris": []string{redirectURI}})
		return h.Client().PostJSON("/oauth/register", string(b)).Status == http.StatusCreated
	}
	// The longest accepted redirect URI, made of characters that JSON escapes.
	redirectURI := ""
	for n := 600; n > 0; n-- {
		candidate := "https://example.com/cb?a=" + strings.Repeat("&<>", n)
		if registers("x", candidate) {
			redirectURI = candidate
			break
		}
	}
	if redirectURI == "" {
		t.Fatal("no escaping redirect URI was accepted")
	}
	if registers("x", redirectURI+strings.Repeat("a", 600)) {
		t.Error("an over-long redirect URI was registered")
	}
	// A client name that JSON escapes, far longer than opendx keeps.
	cfg := registerOAuthClient(t, h, strings.Repeat("\u2028\"\\<", 200), redirectURI)

	// The longest accepted state, also made of escaped characters.
	challenge := oauth2.SetAuthURLParam("code_challenge", strings.Repeat("c", 128))
	method := oauth2.SetAuthURLParam("code_challenge_method", "S256")
	var largest *apptest.Response
	for n := 600; n > 0 && largest == nil; n-- {
		res := h.Client().Get(strings.TrimPrefix(cfg.AuthCodeURL(strings.Repeat("<\"&", n), challenge, method), h.URL))
		if res.Status == http.StatusFound && strings.HasPrefix(res.Header.Get("Location"), h.SlackOIDC.URL) {
			largest = res
		}
	}
	if largest == nil {
		t.Fatal("no escaping state was accepted")
	}
	for _, c := range largest.Header.Values("Set-Cookie") {
		if len(c) > 4000 {
			t.Errorf("Set-Cookie is %d bytes, over browsers' 4096-byte limit", len(c))
		}
	}

	// A state past the limit is refused rather than stored.
	redirect, err := h.Client().Authorize(cfg.AuthCodeURL(strings.Repeat("s", 513), oauth2.S256ChallengeOption(oauth2.GenerateVerifier())), who)
	if err != nil || redirect.Query().Get("error") != "invalid_request" {
		t.Errorf("over-long state went to %v (%v)", redirect, err)
	}
	// The largest accepted request still completes through Slack.
	verifier := oauth2.GenerateVerifier()
	state := ""
	for n := 600; n > 0; n-- {
		candidate := strings.Repeat("<\"&", n)
		res := h.Client().Get(strings.TrimPrefix(cfg.AuthCodeURL(candidate, oauth2.S256ChallengeOption(verifier)), h.URL))
		if strings.HasPrefix(res.Header.Get("Location"), h.SlackOIDC.URL) {
			state = candidate
			break
		}
	}
	redirect, err = h.Client().Authorize(cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), who)
	if err != nil || redirect.Query().Get("code") == "" || redirect.Query().Get("state") != state {
		t.Errorf("largest request went to %v (%v)", redirect, err)
	}
}

func TestOAuthRegistrationShortensHugeClientNamesCheaply(t *testing.T) {
	h := apptest.New(t)
	// Each name makes a request body of about 60 KB, just under the 64 KB
	// registration limit; < and & take six bytes each in JSON.
	for char, n := range map[string]int{"a": 60000, "<": 10000, "&": 10000} {
		name := strings.Repeat(char, n)
		b, _ := json.Marshal(map[string]any{"client_name": name, "redirect_uris": []string{apptest.MCPRedirectURL}})
		start := time.Now()
		res := h.Client().PostJSON("/oauth/register", string(b))
		// Shortening the name used to take seconds of CPU per request; it
		// must stay far below that so registration can't tie up opendx.
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("registering a %d-character %q name took %v", n, char, elapsed)
		}
		var out struct {
			ClientName string `json:"client_name"`
		}
		if err := json.Unmarshal([]byte(res.Body), &out); err != nil || res.Status != http.StatusCreated ||
			out.ClientName == "" || len([]rune(out.ClientName)) > 200 || !strings.HasPrefix(name, out.ClientName) {
			t.Errorf("register %q name: %d, name of %d characters", char, res.Status, len([]rune(out.ClientName)))
		}
	}
}

func TestMCPRefusesRequestsFromOtherOrigins(t *testing.T) {
	h := apptest.New(t)
	token, err := h.MCPAccessToken(slackIdentity(activePerson(t, false)))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	bearer := "Bearer " + token
	for _, origin := range []string{"https://evil.example", "null", h.URL + ".evil.example"} {
		for _, header := range []http.Header{{"Authorization": {bearer}, "Origin": {origin}}, {"Origin": {origin}}} {
			if res := postMCP(t, h, header); res.StatusCode != http.StatusForbidden {
				t.Errorf("POST with Origin %q (token %v): status %d, want 403", origin, header.Get("Authorization") != "", res.StatusCode)
			}
		}
		req, _ := http.NewRequest(http.MethodGet, h.MCPURL(), nil)
		req.Header.Set("Authorization", bearer)
		req.Header.Set("Origin", origin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("GET with Origin %q: status %d, want 403", origin, res.StatusCode)
		}
	}
	// opendx's own origin, and clients that send no Origin, are served.
	if res := postMCP(t, h, http.Header{"Authorization": {bearer}, "Origin": {h.URL}}); res.StatusCode != http.StatusOK {
		t.Errorf("POST from opendx's own origin: status %d", res.StatusCode)
	}
	if res := postMCP(t, h, http.Header{"Authorization": {bearer}}); res.StatusCode != http.StatusOK {
		t.Errorf("POST without Origin: status %d", res.StatusCode)
	}
}

func TestOAuthLoopbackRedirectsMayUseAnyPort(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	for _, tc := range []struct {
		registered, requested string
		allowed               bool
	}{
		{"http://127.0.0.1/callback", "http://127.0.0.1:53124/callback", true},
		{"http://127.0.0.1:3000/callback", "http://127.0.0.1:4000/callback", true},
		{"http://[::1]/callback", "http://[::1]:61000/callback", true},
		{"http://localhost:3000/callback", "http://localhost:49152/callback", true},
		{"http://127.0.0.1/callback", "http://127.0.0.1:53124/elsewhere", false},
		{"http://127.0.0.1/callback?a=1", "http://127.0.0.1:53124/callback?a=2", false},
		{"http://127.0.0.1/callback", "http://127.0.0.1:53124/callback#x", false},
		{"http://127.0.0.1/callback", "http://localhost:53124/callback", false},
		{"http://127.0.0.1/callback", "https://127.0.0.1:53124/callback", false},
		{"https://example.com/callback", "https://example.com:8443/callback", false},
	} {
		cfg := registerOAuthClient(t, h, "native", tc.registered)
		cfg.RedirectURL = tc.requested
		verifier := oauth2.GenerateVerifier()
		redirect, err := h.Client().Authorize(cfg.AuthCodeURL("s", oauth2.S256ChallengeOption(verifier)), who)
		if !tc.allowed {
			if err == nil {
				t.Errorf("registered %s, requested %s: went to %v", tc.registered, tc.requested, redirect)
			}
			continue
		}
		if err != nil || !strings.HasPrefix(redirect.String(), tc.requested+"?") || redirect.Query().Get("code") == "" {
			t.Errorf("registered %s, requested %s: went to %v (%v)", tc.registered, tc.requested, redirect, err)
			continue
		}
		if _, err := cfg.Exchange(context.Background(), redirect.Query().Get("code"), oauth2.VerifierOption(verifier)); err != nil {
			t.Errorf("registered %s, requested %s: exchange: %v", tc.registered, tc.requested, err)
		}
		// The code stays bound to the exact redirect URI it was issued for.
		other := *cfg
		other.RedirectURL = tc.registered
		redirect, err = h.Client().Authorize(cfg.AuthCodeURL("s", oauth2.S256ChallengeOption(verifier)), who)
		if err != nil {
			t.Fatalf("authorize again: %v", err)
		}
		if _, err := other.Exchange(context.Background(), redirect.Query().Get("code"), oauth2.VerifierOption(verifier)); err == nil {
			t.Errorf("registered %s: a code issued for %s was redeemed with another redirect URI", tc.registered, tc.requested)
		}
	}
}

func TestOAuthTokenRequestMayOmitTheRedirectURI(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	cfg := registerOAuthClient(t, h, "client", apptest.MCPRedirectURL)
	authorize := func() (string, string) {
		t.Helper()
		verifier := oauth2.GenerateVerifier()
		redirect, err := h.Client().Authorize(cfg.AuthCodeURL("s", oauth2.S256ChallengeOption(verifier)), who)
		if err != nil {
			t.Fatalf("authorize: %v", err)
		}
		return redirect.Query().Get("code"), verifier
	}
	// OAuth 2.1 clients leave redirect_uri out of the token request; PKCE
	// binds the code to them instead.
	omitted := *cfg
	omitted.RedirectURL = ""
	code, verifier := authorize()
	tok, err := omitted.Exchange(context.Background(), code, oauth2.VerifierOption(verifier))
	if err != nil || tok.AccessToken == "" {
		t.Fatalf("exchange without redirect_uri: %+v %v", tok, err)
	}
	if err := connectWithToken(h, tok.AccessToken); err != nil {
		t.Errorf("token from an exchange without redirect_uri refused: %v", err)
	}
	// A redirect_uri that is sent must still match.
	wrong := *cfg
	wrong.RedirectURL = "http://127.0.0.1/elsewhere"
	code, verifier = authorize()
	if _, err := wrong.Exchange(context.Background(), code, oauth2.VerifierOption(verifier)); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("exchange with a different redirect_uri: %v", err)
	}
	// Without redirect_uri, the code verifier is still required.
	code, _ = authorize()
	if _, err := omitted.Exchange(context.Background(), code, oauth2.VerifierOption(oauth2.GenerateVerifier())); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("exchange without redirect_uri and with the wrong verifier: %v", err)
	}
}

func TestOAuthCancelledSlackSignInReturnsAccessDenied(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	cfg := registerOAuthClient(t, h, "client", apptest.MCPRedirectURL)
	h.SlackOIDC.CancelSignIns()

	redirect, err := h.Client().Authorize(cfg.AuthCodeURL("s1", oauth2.S256ChallengeOption(oauth2.GenerateVerifier())), who)
	if err != nil || !strings.HasPrefix(redirect.String(), apptest.MCPRedirectURL+"?") ||
		redirect.Query().Get("error") != "access_denied" || redirect.Query().Get("state") != "s1" ||
		redirect.Query().Get("iss") != h.URL || redirect.Query().Get("code") != "" {
		t.Fatalf("cancelled sign-in went to %v (%v)", redirect, err)
	}
	if _, err := h.ConnectMCP(who); err == nil {
		t.Error("an MCP client connected although Slack sign-in was cancelled")
	}

	// Cancelling an ordinary web sign-in still shows a page.
	res := h.Client().SignInWithSlack(who)
	if res.Status != http.StatusForbidden || !strings.Contains(res.Body, "Sign-in cancelled") {
		t.Errorf("cancelled web sign-in: %d %s", res.Status, res.Body)
	}
}

func TestOAuthPendingGrantsEndAtDeactivation(t *testing.T) {
	h := apptest.New(t)
	who := activePerson(t, false)
	cfg := registerOAuthClient(t, h, "client", apptest.MCPRedirectURL)
	verifier := oauth2.GenerateVerifier()
	authorize := cfg.AuthCodeURL("pending", oauth2.S256ChallengeOption(verifier))
	page, _, err := h.Client().OpenAuthorization(authorize, slackIdentity(who))
	if err != nil || page == nil {
		t.Fatalf("open consent: %v", err)
	}
	redirect, err := h.Client().Authorize(authorize, slackIdentity(who))
	if err != nil || redirect.Query().Get("code") == "" {
		t.Fatalf("authorize: %v", err)
	}
	deactivateInSlack(t, h, who)
	h.Slack.SetPeople([]slack.Person{{ID: who.SlackUserID, Name: who.Name, Email: who.Email}})
	if res := admin(t, h).PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatal(res.Status)
	}
	refused, err := h.Client().AnswerConsent(page, "approve")
	if err != nil || refused.Query().Get("error") != "access_denied" {
		t.Fatalf("prior consent page still works: %v", err)
	}
	if _, err := cfg.Exchange(context.Background(), redirect.Query().Get("code"), oauth2.VerifierOption(verifier)); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("prior authorization code exchange: %v", err)
	}
}
