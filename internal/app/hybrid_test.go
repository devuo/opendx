//go:build slackqa

// This is an isolated QA integration check. Local identities do not authenticate
// with Slack. Live mode sends 2 plain-text messages to each of 3 approved IDs.
package app_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
)

var hybridBrowser = flag.Bool("hybrid-browser", false, "submit the three test Responses in one local Chromium context")
var hybridSend = flag.Bool("hybrid-send", false, "send six QA DMs to three confirmed sandbox members; simulated OIDC only")

// The application's own SandboxClient verifies auth.test, users.list, opened
// DM channels and receipts. Limit egress to the configured API. Replace the
// local button and fallback URL at the final network boundary. Fail closed on
// unexpected messages, duplicate attempts or a non-local identity endpoint.
type hybridWire struct {
	api, issuer, base string
	transport         *http.Transport
	mu                sync.Mutex
	attempted         map[string]bool
}

func (w *hybridWire) RoundTrip(r *http.Request) (*http.Response, error) {
	target := r.URL.Scheme + "://" + r.URL.Host + r.URL.Path
	if strings.HasPrefix(target, w.issuer+"/") {
		return w.transport.RoundTrip(r)
	}
	switch target {
	case w.api + "/auth.test", w.api + "/users.list", w.api + "/conversations.open":
		return w.transport.RoundTrip(r)
	case w.api + "/chat.postMessage":
	default:
		return nil, errors.New("unexpected network destination")
	}
	var msg struct{ Channel, Text string }
	defer r.Body.Close()
	if json.NewDecoder(r.Body).Decode(&msg) != nil || !strings.HasPrefix(msg.Text, "[OpenDX QA] ") || !strings.HasPrefix(msg.Channel, "D") {
		return nil, errors.New("unexpected QA payload")
	}
	var kind, text string
	switch {
	case strings.Contains(msg.Text, "<"+w.base+"/survey/1|"):
		kind, text = "invite", "[OpenDX QA] Test survey invitation. Automated exercise only. No action needed."
	case strings.Contains(msg.Text, "<"+w.base+"/results/1|"):
		kind, text = "results", "[OpenDX QA] Test survey results published. Automated exercise only. No action needed."
	default:
		return nil, errors.New("unexpected QA link")
	}
	w.mu.Lock()
	key := kind + ":" + msg.Channel
	if w.attempted[key] || (kind == "results" && !w.attempted["invite:"+msg.Channel]) || len(w.attempted) >= 6 {
		w.mu.Unlock()
		return nil, errors.New("refused duplicate or unmatched QA DM")
	}
	w.attempted[key] = true
	w.mu.Unlock()
	data, _ := json.Marshal(map[string]string{"channel": msg.Channel, "text": text})
	req := r.Clone(r.Context())
	req.Body = io.NopCloser(bytes.NewReader(data))
	req.GetBody = nil
	req.ContentLength = int64(len(data))
	return w.transport.RoundTrip(req)
}

func TestHybridSandboxLocal(t *testing.T) {
	f := slacksim.New(clock.Real{})
	if err := f.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ids := []string{"U01", "U02", "U03"}
	f.SetPeople([]slack.Person{{ID: "U01", Name: "QA 1", Email: "a@example.invalid"}, {ID: "U02", Name: "QA 2", Email: "b@example.invalid"}, {ID: "U03", Name: "QA 3", Email: "c@example.invalid"}, {ID: "U04", Name: "Outside"}})
	// Exercise scheduling from a weekend regardless of the day CI runs.
	now := time.Now().UTC()
	saturday := now.AddDate(0, 0, int(time.Saturday-now.Weekday()))
	runHybrid(t, f.APIURL(), slacksim.TeamID, ids, f.Token, saturday)
	messages := f.Messages()
	if len(messages) != 6 {
		t.Fatal("expected 6 local DMs")
	}
	for _, m := range messages {
		if !slices.Contains(ids, m.Recipient) || m.ButtonURL != "" || strings.Contains(m.Text, "http") || !strings.HasPrefix(m.Text, "[OpenDX QA] Test survey") {
			t.Fatal("unexpected recipient, link or content")
		}
	}
}

