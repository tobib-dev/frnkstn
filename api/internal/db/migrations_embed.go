package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/gocql/gocql"
	"github.com/scylladb/gocqlx/v3"
	"github.com/scylladb/gocqlx/v3/migrate"
)

//go:embed migrations/*.cql
var migrationFiles embed.FS

func (db *DB) Migrate(ctx context.Context) error {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	previous := migrate.Callback
	migrate.Callback = migrationCallback
	defer func() { migrate.Callback = previous }()

	if err := migrate.FromFS(ctx, *db.Session, migrations); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}

	return nil
}

func migrationCallback(ctx context.Context, session gocqlx.Session, event migrate.CallbackEvent, name string) error {
	if event != migrate.CallComment || name != "check_user_presence" {
		return ensureDMRead(ctx, session, event, name)
	}
	// Keep 027's callback name and file unchanged for recorded migration checksums.
	schema, err := migrationFiles.ReadFile("migrations/028_user_presence_table.cql")
	if err != nil {
		return fmt.Errorf("read presence schema: %w", err)
	}
	return session.ContextQuery(ctx, string(schema), nil).ExecRelease()
}

func ensureDMRead(ctx context.Context, session gocqlx.Session, event migrate.CallbackEvent, name string) error {
	if event != migrate.CallComment || name != "ensure_dm_read" {
		return nil
	}
	for _, table := range []string{"direct_messages", "direct_messages_by_message"} {
		var column string
		query := session.ContextQuery(ctx, "SELECT column_name FROM system_schema.columns WHERE keyspace_name = ? AND table_name = ? AND column_name = ?", nil).
			Bind("frnkstn", table, "read")
		err := query.Scan(&column)
		query.Release()
		if err == nil {
			continue
		}
		if err != gocql.ErrNotFound {
			return fmt.Errorf("check %s.read: %w", table, err)
		}
		if err := session.ContextQuery(ctx, "ALTER TABLE frnkstn."+table+" ADD read BOOLEAN", nil).ExecRelease(); err != nil {
			return fmt.Errorf("add %s.read: %w", table, err)
		}
	}
	return nil
}
