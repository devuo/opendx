package results_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/results"
	"github.com/devuo/opendx/internal/seed"
)

func TestOverviewResultsQueryCountIsBounded(t *testing.T) {
	ctx := t.Context()
	client, sqlDB, err := db.Open(ctx, filepath.Join(t.TempDir(), "overview.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	now := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	if err := seed.Run(ctx, client, true, now); err != nil {
		t.Fatal(err)
	}
	caller, err := client.Person.Query().Where(person.Admin(true)).OnlyID(ctx)
	if err != nil {
		t.Fatal(err)
	}

	queries := 0
	driver := dialect.Debug(entsql.OpenDB(dialect.SQLite, sqlDB), func(args ...any) {
		if strings.HasPrefix(fmt.Sprint(args...), "driver.Query:") {
			queries++
		}
	})
	resultsService := results.New(ent.NewClient(ent.Driver(driver)))
	load := func() int {
		t.Helper()
		queries = 0
		if report, err := resultsService.OverviewSummary(ctx, caller, 6, false); err != nil || len(report.History) < 2 {
			t.Fatalf("load Snapshot history: %d Snapshots, error %v", len(report.History), err)
		}
		if report, err := resultsService.OverviewTeams(ctx, caller); err != nil || len(report.Current) == 0 {
			t.Fatalf("load Teams: %d Teams, error %v", len(report.Current), err)
		}
		return queries
	}
	baseline := load()
	for i := range 12 {
		if err := client.Team.Create().SetName(fmt.Sprintf("Team %d", i)).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := client.Snapshot.Create().SetSendDate(now.AddDate(0, 0, -7*(i+12))).
			SetWeeks(1).SetState(snapshot.StateClosed).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if expanded := load(); baseline == 0 || expanded != baseline {
		t.Fatalf("Overview results SQL reads grew from %d to %d", baseline, expanded)
	}
}
