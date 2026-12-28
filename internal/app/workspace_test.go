package app_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
)

func TestWorkspaceBindingSurvivesRestart(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%t", legacy), func(t *testing.T) {
			ctx := context.Background()
			cfg := app.Config{DatabasePath: filepath.Join(t.TempDir(), "opendx.db"), BaseURL: "https://survey.example.org", SlackClientID: "id", SlackClientSecret: "secret", SessionSecret: strings.Repeat("x", 32), SlackBotToken: "test"}
			if legacy {
				// Existing migrations and data, no installation marker.
				if err := app.SeedDatabase(ctx, cfg.DatabasePath, false, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			start := func(team string, wantSuccess bool) {
				t.Helper()
				var calls atomic.Int32
				api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/auth.test" {
						fmt.Fprintf(w, `{"ok":true,"bot_id":"B1234","team_id":%q}`, team)
						return
					}
					calls.Add(1)
					fmt.Fprint(w, `{"ok":true,"members":[]}`)
				}))
				defer api.Close()
				a, err := app.New(ctx, cfg, app.Deps{SlackAPIURL: api.URL, LogOutput: io.Discard})
				if err == nil {
					a.Close()
				}
				if (err == nil) != wantSuccess {
					t.Fatalf("workspace %q expected success=%t, err=%v", team, wantSuccess, err)
				}
				if !wantSuccess && calls.Load() != 0 {
					t.Fatal("directory or delivery request before installation check")
				}
			}
			start("", false)
			start("TONE", true)
			cfg.SlackBotToken = "rotated"
			start("TONE", true)
			start("TTWO", false)
			if err := app.SeedDatabase(ctx, cfg.DatabasePath, true, time.Now()); err == nil {
				t.Fatal("seed opened a bound production database")
			}
			if a, err := app.New(ctx, app.Config{DevLogin: true, DatabasePath: cfg.DatabasePath, Addr: "127.0.0.1:8080"}, app.Deps{LogOutput: io.Discard}); err == nil {
				a.Close()
				t.Fatal("dev login opened a bound production database")
			}
			start("TONE", true)
		})
	}
}
