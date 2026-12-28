// Package app wires opendx together: config, database, web server and metrics.
// The binary and the test harness both build the app through New.
package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/people"
	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web"
)

// Deps are the things the app needs from outside that tests replace.
type Deps struct {
	// Clock is the time source for domain code. Defaults to the wall clock.
	Clock clock.Clock
	// LogOutput receives JSON log lines. Defaults to stdout.
	LogOutput io.Writer
	// SlackIssuer is the OpenID Connect issuer for Sign in with Slack.
	// Defaults to https://slack.com.
	SlackIssuer string
	// SlackAPIURL is the base URL of the Slack Web API, used when
	// SLACK_BOT_TOKEN is set. Defaults to https://slack.com/api.
	SlackAPIURL string
	// SchedulerPass, if set, is called each time the scheduler finishes a
	// minute tick (People sync when due, the Snapshot lifecycle and
	// Notifications) and after its first pass at startup, with the time the
	// pass ran for. The local simulator uses it to step time deterministically.
	SchedulerPass func(at time.Time)
}

// App is a running opendx instance.
type App struct {
	cfg       Config
	clock     clock.Clock
	log       *slog.Logger
	ent       *ent.Client
	db        *sql.DB
	handler   http.Handler
	metrics   http.Handler
	workspace slack.Client
	stopSync  context.CancelFunc
	syncDone  chan struct{}
	people    *people.Service
	wakes     pending
}

// pending counts queued and running out-of-tick Notification deliveries.
type pending struct {
	mu   sync.Mutex
	cond *sync.Cond
	n    int
}

func (p *pending) lock() {
	p.mu.Lock()
	if p.cond == nil {
		p.cond = sync.NewCond(&p.mu)
	}
}

func (p *pending) add() {
	p.lock()
	defer p.mu.Unlock()
	p.n++
}

func (p *pending) done() {
	p.lock()
	defer p.mu.Unlock()
	p.n--
	p.cond.Broadcast()
}

func (p *pending) wait() {
	p.lock()
	defer p.mu.Unlock()
	for p.n > 0 {
		p.cond.Wait()
	}
}

