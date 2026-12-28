// Package sim is the local release simulator. It runs the real opendx app
// against a disposable fixture database, a fake clock that only moves when
// told to, and a loopback fake Slack (internal/slacksim) that answers both
// Sign in with Slack and the Web API. A console lets a person, or a
// Playwright journey, reset fixtures, step through Snapshot milestones,
// restart opendx, inject Slack rate limits, and open the links opendx delivered
// in a real browser.
//
// The scenario (fixture, clock and database) lives in a directory, so both
// restarting opendx from the console and restarting the simulator process
// carry on where they left off.
package sim

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/slacksim"
	"github.com/devuo/opendx/internal/survey"
)

// Config says where the simulator keeps its scenario and listens.
type Config struct {
	// Dir holds the scenario: the SQLite database and state.json.
	Dir string
	// Addr is opendx's web address, such as "localhost:8080".
	Addr string
	// ConsoleAddr is the simulator console's address.
	ConsoleAddr string
	// SlackAddr is the fake Slack's address.
	SlackAddr string
	// Fixture is the fixture to reset to when Dir is empty or Reset is set.
	// Defaults to the first of Fixtures.
	Fixture string
	// Reset throws away whatever scenario (or database) Dir holds and
	// starts Fixture. Without it, Start only resumes a scenario it saved
	// itself, and refuses a directory holding anything else.
	Reset bool
	// LogOutput receives opendx's JSON logs. Defaults to stdout.
	LogOutput io.Writer
}

// Request is a captured Slack Web API request.
type Request = slacksim.Request

// Message is a Slack DM the fake accepted.
type Message = slacksim.Message

// Milestone is a point in the Snapshot lifecycle the clock can jump to.
type Milestone struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// Milestone names.
const (
	MilestoneSendDate = "Send date"
	// MilestoneDelivery is the next time, in UTC, the Notification planner
	// may deliver: for a Draft, the Monday a week before its send date; for
	// an Open Snapshot, the next weekday after kickoff day.
	MilestoneDelivery       = "Next delivery time"
	MilestoneDeadlinePassed = "Deadline passed"
)

// State is what the console shows, also served as JSON at /api/state.
type State struct {
	Fixture string    `json:"fixture"`
	Now     time.Time `json:"now"`
	// Snapshot is the state of the current Snapshot: Open, Draft, or else
	// the state of the most recent one.
	Snapshot   string      `json:"snapshot"`
	Milestones []Milestone `json:"milestones"`
	// RateLimited is how many upcoming chat.postMessage requests will get
	// a 429.
	RateLimited int       `json:"rate_limited"`
	Messages    []Message `json:"messages"`
	Requests    []Request `json:"requests"`
}

// saved is the part of the scenario kept in state.json.
type saved struct {
	Fixture       string    `json:"fixture"`
	Now           time.Time `json:"now"`
	SessionSecret string    `json:"session_secret"`
}

// Sim is a running simulator.
type Sim struct {
	// URL is opendx's web URL, ConsoleURL the console's and SlackURL the fake
	// Slack's.
	URL, ConsoleURL, SlackURL string

	cfg     Config
	clock   *clock.Fake
	slack   *slacksim.Server
	handler atomic.Pointer[http.Handler]
	servers []*http.Server
	passes  chan time.Time

	mu    sync.Mutex // serializes scenario changes
	app   *app.App
	state saved
}

// Start starts the fake Slack, opendx and the console. It resumes the
// scenario in cfg.Dir, or starts cfg.Fixture if the directory has neither a
// database nor saved state. It never deletes a database it can't resume
// unless cfg.Reset is set.
func Start(cfg Config) (*Sim, error) {
	if cfg.LogOutput == nil {
		cfg.LogOutput = os.Stdout
	}
	if cfg.Fixture == "" {
		cfg.Fixture = Fixtures[0].Name
	}
	if _, ok := fixture(cfg.Fixture); !ok {
		return nil, fmt.Errorf("unknown fixture %q", cfg.Fixture)
	}
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, err
	}
	s := &Sim{cfg: cfg, clock: clock.NewFake(StartTime), passes: make(chan time.Time, 64)}
	s.slack = slacksim.New(s.clock)
	s.slack.SetPeople(workspace())
	if err := s.slack.Start(cfg.SlackAddr); err != nil {
		return nil, fmt.Errorf("start fake Slack: %w", err)
	}
	s.SlackURL = s.slack.URL

	web, err := s.listen(cfg.Addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := s.handler.Load()
		if h == nil {
			http.Error(w, "OpenDX is restarting", http.StatusServiceUnavailable)
			return
		}
		(*h).ServeHTTP(w, r)
	}))
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	s.URL = web
	if s.ConsoleURL, err = s.listen(cfg.ConsoleAddr, s.consoleHandler()); err != nil {
		_ = s.Close()
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, resumable := s.loadState()
	switch {
	case cfg.Reset || s.empty():
		err = s.resetLocked(cfg.Fixture)
	case resumable:
		s.state = st
		s.clock.Set(st.Now)
		err = s.startApp(false)
	default:
		err = fmt.Errorf("%s holds a database or state.json that isn't a scenario the simulator can resume; "+
			"pass -reset to throw it away, or choose another directory", cfg.Dir)
	}
	if err != nil {
		_ = s.closeLocked()
		return nil, err
	}
	return s, nil
}