func TestHybridSandboxLive(t *testing.T) {
	if !*hybridSend {
		t.Skip("requires explicit authorization and -hybrid-send")
	}
	workspace := os.Getenv("OPENDX_SLACK_TEST_WORKSPACE")
	ids := strings.Split(os.Getenv("OPENDX_SLACK_TEST_USERS"), ",")
	token := os.Getenv("SLACK_BOT_TOKEN")
	if len(ids) != 3 || workspace == "" || !strings.HasPrefix(token, "xoxb-") {
		t.Fatal("expected workspace, 3 authorized member IDs and sandbox bot token")
	}
	runHybrid(t, slack.DefaultAPIURL, workspace, ids, token, time.Now().UTC())
}

func runHybrid(t *testing.T, api, workspace string, ids []string, token string, start time.Time) {
	t.Helper()
	// Keep cookie expiry ahead of wall time and always schedule a future Monday.
	daysUntilMonday := 7 - (int(start.Weekday())+6)%7
	sendDate := start.AddDate(0, 0, daysUntilMonday).Truncate(24 * time.Hour)
	clk := clock.NewFake(start)
	oidc := slacksim.New(clk)
	if err := oidc.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer oidc.Close()
	var handler http.Handler
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer web.Close()
	base := "https://" + web.Listener.Addr().String()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	wire := &hybridWire{api: api, issuer: oidc.URL, base: base, transport: transport, attempted: map[string]bool{}}
	original := http.DefaultTransport
	http.DefaultTransport = wire
	defer func() { http.DefaultTransport = original }()
	profile := func(i int) slacksim.Identity {
		return slacksim.Identity{UserID: ids[i], TeamID: workspace, Name: fmt.Sprintf("QA %d", i+1), Email: fmt.Sprintf("qa%d@example.invalid", i+1), EmailVerified: true}
	}
	cfg := app.Config{BaseURL: base, DatabasePath: filepath.Join(t.TempDir(), "opendx-qa.db"), SessionSecret: rand.Text() + rand.Text(), SlackBotToken: token, SlackTestWorkspace: workspace, SlackTestUsers: ids, SlackClientID: oidc.ClientID, SlackClientSecret: oidc.ClientSecret, BootstrapAdminEmail: profile(0).Email}
	a, err := app.New(t.Context(), cfg, app.Deps{Clock: clk, SlackIssuer: oidc.URL, SlackAPIURL: api, LogOutput: io.Discard})
	if err != nil {
		t.Fatal("sandbox startup or verification failed")
	}
	defer a.Close()
	if _, ok := a.Slack().(*slack.SandboxClient); !ok {
		t.Fatal("missing sandbox restrictions")
	}
	handler = qaPicker(a.Handler(), base, ids)
	web.StartTLS()
	outside := "UOUTSIDE"
	for slices.Contains(ids, outside) {
		outside += "X"
	}
	if _, err := a.Slack().OpenDM(t.Context(), outside); err == nil {
		t.Fatal("unlisted DM permitted")
	}
	request := func(c *http.Client, target string, form url.Values, status ...int) *apptest.Response {
		t.Helper()
		if !strings.HasPrefix(target, base+"/") && !strings.HasPrefix(target, oidc.URL+"/") {
			t.Fatal("non-local browser request")
		}
		var res *http.Response
		var err error
		if form == nil {
			res, err = c.Get(target)
		} else {
			res, err = c.PostForm(target, form)
		}
		if err != nil {
			t.Fatal("local HTTP request failed")
		}
		defer res.Body.Close()
		buf, err := io.ReadAll(res.Body)
		if err != nil || !slices.Contains(status, res.StatusCode) {
			t.Fatalf("HTTP %d, expected %v", res.StatusCode, status)
		}
		return &apptest.Response{Status: res.StatusCode, Header: res.Header, Body: string(buf)}
	}
	login := func(id slacksim.Identity, status int) *http.Client {
		t.Helper()
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar, Transport: web.Client().Transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		issuer, _ := url.Parse(oidc.URL)
		oidc.AddIdentity(id)
		jar.SetCookies(issuer, []*http.Cookie{slacksim.SignInCookie(id.UserID)})
		start := request(c, base+"/auth/slack", nil, 302, 303)
		authorize := request(c, start.Header.Get("Location"), nil, 302)
		request(c, authorize.Header.Get("Location"), nil, status)
		return c
	}
	wrong := profile(0)
	wrong.TeamID = workspace + "OTHER"
	login(wrong, 403)
	wrong = profile(0)
	wrong.UserID = outside
	login(wrong, 403)
	admin := login(profile(0), 303)
	request(admin, base+"/admin/people/sync", url.Values{}, 303)
	directory := request(admin, base+"/admin/people", nil, 200)
	if strings.Contains(directory.Body, outside) {
		t.Fatal("unlisted identity in directory")
	}
	team := request(admin, base+"/admin/teams", url.Values{"name": {"QA rehearsal"}}, 303)
	id := teamID(t, team.Header.Get("Location"))
	for _, uid := range ids {
		if !strings.Contains(directory.Body, uid) {
			t.Fatal("roster missing from sync")
		}
		request(admin, base+"/admin/people/"+uid+"/team", url.Values{"team_id": {id}}, 303)
	}
	clients := []*http.Client{admin, login(profile(1), 303), login(profile(2), 303)}
	t.Log("denials, restricted sync, assignment and three simulated OIDC sessions verified")
	request(admin, base+snapshotSettings+"/drivers", url.Values{"driver": {"documentation", "focus_time"}}, 303)
	request(admin, base+snapshotSettings+"/schedule", url.Values{"send_date": {sendDate.Format(time.DateOnly)}, "weeks": {"1"}}, 303)
	clk.Set(sendDate)
	metrics := a.MetricsHandler()
	wait := func(kind string) {
		t.Helper()
		deadline := time.Now().Add(90 * time.Second)
		for {
			rec := httptest.NewRecorder()
			metrics.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
			if strings.Contains(rec.Body.String(), "opendx_notifications_sent_total{kind=\""+kind+"\"} 3\n") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing 3 confirmed %s receipts; check delivery before any rerun", kind)
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Logf("3 confirmed %s receipts", kind)
	}
	wait("kickoff")
	if !strings.Contains(request(admin, base+"/", nil, 200).Body, "3 confirmed") {
		t.Fatal("missing invitation confirmations")
	}
	if *hybridBrowser {
		// Trust only the temporary test server certificate in Chromium.
		key := sha256.Sum256(web.Certificate().RawSubjectPublicKeyInfo)
		cmd := exec.CommandContext(t.Context(), "node", "../../e2e/qa/runner.cjs", base, oidc.URL, base64.StdEncoding.EncodeToString(key[:]))
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
		// Resolve Playwright's browser cache before switching to a disposable HOME.
		cache := os.Getenv("PLAYWRIGHT_BROWSERS_PATH")
		if cache == "" {
			root, err := os.UserCacheDir()
			if err != nil {
				t.Fatal("cannot locate Playwright cache")
			}
			cache = filepath.Join(root, "ms-playwright")
		}
		cmd.Env = append(cmd.Env, "PLAYWRIGHT_BROWSERS_PATH="+cache)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("QA browser: %v", err)
		}
	} else {
		for i, c := range clients {
			page := func() *apptest.Response { return request(c, base+"/survey/1", nil, 200) }
			submit := func(p *apptest.Response, answers url.Values) {
				if !strings.Contains(p.Body, `action="/survey/`) {
					t.Fatal("missing survey step")
				}
				request(c, base+surveyFormAction(t, p), answers, 303)
			}
			docs := "5"
			if i == 2 {
				docs = "0"
			}
			submit(page(), url.Values{"driver:documentation": {docs}, "driver:focus_time": {"5"}})
			submit(page(), oneVote("focus_time", "Synthetic test only", "global"))
			p := page()
			allocations := url.Values{}
			for _, key := range surveyAllocationKeys(p.Body) {
				allocations.Set("not_applicable:"+key, "1")
			}
			if len(allocations) > 0 {
				submit(p, allocations)
			}
			submit(page(), outcomeAnswers())
			if last := page(); strings.Contains(last.Body, "Last few questions") {
				submit(last, firstWorkflowAnswers(last.Body))
			}
			if i < 2 {
				request(admin, base+"/results/1", nil, 404)
			}
		}
	}
	wait("close")
	if !strings.Contains(request(admin, base+snapshotSettings, nil, 200).Body, "Closed Snapshot") {
		t.Fatal("snapshot still open")
	}
	for _, c := range clients {
		rows := webTableRows(request(c, base+"/results/1", nil, 200).Body)
		docs, focus := rows["Documentation"], rows["Focus time"]
		if len(docs) < 2 || len(focus) < 2 || docs[0] != "Hidden" || docs[1] != "Hidden" || focus[0] != "100.0%" || focus[1] != "3" {
			t.Fatal("threshold at two versus three applicable ratings failed")
		}
	}
	wire.mu.Lock()
	defer wire.mu.Unlock()
	if len(wire.attempted) != 6 {
		t.Fatal("unexpected distinct DM count")
	}
	t.Log("three synthetic responses, auto-close, publication and threshold verified")
}
