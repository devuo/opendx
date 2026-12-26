// Command gen writes a new Atlas migration file for changes to the ent schema.
//
//	go run ./internal/db/gen -name add_teams   # write a migration
//	go run ./internal/db/gen -check            # fail if the schema has unmigrated changes
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"

	atlasmigrate "ariga.io/atlas/sql/migrate"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"

	"github.com/devuo/opendx/internal/ent/migrate"

	_ "modernc.org/sqlite"
)

const migrationsPath = "internal/db/migrations"

func main() {
	name := flag.String("name", "", "name of the new migration")
	check := flag.Bool("check", false, "fail if the ent schema has changes with no migration")
	flag.Parse()
	if *name == "" && !*check {
		log.Fatal("give -name <migration_name> or -check")
	}
	if err := run(context.Background(), *name, *check); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, name string, check bool) error {
	var dir atlasmigrate.Dir
	if check {
		// Diff into an in-memory copy so the check never writes files.
		local, err := atlasmigrate.NewLocalDir(migrationsPath)
		if err != nil {
			return err
		}
		files, err := local.Files()
		if err != nil {
			return err
		}
		mem := &atlasmigrate.MemDir{}
		if err := mem.CopyFiles(files); err != nil {
			return err
		}
		sum, err := local.Checksum()
		if err != nil {
			return err
		}
		if err := atlasmigrate.WriteSumFile(mem, sum); err != nil {
			return err
		}
		dir, name = mem, "check"
	} else {
		if err := os.MkdirAll(migrationsPath, 0o755); err != nil {
			return err
		}
		local, err := atlasmigrate.NewLocalDir(migrationsPath)
		if err != nil {
			return err
		}
		dir = local
	}
	before, err := dir.Files()
	if err != nil {
		return err
	}
	// A throwaway in-memory database that Atlas replays the existing
	// migrations into before diffing against the ent schema.
	dev, err := sql.Open("sqlite", "file:dev?mode=memory&_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer dev.Close()
	dev.SetMaxOpenConns(1)
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.SQLite, dev),
		schema.WithDir(dir),
		schema.WithMigrationMode(schema.ModeReplay),
		schema.WithDialect(dialect.SQLite),
		schema.WithFormatter(atlasmigrate.DefaultFormatter),
	)
	if err != nil {
		return err
	}
	if err := m.NamedDiff(ctx, name, migrate.Tables...); err != nil {
		return err
	}
	after, err := dir.Files()
	if err != nil {
		return err
	}
	if check && len(after) != len(before) {
		return fmt.Errorf("the ent schema has changes with no migration: run `make migration name=<name>`")
	}
	return nil
}