func (s *Sim) listen(addr string, h http.Handler) (string, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	s.servers = append(s.servers, srv)
	go func() { _ = srv.Serve(l) }()
	return publicURL(addr, l.Addr()), nil
}

// publicURL is the URL a browser should use for a listener: the configured
// host name (so cookies set on "localhost" come back to "localhost"), with
// the port the listener actually got.
func publicURL(addr string, bound net.Addr) string {
	host, _, _ := net.SplitHostPort(addr)
	_, port, _ := net.SplitHostPort(bound.String())
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// Close stops opendx, the console and the fake Slack. The scenario stays in
// the directory.
func (s *Sim) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeLocked()
}

func (s *Sim) closeLocked() error {
	var errs []error
	for _, srv := range s.servers {
		errs = append(errs, srv.Close())
	}
	s.servers = nil
	errs = append(errs, s.stopApp(), s.slack.Close())
	return errors.Join(errs...)
}

func (s *Sim) databasePath() string { return filepath.Join(s.cfg.Dir, "opendx.db") }
func (s *Sim) statePath() string    { return filepath.Join(s.cfg.Dir, "state.json") }

// empty reports whether the directory holds neither a database nor saved
// state, so starting a fixture in it can't destroy anything.
func (s *Sim) empty() bool {
	for _, path := range []string{s.databasePath(), s.databasePath() + "-wal", s.statePath()} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func (s *Sim) loadState() (saved, bool) {
	b, err := os.ReadFile(s.statePath())
	if err != nil {
		return saved{}, false
	}
	var st saved
	if json.Unmarshal(b, &st) != nil || st.Now.IsZero() || len(st.SessionSecret) < 32 {
		return saved{}, false
	}
	if _, ok := fixture(st.Fixture); !ok {
		return saved{}, false
	}
	if _, err := os.Stat(s.databasePath()); err != nil {
		return saved{}, false
	}
	return st, true
}

func (s *Sim) saveState() error {
	s.state.Now = s.clock.Now()
	b, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

// startApp builds opendx on the scenario's database and waits for the
// scheduler's first pass, so nothing is half-processed when it returns.
func (s *Sim) startApp(seed bool) error {
	cfg := app.Config{
		SlackBotToken:       s.slack.Token,
		BootstrapAdminEmail: AdminEmail,
		DatabasePath:        s.databasePath(),
		SessionSecret:       s.state.SessionSecret,
		BaseURL:             s.URL,
		SlackClientID:       s.slack.ClientID,
		SlackClientSecret:   s.slack.ClientSecret,
	}
	s.drainPasses()
	ctx := context.Background()
	if seed {
		if err := app.SeedDatabase(ctx, cfg.DatabasePath, false, s.clock.Now()); err != nil {
			return fmt.Errorf("seed: %w", err)
		}
	}
	a, err := app.New(ctx, cfg, app.Deps{
		Clock: s.clock, LogOutput: s.cfg.LogOutput,
		SlackIssuer: s.slack.URL, SlackAPIURL: s.slack.APIURL(),
		SchedulerPass: func(at time.Time) {
			select {
			case s.passes <- at:
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	s.app = a
	if err := s.waitForPass(s.clock.Now()); err != nil {
		return err
	}
	h := a.Handler()
	s.handler.Store(&h)
	return nil
}

func (s *Sim) stopApp() error {
	s.handler.Store(nil)
	if s.app == nil {
		return nil
	}
	// Let any queued close delivery finish before canceling Slack requests.
	s.app.WaitIdle()
	err := s.app.Close()
	s.app = nil
	return err
}

func (s *Sim) drainPasses() {
	for {
		select {
		case <-s.passes:
		default:
			return
		}
	}
}

// waitForPass waits until the scheduler finishes a pass for at or later.
func (s *Sim) waitForPass(at time.Time) error {
	timeout := time.After(30 * time.Second)
	for {
		select {
		case done := <-s.passes:
			if !done.Before(at) {
				return nil
			}
		case <-timeout:
			return fmt.Errorf("opendx's scheduler didn't finish a pass for %s", at.Format(time.RFC3339))
		}
	}
}

// Reset throws the scenario away and starts the named fixture.
func (s *Sim) Reset(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resetLocked(name)
}

func (s *Sim) resetLocked(name string) error {
	f, ok := fixture(name)
	if !ok {
		return badInput(fmt.Sprintf("unknown fixture %q", name))
	}
	if err := s.stopApp(); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(s.databasePath() + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.slack.ClearCaptures()
	s.slack.SetPeople(workspace())
	s.clock.Set(StartTime)
	s.state = saved{Fixture: f.Name, SessionSecret: rand.Text() + rand.Text()}
	if err := s.startApp(true); err != nil {
		return err
	}
	// A reset starts with the fixture's traffic, excluding startup checks
	// (bot identity and directory refresh) from the previous step.
	s.slack.ClearCaptures()
	if err := f.setup(context.Background(), s, s.app); err != nil {
		return fmt.Errorf("fixture %s: %w", f.Name, err)
	}
	return s.saveState()
}

// Advance moves the clock forward to t, rounded down to the minute, and
// waits for opendx's scheduler to process it.
func (s *Sim) Advance(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.advanceLocked(t)
}

// AdvanceBy moves the clock forward by d.
func (s *Sim) AdvanceBy(d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.advanceLocked(s.clock.Now().Add(d))
}

func (s *Sim) advanceLocked(t time.Time) error {
	t = t.UTC().Truncate(time.Minute)
	now := s.clock.Now()
	if !t.After(now) {
		return badInput(fmt.Sprintf("the clock only moves forward: %s is not after %s", t.Format(time.RFC3339), now.Format(time.RFC3339)))
	}
	// Let a delivery opendx was woken for (such as results DMs after a close)
	// finish at the current time before the clock moves.
	s.app.WaitIdle()
	s.drainPasses()
	s.clock.Set(t)
	if err := s.waitForPass(t); err != nil {
		return err
	}
	return s.saveState()
}

// Restart drains queued close deliveries, then starts opendx again on the
// same database and clock.
func (s *Sim) Restart() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.stopApp(); err != nil {
		return err
	}
	if err := s.startApp(false); err != nil {
		return err
	}
	return s.saveState()
}

// RateLimit makes the fake Slack answer the next n chat.postMessage
// requests with HTTP 429.
func (s *Sim) RateLimit(n int) { s.slack.RateLimit(n) }

// State reports the scenario.
func (s *Sim) State(ctx context.Context) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{
		Fixture: s.state.Fixture, Now: s.clock.Now(), RateLimited: s.slack.RateLimited(),
		Messages: s.slack.Messages(), Requests: s.slack.Requests(),
	}
	if s.app == nil {
		return st, nil
	}
	client := s.app.Ent()
	snapshots, err := client.Snapshot.Query().Order(ent.Desc(snapshot.FieldSendDate), ent.Desc(snapshot.FieldID)).All(ctx)
	if err != nil {
		return st, err
	}
	reminders, err := survey.NewService(client).ReminderSettings(ctx)
	if err != nil {
		return st, err
	}
	st.Snapshot, st.Milestones = milestones(snapshots, reminders.DeliveryTime, st.Now)
	return st, nil
}

// milestones lists the upcoming points in the current Snapshot's lifecycle.
func milestones(snapshots []*ent.Snapshot, deliveryTime string, now time.Time) (string, []Milestone) {
	var current *ent.Snapshot
	for _, want := range []snapshot.State{snapshot.StateOpen, snapshot.StateDraft} {
		for _, row := range snapshots {
			if current == nil && row.State == want {
				current = row
			}
		}
	}
	if current == nil {
		if len(snapshots) == 0 {
			return "", nil
		}
		return string(snapshots[0].State), nil
	}
	var out []Milestone
	add := func(name string, at time.Time) {
		if at.After(now) {
			out = append(out, Milestone{Name: name, At: at})
		}
	}
	sendDate := current.SendDate.UTC()
	if current.State == snapshot.StateDraft {
		add(MilestoneSendDate, sendDate)
	}
	// The Admin can close once the Friday deadline has passed.
	add(MilestoneDeadlinePassed, survey.SnapshotDeadline(sendDate, current.Weeks).AddDate(0, 0, 1))
	if at, err := time.Parse("15:04", deliveryTime); err == nil {
		offset := time.Duration(at.Hour())*time.Hour + time.Duration(at.Minute())*time.Minute
		if current.State == snapshot.StateDraft {
			// A Draft's only scheduled Notifications (the Admin's 7-day notice
			// and the optional pre-Snapshot Team lead message) go out on the
			// Monday a week before the send date.
			add(MilestoneDelivery, sendDate.AddDate(0, 0, -7).Add(offset))
		} else {
			day := now.UTC().Truncate(24 * time.Hour)
			if !day.After(sendDate) {
				day = sendDate.AddDate(0, 0, 1)
			}
			next := day.Add(offset)
			// The Notification planner never delivers on a Saturday or Sunday.
			for !next.After(now) || next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
				next = next.AddDate(0, 0, 1)
			}
			add(MilestoneDelivery, next)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return string(current.State), out
}
