//go:build slackqa

package app_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"html/template"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
)

var profileSend = flag.Bool("profile-send", false, "use real Slack sign-in and send invitations and results to three sandbox accounts")

func TestProfileJourneyLocal(t *testing.T) {
	if !*hybridBrowser {
		t.Skip("requires -hybrid-browser")
	}
	runProfileJourney(t, false)
}

func TestProfileJourneyLive(t *testing.T) {
	if !*profileSend {
		t.Skip("requires -profile-send")
	}
	runProfileJourney(t, true)
}

func runProfileJourney(t *testing.T, live bool) {
	now := time.Now().UTC()
	monday := now.AddDate(0, 0, -(int(now.Weekday())+6)%7)
	clk := clock.NewFake(now)
	deps := app.Deps{Clock: clk, LogOutput: io.Discard}
	dir := t.TempDir()
	web := httptest.NewUnstartedServer(nil)
	workspaceURL := "https://qa-offline.slack.com/"
	home := dir
	var sim *slacksim.Server
	cfg := app.Config{DatabasePath: filepath.Join(dir, "opendx-qa.db"), SessionSecret: rand.Text() + rand.Text()}
	if live {
		if os.Getenv("CI") != "" {
			t.Fatal("live Slack is disabled in CI")
		}
		web.Listener.Close()
		ln, err := net.Listen("tcp4", "127.0.0.1:18443")
		if err != nil {
			t.Fatal(err)
		}
		web.Listener = ln
		defer ln.Close()
		workspaceURL = os.Getenv("OPENDX_SLACK_WORKSPACE_URL")
		home = os.Getenv("HOME")
		cfg.SlackTestWorkspace = os.Getenv("OPENDX_SLACK_TEST_WORKSPACE")
		cfg.SlackTestUsers = strings.Split(os.Getenv("OPENDX_SLACK_TEST_USERS"), ",")
		cfg.SlackClientID = os.Getenv("OPENDX_SLACK_CLIENT_ID")
		cfg.SlackClientSecret = os.Getenv("OPENDX_SLACK_CLIENT_SECRET")
		cfg.SlackBotToken = os.Getenv("SLACK_BOT_TOKEN")
		cfg.BootstrapAdminEmail = os.Getenv("OPENDX_BOOTSTRAP_ADMIN_EMAIL")
		if len(cfg.SlackTestUsers) != 3 || cfg.SlackTestWorkspace == "" ||
			cfg.SlackClientID == "" || cfg.SlackClientSecret == "" ||
			!strings.HasPrefix(cfg.SlackBotToken, "xoxb-") || cfg.BootstrapAdminEmail == "" ||
			home == "" || workspaceURL == "" {
			t.Fatal("missing sandbox configuration")
		}
	} else {
		defer web.Listener.Close()
		sim = slacksim.New(clk)
		if err := sim.Start("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		defer sim.Close()
		deps.SlackIssuer, deps.SlackAPIURL = sim.URL, sim.APIURL()
		cfg.SlackClientID, cfg.SlackClientSecret, cfg.SlackBotToken = sim.ClientID, sim.ClientSecret, sim.Token
		cfg.SlackTestWorkspace = slacksim.TeamID
		people := []slack.Person{}
		for i, id := range []string{"U01", "U02", "U03"} {
			p := slack.Person{ID: id, Name: fmt.Sprintf("OPENDX%d", i+1), Email: id + "@example.invalid"}
			people = append(people, p)
			cfg.SlackTestUsers = append(cfg.SlackTestUsers, id)
			sim.AddIdentity(slacksim.Identity{UserID: id, TeamID: slacksim.TeamID, Name: p.Name, Email: p.Email, EmailVerified: true})
		}
		cfg.BootstrapAdminEmail = people[0].Email
		sim.SetPeople(people)
	}
	cfg.BaseURL = "https://" + web.Listener.Addr().String()
	a, err := app.New(t.Context(), cfg, deps)
	if err != nil {
		t.Fatal("sandbox verification failed")
	}
	defer a.Close()
	client, ok := a.Slack().(*slack.SandboxClient)
	if !ok {
		t.Fatal("missing sandbox restrictions")
	}
	var inboxes []string
	for _, id := range cfg.SlackTestUsers {
		channel, err := client.OpenDM(t.Context(), id)
		if err != nil {
			t.Fatal("cannot open authorized DM")
		}
		inboxes = append(inboxes, "https://app.slack.com/client/"+cfg.SlackTestWorkspace+"/"+channel)
	}
	mux := http.NewServeMux()
	mux.Handle("/", a.Handler())
	if sim != nil {
		link := template.Must(template.New("dm").Parse(`<article>{{.Text}}<a target="_blank" href="{{.ButtonURL}}">{{.ButtonLabel}}</a></article>`))
		for i, id := range cfg.SlackTestUsers {
			inboxes[i] = cfg.BaseURL + "/inbox/" + id
			mux.HandleFunc("GET /inbox/"+id, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				for _, m := range sim.Messages() {
					if m.Recipient == id {
						link.Execute(w, m)
					}
				}
			})
		}
	}
	web.Config.Handler = mux
	web.TLS = profileTLS(t, now)
	web.StartTLS()
	defer web.Close()
	pin := sha256.Sum256(web.Certificate().RawSubjectPublicKeyInfo)
	input, _ := json.Marshal(map[string]any{
		"live": live, "workspace": workspaceURL, "base": cfg.BaseURL,
		"pin": base64.StdEncoding.EncodeToString(pin[:]),
		"ids": cfg.SlackTestUsers, "inboxes": inboxes, "date": monday.Format(time.DateOnly),
	})
	cmd := exec.CommandContext(t.Context(), "node", "../../e2e/qa/journey.cjs")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	browsers := os.Getenv("PLAYWRIGHT_BROWSERS_PATH")
	if browsers == "" {
		browsers = filepath.Join(cache, "ms-playwright")
	}
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "PLAYWRIGHT_BROWSERS_PATH=" + browsers}
	certPath := filepath.Join(dir, "server.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(cmd.Env, "NODE_EXTRA_CA_CERTS="+certPath)
	cmd.Stdin = strings.NewReader(string(input))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The runner signals once all three sign-ins and scheduling have succeeded.
	var signal [1]byte
	if _, err := io.ReadFull(out, signal[:]); err == nil && signal[0] == '!' {
		clk.Advance(time.Minute)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal("browser journey failed, check delivery before retrying")
	}
	a.WaitIdle()
	rec := httptest.NewRecorder()
	a.MetricsHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	for _, kind := range []string{"kickoff", "close"} {
		if !strings.Contains(rec.Body.String(), "opendx_notifications_sent_total{kind=\""+kind+"\"} 3\n") {
			t.Fatalf("expected three confirmed %s messages", kind)
		}
	}
}

// Use a one-run key. The standard httptest certificate has a publicly known private key.
func profileTLS(t *testing.T, now time.Time) *tls.Config {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}