// New opens the database, runs migrations and builds the HTTP handlers. It
// refuses a config that isn't safe to run.
func New(ctx context.Context, cfg Config, deps Deps) (*App, error) {
	// Tests and the local simulator inject both Slack endpoints and supply their own listeners.
	simulated := cfg.Addr == "" && deps.SlackIssuer != "" && deps.SlackAPIURL != "" && deps.SlackAPIURL != slack.DefaultAPIURL
	if err := cfg.validate(simulated); err != nil {
		return nil, err
	}
	if deps.Clock == nil {
		deps.Clock = clock.Real{}
	}
	if deps.LogOutput == nil {
		deps.LogOutput = os.Stdout
	}
	if deps.SlackIssuer == "" {
		deps.SlackIssuer = "https://slack.com"
	}
	if deps.SlackAPIURL == "" {
		deps.SlackAPIURL = slack.DefaultAPIURL
	}
	if deps.SchedulerPass == nil {
		deps.SchedulerPass = func(time.Time) {}
	}
	log := slog.New(slog.NewJSONHandler(deps.LogOutput, nil))

	secret := []byte(cfg.SessionSecret)
	if len(secret) == 0 {
		log.Warn("OPENDX_SESSION_SECRET is not set; using a random secret, so sessions end when OpenDX restarts")
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	slackMetrics := slack.NewMetrics(reg)
	workspaceID := cfg.SlackTestWorkspace
	var workspace slack.Client
	var outbox *slack.Memory
	if cfg.SlackBotToken == "" {
		outbox = slack.NewMemory(slackMetrics)
		workspace = outbox
	} else if cfg.SlackTestWorkspace != "" {
		var err error
		workspace, err = slack.NewWebAPIWithClock(deps.SlackAPIURL, cfg.SlackBotToken, slackMetrics, deps.Clock).Sandbox(ctx, cfg.SlackTestWorkspace, cfg.SlackTestUsers)
		if err != nil {
			return nil, err
		}
		log.Info("Slack test roster verified", "count", len(cfg.SlackTestUsers))
	} else {
		api := slack.NewWebAPIWithClock(deps.SlackAPIURL, cfg.SlackBotToken, slackMetrics, deps.Clock)
		id, err := api.BotWorkspace(ctx)
		if err != nil {
			return nil, err
		}
		workspaceID = id
		workspace = api
	}

	var binding string
	if cfg.SlackTestWorkspace != "" {
		ids := slices.Clone(cfg.SlackTestUsers)
		slices.Sort(ids)
		binding = cfg.SlackTestWorkspace + ":" + strings.Join(ids, ",")
		// Isolate login cookies and MCP grants even if a secret is reused.
		key := hmac.New(sha256.New, secret)
		key.Write([]byte("opendx-qa:" + binding))
		secret = key.Sum(nil)
	} else if workspaceID != "" {
		// Scope signed login and authorization data to this Slack installation.
		key := hmac.New(sha256.New, secret)
		key.Write([]byte("opendx-workspace:" + workspaceID))
		secret = key.Sum(nil)
	}
	client, sqldb, err := db.OpenBound(ctx, cfg.DatabasePath, workspaceID, binding)
	if err != nil {
		return nil, err
	}
	log.Info("database ready", "path", cfg.DatabasePath)

	surveys := survey.NewService(client)
	if err := surveys.LoadDefaultLibrary(ctx); err != nil {
		_ = client.Close()
		_ = sqldb.Close()
		return nil, err
	}

	if err := expireOldKickoffs(ctx, client); err != nil {
		_ = client.Close()
		_ = sqldb.Close()
		return nil, err
	}

	sent := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "opendx_notifications_sent_total", Help: "Notifications successfully posted to Slack.",
	}, []string{"kind"})
	for _, kind := range []string{"kickoff", "close", "reminder"} {
		sent.WithLabelValues(kind)
	}
	schedulerLag := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "opendx_scheduler_lag_seconds", Help: "Seconds between a scheduled minute tick and the start of its processing.",
	})
	// Tick lag stops changing if a pass gets stuck. Compute age on scrape
	// independently of the scheduler, including during its startup pass.
	var lastPass atomic.Int64
	lastPass.Store(deps.Clock.Now().Unix())
	passAge := prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "opendx_scheduler_pass_age_seconds",
		Help: "Seconds since the last completed scheduler pass, or startup before that.",
	}, func() float64 {
		return float64(max(0, deps.Clock.Now().Unix()-lastPass.Load()))
	})
	reg.MustRegister(sent, schedulerLag, passAge)
	finishPass := func(at time.Time) {
		lastPass.Store(deps.Clock.Now().Unix())
		deps.SchedulerPass(at)
	}

	syncer := people.NewSyncer(client, workspace, deps.Clock, cfg.BootstrapAdminEmail)
	a := &App{cfg: cfg, clock: deps.Clock, log: log, ent: client, db: sqldb, workspace: workspace, syncDone: make(chan struct{})}
	syncCtx, stop := context.WithCancel(ctx)
	a.stopSync = stop
	snapshotTicker := deps.Clock.NewTicker(time.Minute)
	deliveryWake := make(chan struct{}, 1)
	runSnapshotLifecycle := func() {
		if err := surveys.OpenDueSnapshot(syncCtx, deps.Clock.Now()); err != nil && syncCtx.Err() == nil {
			log.ErrorContext(syncCtx, "opening due Snapshot failed", "error", err)
		}
	}
	pilot := newPilotMetrics(reg)
	deliverNotifications := func() {
		if err := deliverLifecycleNotifications(syncCtx, client, surveys, workspace, cfg.BaseURL, deps.Clock, sent, log); err != nil && syncCtx.Err() == nil {
			log.ErrorContext(syncCtx, "lifecycle Notification delivery failed", "error", err)
		}
		if err := pilot.refresh(syncCtx, sqldb, surveys); err != nil && syncCtx.Err() == nil {
			log.ErrorContext(syncCtx, "refreshing pilot metrics failed", "error", err)
		}
	}
	runScheduledNotifications := func() {
		if err := deliverScheduledNotifications(syncCtx, client, surveys, workspace, cfg.BaseURL, deps.Clock, sent, log); err != nil && syncCtx.Err() == nil {
			log.ErrorContext(syncCtx, "scheduled Notification delivery failed", "error", err)
		}
	}
	// A persisted directory may be stale after downtime. Every bot-backed
	// startup must refresh it before freezing a population. A failed sync
	// leaves the refresh due so the next minute tick retries.
	var lastSync atomic.Pointer[time.Time]
	reg.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "opendx_directory_sync_age_seconds",
		Help: "Seconds since the last successful scheduled Slack directory sync, +Inf before first success, zero in offline mode.",
	}, func() float64 {
		if outbox != nil {
			return 0
		}
		at := lastSync.Load()
		if at == nil {
			return math.Inf(1)
		}
		return max(0, deps.Clock.Now().Sub(*at).Seconds())
	}))
	var nextSync time.Time
	if outbox != nil {
		// Dev login uses seeded People and has no external directory.
		nextSync = deps.Clock.Now().Add(time.Hour)
	}
	directoryReady := func() bool {
		if deps.Clock.Now().Before(nextSync) {
			return true
		}
		if err := syncer.Sync(syncCtx); err != nil {
			if syncCtx.Err() == nil {
				log.ErrorContext(syncCtx, "People sync failed, deferring Snapshot opening", "error", err)
			}
			return false
		}
		at := deps.Clock.Now()
		lastSync.Store(&at)
		nextSync = at.Add(time.Hour)
		return true
	}
	runPass := func(tick time.Time) {
		if directoryReady() {
			runSnapshotLifecycle()
		}
		deliverNotifications()
		runScheduledNotifications()
		finishPass(tick)
	}
	go func() {
		defer close(a.syncDone)
		defer snapshotTicker.Stop()
		runPass(deps.Clock.Now())
		for {
			select {
			case <-syncCtx.Done():
				return
			case tick := <-snapshotTicker.Ticks():
				schedulerLag.Set(max(0, deps.Clock.Now().Sub(tick).Seconds()))
				runPass(tick)
			case <-deliveryWake:
				deliverNotifications()
				a.wakes.done()
			}
		}
	}()
	a.people = people.New(client, deps.Clock, cfg.BootstrapAdminEmail, cfg.RecoveryAdminID)
	a.handler = web.Handler(web.Options{
		Ent:     client,
		Survey:  surveys,
		Results: results.New(client),
		NotifySnapshotClosed: func() {
			// Count the wake before sending it, so WaitIdle never misses one
			// the scheduler has already picked up. A wake that finds one
			// already queued is covered by it.
			a.wakes.add()
			select {
			case deliveryWake <- struct{}{}:
			default:
				a.wakes.done()
			}
		},
		DB:            sqldb,
		People:        a.people,
		Audit:         audit.New(client, deps.Clock),
		Clock:         deps.Clock,
		Logger:        log,
		Metrics:       reg,
		SessionSecret: secret,
		SecureCookies: cfg.OnFly() || cfg.SlackTestWorkspace != "" || strings.HasPrefix(strings.ToLower(cfg.BaseURL), "https://"),
		DevLogin:      cfg.DevLogin,
		SlackOutbox:   outbox,
		Syncer:        syncer,
		BaseURL:       cfg.BaseURL,
		Slack: web.SlackSignIn{
			Issuer:      deps.SlackIssuer,
			WorkspaceID: workspaceID, TestUsers: cfg.SlackTestUsers,
			ClientID:     cfg.SlackClientID,
			ClientSecret: cfg.SlackClientSecret,
			RedirectURL:  cfg.BaseURL + web.SlackCallbackPath,
		},
	})
	a.metrics = promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg})
	if cfg.DevLogin {
		log.Warn("dev login is on: anyone can sign in as any Person")
	}
	if cfg.SlackClientID == "" {
		log.Warn("OPENDX_SLACK_CLIENT_ID is not set; Sign in with Slack is off")
	}
	return a, nil
}

