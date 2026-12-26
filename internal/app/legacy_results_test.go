package app_test

import (
	"context"
	"database/sql"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"ariga.io/atlas/sql/migrate"

	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/seed"
)

func TestPublishedResultsSurviveWritesCodeMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opendx.db")
	loadLegacySnapshot(t, path)

	h := apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
	viewer := seed.People[0]
	browser := h.Client()
	browser.LoginAs(viewer.SlackUserID)
	get := func(path string) string {
		t.Helper()
		res := browser.Get(path)
		if res.Status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, res.Status, res.Body)
		}
		return res.Body
	}

	const base = "/results/1"
	drivers := webDrivers(t, get(base))
	wantRow := webDriverRow{score: "66.7%", responses: "3"}
	if got := drivers["Historical Driver"]; got != wantRow {
		t.Errorf("historical Driver row = %+v, want %+v", got, wantRow)
	}
	overview := summaryCard(t, get(base+"/summary"), "Ease of delivery")
	if !strings.Contains(overview, "66.7%") {
		t.Errorf("overview did not preserve the Ease of delivery score: %s", overview)
	}
	detail := get(base + "/drivers/historical_driver")
	for _, want := range []string{"Historical Driver", "66.7%", "3 applicable ratings"} {
		if !strings.Contains(detail, want) {
			t.Errorf("historical Driver detail is missing %q", want)
		}
	}

	var result mcpDriverResults
	callTool(t, connectMCP(t, h, viewer), "get_driver_results", map[string]any{"snapshot_id": 1}, &result)
	if result.SnapshotID != 1 || len(result.Drivers) != 1 {
		t.Fatalf("unexpected MCP results: %+v", result)
	}
	driver := result.Drivers[0]
	if driver.Key != "historical_driver" || driver.Score == nil || driver.Responses == nil {
		t.Fatalf("unexpected historical MCP Driver: %+v", driver)
	}
	if *driver.Score != 100*2.0/3 || *driver.Responses != 3 {
		t.Errorf("historical MCP Driver score = %v with %d Responses, want 2 of 3 favorable", *driver.Score, *driver.Responses)
	}
}

func TestPublishedAllocationSurvivesWorkflowMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opendx.db")
	sqlDB := legacyDatabase(t, path, "_add_workflow_selection_and_answers.sql")
	defer sqlDB.Close()
	ctx := context.Background()
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := sqlDB.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO snapshots (id, state, send_date, weeks, questions)
		VALUES (1, 'Closed', '2026-09-07', 1, '[
			{"kind":"allocation","key":"work_types","name":"Work types","options":[{"label":"Features"},{"label":"Maintenance"}]}
		]')`)
	for i, p := range seed.People[:3] {
		id := i + 1
		exec(`INSERT INTO persons (id, slack_user_id, name, email) VALUES (?, ?, ?, ?)`, id, p.SlackUserID, p.Name, p.Email)
		exec(`INSERT INTO respondents (id, person_id, person_name, team_id, team_name, snapshot_id)
			VALUES (?, ?, ?, 1, 'Engineering', 1)`, id, id, p.Name)
		exec(`INSERT INTO responses (respondent_id, driver_ratings, allocation_answers)
			VALUES (?, '{}', '{"work_types":{"percents":[60,40]}}')`, id)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	h := apptest.New(t, apptest.WithDatabase(path), apptest.WithoutSeed())
	c := h.Client()
	c.LoginAs(seed.People[0].SlackUserID)
	res := c.Get("/results/1/allocation")
	if cells := allocationRow(t, res.Body, "work_types", "split", "Features"); res.Status != http.StatusOK || len(cells) != 2 || cells[0] != "60.0%" {
		t.Fatalf("published Allocation after applying the Workflow migration: status %d, row %q", res.Status, cells)
	}
}

// Use the real schema and revision history from before the removal so app
// startup applies the production migration to the populated database.
func loadLegacySnapshot(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	sqlDB := legacyDatabase(t, path, "_remove_writes_code.sql")
	defer sqlDB.Close()
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := sqlDB.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO snapshots (id, state, send_date, weeks, questions)
		VALUES (1, 'Closed', '2026-09-07', 1, '[
			{"kind":"driver","key":"historical_driver","name":"Historical Driver","survey_item":"I get useful feedback.","audience":"writes_code"},
			{"kind":"outcome","key":"ease_of_delivery","name":"Ease of delivery","audience":"writes_code"},
			{"kind":"outcome","key":"speed","name":"Speed","audience":"everyone"}
		]')`)
	for i, response := range []struct {
		writesCode bool
		ratings    string
		outcomes   string
	}{
		{true, `{"historical_driver":5}`, `{"ease_of_delivery":5,"speed":4}`},
		{true, `{"historical_driver":4}`, `{"ease_of_delivery":4,"speed":4}`},
		{true, `{"historical_driver":2}`, `{"ease_of_delivery":2,"speed":4}`},
		{false, `{}`, `{"speed":4}`},
	} {
		id, person := i+1, seed.People[i]
		exec(`INSERT INTO persons (id, slack_user_id, name, email) VALUES (?, ?, ?, ?)`, id, person.SlackUserID, person.Name, person.Email)
		exec(`INSERT INTO respondents (id, person_id, person_name, team_id, team_name, snapshot_id)
			VALUES (?, ?, ?, 1, 'Engineering', 1)`, id, id, person.Name)
		exec(`INSERT INTO responses (respondent_id, writes_code, driver_ratings, outcome_answers)
			VALUES (?, ?, ?, ?)`, id, response.writesCode, response.ratings, response.outcomes)
	}
}

// legacyDatabase applies the real migrations up to, but not including, the
// one whose name ends in before, as a database from that time would have.
func legacyDatabase(t *testing.T, path, before string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	dir, err := db.MigrationsDir()
	if err != nil {
		t.Fatal(err)
	}
	files, err := dir.Files()
	if err != nil {
		t.Fatal(err)
	}
	legacy := &migrate.MemDir{}
	found := false
	for _, file := range files {
		if strings.HasSuffix(file.Name(), before) {
			found = true
			break
		}
		if err := legacy.WriteFile(file.Name(), file.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatalf("missing migration %s", before)
	}
	sum, err := legacy.Checksum()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.WriteSumFile(legacy, sum); err != nil {
		t.Fatal(err)
	}

	sqlDB, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.ApplyMigrations(ctx, sqlDB, legacy); err != nil {
		t.Fatal(err)
	}
	return sqlDB
}
