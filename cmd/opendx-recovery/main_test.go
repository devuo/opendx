package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ariga.io/atlas/sql/migrate"
	"github.com/devuo/opendx/internal/db"
)

func synthetic(t *testing.T, path string, skipLast bool) *sql.DB {
	t.Helper()
	full, err := db.MigrationsDir()
	if err != nil {
		t.Fatal(err)
	}
	files, err := full.Files()
	if err != nil {
		t.Fatal(err)
	}
	if skipLast {
		files = files[:len(files)-1]
	}
	dir := &migrate.MemDir{}
	for _, f := range files {
		if err := dir.WriteFile(f.Name(), f.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := dir.Checksum()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.WriteSumFile(dir, sum); err != nil {
		t.Fatal(err)
	}
	source, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	source.SetMaxOpenConns(1)
	t.Cleanup(func() { source.Close() })
	if err := db.ApplyMigrations(t.Context(), source, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec("INSERT INTO teams(name) VALUES ('private-needle')"); err != nil {
		t.Fatal(err)
	}
	return source
}

func TestDrillIncludesWALAndMigratesOnlyRestore(t *testing.T) {
	for _, old := range []bool{false, true} {
		root := t.TempDir()
		path := filepath.Join(root, "live.db")
		out := filepath.Join(root, "trial")
		source := synthetic(t, path, old)
		if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
			t.Fatal("expected a live WAL")
		}
		var before int
		if err := source.QueryRow("SELECT count(*) FROM atlas_schema_revisions").Scan(&before); err != nil {
			t.Fatal(err)
		}
		args := []string{"-source", path, "-out", out}
		var stdout bytes.Buffer
		if err := run(t.Context(), args, &stdout); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stdout.String(), "private-needle") {
			t.Fatal("report includes row content")
		}
		var got struct {
			Counts            map[string]int `json:"counts"`
			BackupRevisions   int            `json:"backup_revisions"`
			RestoredRevisions int            `json:"restored_revisions"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		want := before
		if old {
			want++
		}
		if got.Counts["teams"] != 1 || got.BackupRevisions != before || got.RestoredRevisions != want {
			t.Fatalf("report: %s", stdout.String())
		}
		if err := run(t.Context(), args, &stdout); err == nil {
			t.Fatal("reused output")
		}
		for _, p := range []string{path, filepath.Join(out, "backup.db"), filepath.Join(out, "restored.db")} {
			if p != path {
				if info, err := os.Stat(p); err != nil || info.Mode().Perm()&0077 != 0 {
					t.Fatalf("unprotected copy: %v", err)
				}
			}
			view, err := sql.Open("sqlite", "file:"+p+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			var n int
			if err := view.QueryRow("SELECT count(*) FROM atlas_schema_revisions").Scan(&n); err != nil {
				t.Fatal(err)
			}
			view.Close()
			if p == filepath.Join(out, "restored.db") {
				if n != want {
					t.Fatal("restore did not migrate")
				}
			} else if n != before {
				t.Fatal("modified original or backup")
			}
		}
	}
}

func TestDrillRejectsInvalidSources(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"foreign keys", "PRAGMA foreign_keys=OFF; INSERT INTO teams(name,parent_id) VALUES ('private-needle-2',999999)"},
		{"history", "UPDATE atlas_schema_revisions SET hash='private-needle'"},
		{"partial", "UPDATE atlas_schema_revisions SET applied=0, error='private-needle'"},
		{"missing", ""},
		{"corrupt", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "live.db")
			if tc.query != "" {
				source := synthetic(t, path, false)
				if _, err := source.Exec(tc.query); err != nil {
					t.Fatal(err)
				}
			} else if tc.name == "corrupt" {
				if err := os.WriteFile(path, []byte("private-needle"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout bytes.Buffer
			err := run(t.Context(), []string{"-source", path, "-out", filepath.Join(root, "test")}, &stdout)
			if err == nil || stdout.Len() != 0 || strings.Contains(err.Error(), "private-needle") {
				t.Fatalf("expected redacted failure, got %v %q", err, stdout.String())
			}
			if tc.name == "missing" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("created missing source")
				}
			}
		})
	}
}