// Slack is the workspace client used by opendx.
func (a *App) Slack() slack.Client { return a.workspace }

// WaitIdle blocks until the scheduler has finished any delivery it was woken
// for outside its minute ticks, such as the results Notifications queued when
// an Admin closes a Snapshot. The local simulator calls it before moving the
// clock or stopping opendx.
func (a *App) WaitIdle() { a.wakes.wait() }

// Ent is the database client, for development tools such as the local
// simulator. Application code goes through the services instead.
func (a *App) Ent() *ent.Client { return a.ent }

// Handler is the web app.
func (a *App) Handler() http.Handler { return a.handler }

// MetricsHandler serves Prometheus metrics at /metrics.
func (a *App) MetricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", a.metrics)
	return mux
}

// SeedDatabase prepares a development or simulator database without
// starting a scheduler that could claim notifications or import People.
func SeedDatabase(ctx context.Context, path string, devAdmin bool, now time.Time) error {
	client, sqlDB, err := db.Open(ctx, path)
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	defer client.Close()
	if err := survey.NewService(client).LoadDefaultLibrary(ctx); err != nil {
		return err
	}
	return seed.Run(ctx, client, devAdmin, now)
}

// Seed adds fake data for local development and enables the seeded Admin in dev mode.
func (a *App) Seed(ctx context.Context) error {
	return seed.Run(ctx, a.ent, a.cfg.DevLogin && a.cfg.SlackBotToken == "", a.clock.Now())
}

