package main

import (
	"context"
	"database/sql"
	"errors"

	"github.com/devuo/opendx/internal/db"
)

func verify(ctx context.Context, path string, upgrade bool) (map[string]int64, int, error) {
	mode := "ro"
	if upgrade {
		mode = "rw"
	}
	conn, err := sql.Open("sqlite", uri(path, mode))
	if err != nil {
		return nil, 0, errors.New("cannot open database")
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	if upgrade {
		if err := db.Migrate(ctx, conn); err != nil {
			return nil, 0, errors.New("migration failed on isolated restore")
		}
	}
	var result string
	if err := conn.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		return nil, 0, errors.New("SQLite integrity check failed")
	}
	var violations int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil || violations != 0 {
		return nil, 0, errors.New("foreign key check failed")
	}
	n, err := revisions(ctx, conn, upgrade)
	if err != nil {
		return nil, 0, errors.New("migration history is incomplete or incompatible with this build")
	}
	counts := map[string]int64{}
	for _, table := range []string{"persons", "teams", "snapshots", "respondents", "responses", "notification_deliveries"} {
		var total int64
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&total); err != nil {
			return nil, 0, errors.New("cannot count core opendx tables")
		}
		counts[table] = total
	}
	return counts, n, nil
}

// The backup may be behind this build, but every applied migration must be a
// complete matching prefix. The restored database must reach the current head.
func revisions(ctx context.Context, conn *sql.DB, requireLatest bool) (int, error) {
	dir, err := db.MigrationsDir()
	if err != nil {
		return 0, err
	}
	files, err := dir.Files()
	if err != nil {
		return 0, err
	}
	sums, err := dir.Checksum()
	if err != nil {
		return 0, err
	}
	rows, err := conn.QueryContext(ctx, "SELECT version,hash,applied=total AND applied>0 AND error='' FROM atlas_schema_revisions ORDER BY version")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var version, hash string
		var complete bool
		if err := rows.Scan(&version, &hash, &complete); err != nil {
			return 0, err
		}
		if n >= len(files) || !complete || files[n].Version() != version {
			return 0, errors.New("invalid revision")
		}
		expected, err := sums.SumByName(files[n].Name())
		if err != nil || hash != expected {
			return 0, errors.New("revision checksum mismatch")
		}
		n++
	}
	if n == 0 || (requireLatest && n != len(files)) {
		return 0, errors.New("missing revisions")
	}
	return n, rows.Err()
}
