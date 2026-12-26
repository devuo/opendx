package db

import (
	"context"
	"database/sql"
	"errors"
)

// The QA marker belongs to the SQLite file, so copying or renaming it cannot
// silently activate an unrestricted scheduler. Check it before migrations.
// Atlas requires a clean initial database. Write the marker only after the
// initial migration succeeds, before any application data or scheduler work.
func migrateBound(ctx context.Context, conn *sql.DB, binding string) error {
	var tables, markers int
	if err := conn.QueryRowContext(ctx, "SELECT count(*), count(CASE WHEN name='opendx_qa' THEN 1 END) FROM sqlite_schema WHERE type='table'").Scan(&tables, &markers); err != nil {
		return err
	}
	if binding == "" && markers == 0 {
		return Migrate(ctx, conn)
	}
	if binding != "" && markers == 1 {
		var stored string
		if err := conn.QueryRowContext(ctx, "SELECT binding FROM opendx_qa WHERE id=1").Scan(&stored); err != nil {
			return err
		}
		if stored == binding {
			return Migrate(ctx, conn)
		}
	}
	if tables != 0 {
		return errors.New("database does not match the Slack test workspace and roster; use a fresh, isolated database")
	}
	if err := Migrate(ctx, conn); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "CREATE TABLE opendx_qa (id INTEGER PRIMARY KEY CHECK(id=1), binding TEXT NOT NULL)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO opendx_qa VALUES (1,?)", binding); err != nil {
		return err
	}
	return tx.Commit()
}
