package database

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	baselineMigration = "001_baseline.sql"
	baselineSeed      = "seed.sql"
)

// Open opens a SQLite database and applies the embedded migrations.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("open database: path is required")
	}

	dsn := "file::memory:"
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve database path: %w", err)
		}
		dsn = (&url.URL{Scheme: "file", Path: absolute}).String()
	}
	dsn += "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// A single connection also keeps an in-memory database alive and consistent.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")

	var hasMigrationTable bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'schema_migrations'
	)`).Scan(&hasMigrationTable); err != nil {
		return fmt.Errorf("inspect database schema: %w", err)
	}
	if hasMigrationTable {
		var hasBaseline bool
		if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = ?)", baselineMigration).Scan(&hasBaseline); err != nil {
			return fmt.Errorf("inspect database migration history: %w", err)
		}
		if !hasBaseline {
			return fmt.Errorf("unsupported existing database: use a new database for the consolidated baseline")
		}
	} else {
		var hasObjects bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'
		)`).Scan(&hasObjects); err != nil {
			return fmt.Errorf("inspect database schema: %w", err)
		}
		if hasObjects {
			return fmt.Errorf("unsupported existing database: use a new database for the consolidated baseline")
		}
	}

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY NOT NULL
	)`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() == baselineSeed {
			continue
		}
		if err := applyMigration(ctx, conn, entry.Name()); err != nil {
			return err
		}
		rows, err := conn.QueryContext(ctx, "PRAGMA foreign_key_check")
		if err != nil {
			return fmt.Errorf("check migration foreign keys: %w", err)
		}
		if rows.Next() {
			rows.Close()
			return fmt.Errorf("migration would leave foreign key violations")
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("check migration foreign keys: %w", err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit migrations: %w", err)
	}
	return nil
}

func applyMigration(ctx context.Context, conn *sql.Conn, name string) error {
	content, err := migrations.ReadFile("migrations/" + name)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", name, err)
	}
	var exists int
	err = conn.QueryRowContext(ctx, "SELECT 1 FROM schema_migrations WHERE version = ?", name).Scan(&exists)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("check migration %s: %w", name, err)
	}
	if _, err := conn.ExecContext(ctx, string(content)); err != nil {
		return fmt.Errorf("apply migration %s: %w", name, err)
	}
	if name == baselineMigration {
		seed, err := migrations.ReadFile("migrations/" + baselineSeed)
		if err != nil {
			return fmt.Errorf("read baseline seed: %w", err)
		}
		if _, err := conn.ExecContext(ctx, string(seed)); err != nil {
			return fmt.Errorf("apply baseline seed: %w", err)
		}
	}
	if _, err := conn.ExecContext(ctx, "INSERT INTO schema_migrations(version) VALUES (?)", name); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	return nil
}
