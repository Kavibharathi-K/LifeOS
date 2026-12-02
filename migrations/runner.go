package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"sort"
	"strconv"
	"strings"
)

//go:embed *.sql
var migrationFiles embed.FS

type migration struct {
	version int
	name    string
	sql     string
}

func Apply(ctx context.Context, db *sql.DB) error {
	files, err := fs.Glob(migrationFiles, "*.sql")
	if err != nil {
		return fmt.Errorf("list embedded migrations: %w", err)
	}
	sort.Strings(files)

	for _, file := range files {
		m, err := readMigration(file)
		if err != nil {
			return err
		}
		if err := applyOne(ctx, db, m); err != nil {
			return err
		}
	}
	return nil
}

func readMigration(file string) (migration, error) {
	base := path.Base(file)
	versionText, name, ok := strings.Cut(base, "_")
	if !ok || name == "" || !strings.HasSuffix(name, ".sql") {
		return migration{}, fmt.Errorf("invalid migration filename %q", base)
	}
	version, err := strconv.Atoi(versionText)
	if err != nil || version < 0 {
		return migration{}, fmt.Errorf("invalid migration version in %q", base)
	}
	content, err := migrationFiles.ReadFile(file)
	if err != nil {
		return migration{}, fmt.Errorf("read migration %q: %w", base, err)
	}
	return migration{
		version: version,
		name:    strings.TrimSuffix(name, ".sql"),
		sql:     string(content),
	}, nil
}

func applyOne(ctx context.Context, db *sql.DB, m migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %03d: %w", m.version, err)
	}
	defer tx.Rollback()

	if m.version != 0 {
		var applied bool
		err = tx.QueryRowContext(
			ctx,
			"SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)",
			m.version,
		).Scan(&applied)
		if err != nil {
			return fmt.Errorf("check migration %03d: %w", m.version, err)
		}
		if applied {
			if err := tx.Commit(); err != nil {
				return fmt.Errorf("finish migration %03d check: %w", m.version, err)
			}
			slog.Debug("database migration already applied", "version", m.version, "name", m.name)
			return nil
		}
	}

	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return fmt.Errorf("execute migration %03d: %w", m.version, err)
	}
	insert := "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)"
	if m.version == 0 {
		insert += " ON CONFLICT (version) DO NOTHING"
	}
	if _, err := tx.ExecContext(ctx, insert, m.version, m.name); err != nil {
		return fmt.Errorf("record migration %03d: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %03d: %w", m.version, err)
	}
	slog.Info("database migration applied", "version", m.version, "name", m.name)
	return nil
}
