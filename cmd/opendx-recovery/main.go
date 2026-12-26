// Command opendx-recovery rehearses restoring a SQLite backup without starting opendx.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"
)

type report struct {
	Started           time.Time        `json:"started_utc"`
	BackupFinished    time.Time        `json:"backup_finished_utc"`
	BackupMS          int64            `json:"backup_ms"`
	RestoreMS         int64            `json:"restore_ms"`
	TotalMS           int64            `json:"total_ms"`
	BackupRevisions   int              `json:"backup_revisions"`
	RestoredRevisions int              `json:"restored_revisions"`
	Counts            map[string]int64 `json:"counts"`
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "opendx-recovery:", err)
		os.Exit(1)
	}
}

// Never echo driver errors. They can contain paths, SQL or values from a row.
func run(ctx context.Context, args []string, w io.Writer) error {
	flags := flag.NewFlagSet("opendx-recovery", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	source := flags.String("source", "", "existing opendx SQLite database")
	out := flags.String("out", "", "new private drill directory")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *source == "" || *out == "" {
		return errors.New("usage: opendx-recovery -source DATABASE -out NEW_DIRECTORY")
	}
	path, err := filepath.Abs(*source)
	if err != nil {
		return errors.New("invalid source path")
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("source must be an existing nonempty database file")
	}
	dir, err := filepath.Abs(*out)
	if err != nil || os.Mkdir(dir, 0700) != nil {
		return errors.New("cannot create output directory; choose a new path in a writable directory")
	}
	backup, restored := filepath.Join(dir, "backup.db"), filepath.Join(dir, "restored.db")
	start := time.Now()
	r := report{Started: start.UTC()}
	if err := copyDatabase(ctx, path, backup); err != nil {
		return errors.New("SQLite backup failed; check source, locking and free space")
	}
	r.BackupFinished = time.Now().UTC()
	r.BackupMS = time.Since(start).Milliseconds()
	r.Counts, r.BackupRevisions, err = verify(ctx, backup, false)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	restoreStart := time.Now()
	if err := copyDatabase(ctx, backup, restored); err != nil {
		return errors.New("SQLite restore failed; check free space")
	}
	counts, n, err := verify(ctx, restored, true)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if !maps.Equal(r.Counts, counts) {
		return errors.New("row counts differ after restore")
	}
	r.RestoredRevisions = n
	r.RestoreMS = time.Since(restoreStart).Milliseconds()
	r.TotalMS = time.Since(start).Milliseconds()
	return json.NewEncoder(w).Encode(r)
}

func uri(path, mode string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)"}).String()
}

// SQLite's online backup API reads committed pages including the live WAL.
// Copy in one step to keep a single SQLite read snapshot throughout.
func copyDatabase(ctx context.Context, src, dst string) error {
	file, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	source, err := sql.Open("sqlite", uri(src, "ro"))
	if err != nil {
		return err
	}
	defer source.Close()
	conn, err := source.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driver any) error {
		creator, ok := driver.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("backup API unavailable")
		}
		b, err := creator.NewBackup(uri(dst, "rw"))
		if err != nil {
			return err
		}
		more, stepErr := b.Step(-1)
		finishErr := b.Finish()
		if more {
			return errors.New("incomplete backup")
		}
		return errors.Join(stepErr, finishErr)
	})
}
