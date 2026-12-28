package db

import (
	"context"
	"database/sql"
	"errors"
)

// These operational markers live in the file, outside the application
// schema. Check existing markers before migrations. Atlas requires a clean
// initial database, so pin new files only after successful migrations, before
// any application writes or scheduler work. Legacy production databases have
// no marker until first startup with a verified installation.
func migrateBound(ctx context.Context, conn *sql.DB, workspaceID, qaBinding string) error {
	var tables, qa, installed int
	if err := conn.QueryRowContext(ctx, `SELECT count(*),
  count(CASE WHEN name='opendx_qa' THEN 1 END),
  count(CASE WHEN name='opendx_installation' THEN 1 END)
  FROM sqlite_schema WHERE type='table'`).Scan(&tables, &qa, &installed); err != nil {
		return err
	}
	if installed != 0 && qa != 0 {
		return errors.New("conflicting Slack database markers")
	}
	if qa != 0 {
		if qaBinding == "" {
			return errors.New("this database requires its Slack test workspace and roster")
		}
		return verifyBinding(ctx, conn, "opendx_qa", qaBinding)
	}
	if installed != 0 {
		if qaBinding != "" || workspaceID == "" {
			return errors.New("this database requires its Slack installation")
		}
		return verifyBinding(ctx, conn, "opendx_installation", workspaceID)
	}
	if qaBinding != "" && tables != 0 {
		return errors.New("Slack test runs require a fresh, isolated database")
	}
	if err := Migrate(ctx, conn); err != nil {
		return err
	}
	if qaBinding != "" {
		return pinBinding(ctx, conn, "opendx_qa", qaBinding)
	}
	if workspaceID != "" {
		return pinBinding(ctx, conn, "opendx_installation", workspaceID)
	}
	return nil
}

// Table names are fixed internal constants, never supplied by the caller of OpenBound.
func verifyBinding(ctx context.Context, conn *sql.DB, table, expected string) error {
	var stored string
	if err := conn.QueryRowContext(ctx, "SELECT binding FROM "+table+" WHERE id=1").Scan(&stored); err != nil {
		return err
	}
	if stored != expected {
		return errors.New("database does not match the Slack workspace or test roster")
	}
	return Migrate(ctx, conn)
}

func pinBinding(ctx context.Context, conn *sql.DB, table, binding string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY CHECK(id=1), binding TEXT NOT NULL)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" VALUES (1,?)", binding); err != nil {
		return err
	}
	return tx.Commit()
}
