package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSchemaAndSeed(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()

	for query, want := range map[string]int{
		"SELECT COUNT(*) FROM schema_migrations": 4,
		"SELECT COUNT(*) FROM providers":         1,
		"SELECT COUNT(*) FROM launch_statuses":   8,
		"SELECT COUNT(*) FROM rocket_types":      20,
		"SELECT COUNT(*) FROM rockets":           116,
		"SELECT COUNT(*) FROM rocket_aliases":    433,
		"SELECT COUNT(*) FROM launches":          0,
	} {
		var got int
		if err := db.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %d, want %d, error %v", query, got, want, err)
		}
	}

	var unpairedChangZheng int
	err = db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM (
			SELECT chang.alias
			FROM rocket_aliases AS chang
			WHERE chang.alias GLOB 'Chang Zheng *'
				AND NOT EXISTS (
					SELECT 1
					FROM rocket_aliases AS long_march_alias
					WHERE long_march_alias.provider_id = chang.provider_id
						AND long_march_alias.rocket_id = chang.rocket_id
						AND long_march_alias.alias = replace(chang.alias, 'Chang Zheng', 'Long March')
				)
		)
	`).Scan(&unpairedChangZheng)
	if err != nil {
		t.Fatal(err)
	}
	if unpairedChangZheng != 0 {
		t.Errorf("found %d Chang Zheng names without a matching Long March alias", unpairedChangZheng)
	}
}
func TestReopenPreservesDataAndForeignKeys(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "database.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO launches(id, name, status) VALUES ('test-id', 'Test', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE providers SET name = 'updated'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.QueryRowContext(ctx, `SELECT name FROM launches WHERE id = 'test-id'`).Scan(&name); err != nil || name != "Test" {
		t.Fatalf("reopened launch = %q: %v", name, err)
	}
	var providers int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM providers WHERE name = 'updated'`).Scan(&providers); err != nil || providers != 1 {
		t.Fatalf("updated providers = %d: %v", providers, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM providers`).Scan(&providers); err != nil || providers != 1 {
		t.Fatalf("providers after reopen = %d: %v", providers, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO outcomes(launch_id, result) VALUES ('missing', 'GO')`); err == nil {
		t.Fatal("foreign keys disabled after reopening")
	}
}

func TestExistingBaselineUpgradesForUnmatchedVehicles(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "baseline.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"migrations/001_baseline.sql", "migrations/seed.sql"} {
		content, err := migrations.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations(version TEXT PRIMARY KEY NOT NULL);
		INSERT INTO schema_migrations VALUES ('001_baseline.sql');
		INSERT INTO launches(id, name, status) VALUES ('preserved', 'Preserved', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `INSERT INTO unmatched_vehicles(provider_id, vehicle_name, first_seen_at, last_seen_at)
		VALUES (1, 'Unknown', 'first', 'last')`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM launches WHERE id = 'preserved'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("preserved launches = %d, want 1: %v", count, err)
	}
}

func TestRejectExistingDatabase(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
	}{
		{"unversioned", `CREATE TABLE saved_data(value TEXT); INSERT INTO saved_data VALUES ('preserved')`},
		{"old migrations", `CREATE TABLE saved_data(value TEXT); INSERT INTO saved_data VALUES ('preserved');
			CREATE TABLE schema_migrations(version TEXT PRIMARY KEY NOT NULL);
			INSERT INTO schema_migrations VALUES ('001_initial_schema.sql'), ('002_seed.sql')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "old.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, tc.setup); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(ctx, path)
			if err == nil {
				db.Close()
				t.Fatal("expected an error for an existing database")
			}
			if !strings.Contains(err.Error(), "use a new database") {
				t.Fatalf("unexpected error: %v", err)
			}
			db, err = sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var value string
			if err := db.QueryRowContext(ctx, "SELECT value FROM saved_data").Scan(&value); err != nil || value != "preserved" {
				t.Fatalf("existing data = %q: %v", value, err)
			}
		})
	}
}

func TestConcurrentMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	start := make(chan struct{})
	errors := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			db, err := Open(context.Background(), path)
			if err == nil {
				err = db.Close()
			}
			errors <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
}