// Close releases the database.
func (a *App) Close() error {
	a.stopSync()
	<-a.syncDone
	return errors.Join(a.ent.Close(), a.db.Close())
}

// Run is the opendx command line. args are the arguments after the program
// name: "serve" (the default) runs the server, "seed" adds fake data.
func Run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	cfg, err := LoadConfig(getenv)
	if err != nil {
		return err
	}
	switch cmd {
	case "serve":
		return serve(ctx, cfg, stdout)
	case "sandbox-check":
		if cfg.SlackTestWorkspace == "" {
			return errors.New("set the Slack test workspace and roster before running sandbox-check")
		}
		api := slack.NewWebAPI(slack.DefaultAPIURL, cfg.SlackBotToken, slack.NewMetrics(prometheus.NewRegistry()))
		if _, err := api.Sandbox(ctx, cfg.SlackTestWorkspace, cfg.SlackTestUsers); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Verified test workspace and %d active test users. No DMs opened or sent.\n", len(cfg.SlackTestUsers))
		return err
	case "seed":
		if cfg.SlackBotToken != "" {
			return errors.New("cannot seed with a Slack bot token")
		}
		if err := SeedDatabase(ctx, cfg.DatabasePath, cfg.DevLogin, clock.Real{}.Now()); err != nil {
			return fmt.Errorf("seed: %w", err)
		}
		slog.New(slog.NewJSONHandler(stdout, nil)).Info("seeded database", "path", cfg.DatabasePath)
		return nil
	default:
		return fmt.Errorf("unknown command %q (want serve, seed or sandbox-check)", cmd)
	}
}

func serve(ctx context.Context, cfg Config, stdout io.Writer) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := New(ctx, cfg, Deps{LogOutput: stdout})
	if err != nil {
		return err
	}
	defer a.Close()

	servers := []*http.Server{
		{Addr: cfg.Addr, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second},
		{Addr: cfg.MetricsAddr, Handler: a.MetricsHandler(), ReadHeaderTimeout: 10 * time.Second},
	}
	errc := make(chan error, len(servers))
	for _, srv := range servers {
		a.log.Info("listening", "addr", srv.Addr)
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}

	select {
	case err = <-errc:
	case <-ctx.Done():
		a.log.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(shutdownCtx)
	}
	return err
}
