// Package db opens the SQLite database and applies the versioned migrations
// in ./migrations. Migrations are generated from the ent schema with Atlas
// (see ./gen) and run automatically at startup.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/devuo/opendx/internal/ent"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registered as "sqlite"
)

// Open opens (creating if needed) the SQLite database at path in WAL mode,
// applies pending migrations, and returns an ent client over it.
func Open(ctx context.Context, path string) (*ent.Client, *sql.DB, error) {
	return OpenBound(ctx, path, "", "")
}

// OpenBound checks installation and QA identity before migrating. A database
// with either marker cannot be opened for development or seeded.
func OpenBound(ctx context.Context, path, workspaceID, qaBinding string) (*ent.Client, *sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, nil, fmt.Errorf("create database directory: %w", err)
	}
	q := url.Values{}
	for _, p := range []string{"journal_mode(WAL)", "foreign_keys(1)", "busy_timeout(5000)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	sqldb, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, nil, fmt.Errorf("open database: %w", err)
	}
	if err := sqldb.PingContext(ctx); err != nil {
		_ = sqldb.Close()
		return nil, nil, fmt.Errorf("open database: %w", err)
	}
	if err := migrateBound(ctx, sqldb, workspaceID, qaBinding); err != nil {
		_ = sqldb.Close()
		return nil, nil, err
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB("sqlite3", sqldb)))
	return client, sqldb, nil
}
