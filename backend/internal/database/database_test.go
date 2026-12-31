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
		"SELECT COUNT(*) FROM schema_migrations": 13,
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

func TestProhibitedActionMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "database.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO devices(id,created_at,updated_at) VALUES
			('prohibited','now','now'),('mixed','now','now'),('allowed','now','now'),('invalid','now','now');
		INSERT INTO pending_device_actions(device_id,payload,created_at,updated_at) VALUES
			('prohibited','{"resetNvs":true}','now','now'),
			('mixed','{"brightness":128,"resetNvs":null}','now','now'),
			('allowed','{"brightness":128}','now','now'),
			('invalid','not json','now','now');
		DELETE FROM schema_migrations WHERE version='010_remove_prohibited_actions.sql';`); err != nil {
		db.Close()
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
	for device, want := range map[string]int{"prohibited": 0, "mixed": 0, "allowed": 1, "invalid": 1} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_device_actions WHERE device_id=?`, device).Scan(&count); err != nil || count != want {
			t.Errorf("%s action: got %d, want %d, error %v", device, count, want, err)
		}
	}
}

func TestInitialConfigurationMigrationDoesNotBackfillExistingDevices(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "database.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		DROP TRIGGER save_queued_device_configuration;
		DROP TRIGGER save_updated_device_configuration;
		DROP TABLE device_saved_configurations;
		DROP TRIGGER initialize_device_configuration;
		DROP TABLE device_initial_configurations;
		DELETE FROM schema_migrations WHERE version IN ('011_device_initial_configuration.sql','012_saved_device_configuration.sql');
		INSERT INTO devices(id,created_at,updated_at) VALUES('existing','now','now');`); err != nil {
		db.Close()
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
	if _, err := db.ExecContext(ctx, `INSERT INTO devices(id,created_at,updated_at) VALUES('new','now','now')`); err != nil {
		t.Fatal(err)
	}
	for device, want := range map[string]int{"existing": 0, "new": 1} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_initial_configurations WHERE device_id=?`, device).Scan(&count); err != nil || count != want {
			t.Errorf("%s template: got %d, want %d, error %v", device, count, want, err)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM devices WHERE id='new'`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_initial_configurations WHERE device_id='new'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted device template: count=%d err=%v", count, err)
	}
}

func TestSavedConfigurationMigrationPreservesPendingActions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "database.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO devices(id,created_at,updated_at) VALUES
			('new','now','now'),('old','now','now'),('unknown','now','now');
		DROP TRIGGER initialize_saved_device_configuration;
		DROP TRIGGER save_queued_device_configuration;
		DROP TRIGGER save_updated_device_configuration;
		DROP TABLE device_saved_configurations;
		DELETE FROM schema_migrations WHERE version='012_saved_device_configuration.sql';
		DELETE FROM device_initial_configurations WHERE device_id IN ('old','unknown');
		INSERT INTO pending_device_actions(device_id,payload,created_at,updated_at) VALUES
			('new','{"brightness":200}','now','now'),
			('old','{"wifi":{"ssid":"Network","password":"secret"}}','now','now');`); err != nil {
		db.Close()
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
	var saved string
	if err := db.QueryRowContext(ctx, `SELECT configuration FROM device_saved_configurations WHERE device_id='new'`).Scan(&saved); err != nil ||
		!strings.Contains(saved, `"brightness":200`) || !strings.Contains(saved, `"dateFormat":"DD/MM"`) {
		t.Fatalf("new device saved configuration: %s, %v", saved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT configuration FROM device_saved_configurations WHERE device_id='old'`).Scan(&saved); err != nil ||
		saved != `{"wifi":{"ssid":"Network"}}` {
		t.Fatalf("old device saved configuration: %s, %v", saved, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_saved_configurations WHERE device_id='unknown'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unknown settings were backfilled: count=%d err=%v", count, err)
	}
}

func TestReleaseMigrationRemovesOnlyUnacknowledgedOwnership(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `DROP TABLE device_releases;
		INSERT INTO users(id,email,password_hash,role,created_at,updated_at)
			VALUES('owner','owner@example.com','hash','customer','now','now');
		INSERT INTO devices(id,created_at,updated_at) VALUES
			('pending','now','now'),('active','now','now'),('legacy','now','now');
		INSERT INTO factory_devices(factory_id,public_key,stable_device_id,created_at,updated_at)
			VALUES('pending',zeroblob(65),'pending','now','now'),
			('active',zeroblob(65),'active','now','now');
		INSERT INTO device_ownership(device_id,owner_user_id,claimed_at,updated_at)
			VALUES('pending','owner','now','now'),('active','owner','now','now'),('legacy','owner','now','now');
		INSERT INTO enrollments(id,factory_id,verifier_hash,code_hash,code_ciphertext,code_nonce,stable_device_id,owner_user_id,state,expires_at,created_at,updated_at)
			VALUES('pending','pending',randomblob(32),randomblob(32),X'01',X'01','pending','owner','credentials_pending','later','now','now'),
			('active','active',randomblob(32),randomblob(32),X'01',X'01','active','owner','active','later','now','now');`); err != nil {
		t.Fatal(err)
	}
	migration, err := migrations.ReadFile("migrations/007_device_release.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	for device, want := range map[string]int{"pending": 0, "active": 1, "legacy": 1} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_ownership WHERE device_id=?`, device).Scan(&count); err != nil || count != want {
			t.Errorf("%s ownership: got %d, want %d, error %v", device, count, want, err)
		}
	}
}

func TestUnownedReleaseMigrationPreservesExistingReleases(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `DROP TABLE device_releases;
		CREATE TABLE device_releases (
			id TEXT PRIMARY KEY NOT NULL,
			device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
			owner_user_id TEXT NOT NULL REFERENCES users(id),
			created_at TEXT NOT NULL,
			completed_at TEXT
		);
		CREATE UNIQUE INDEX idx_pending_device_release ON device_releases(device_id) WHERE completed_at IS NULL;
		INSERT INTO users(id,email,password_hash,role,created_at,updated_at)
			VALUES('owner','migration@example.com','hash','customer','now','now');
		INSERT INTO devices(id,created_at,updated_at) VALUES('owned','now','now'),('unowned','now','now');
		INSERT INTO device_releases(id,device_id,owner_user_id,created_at)
			VALUES('existing','owned','owner','now');`); err != nil {
		t.Fatal(err)
	}
	migration, err := migrations.ReadFile("migrations/009_unowned_device_release.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := db.QueryRowContext(ctx, `SELECT owner_user_id FROM device_releases WHERE id='existing'`).Scan(&owner); err != nil || owner != "owner" {
		t.Fatalf("existing release: owner=%q err=%v", owner, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_releases(id,device_id,owner_user_id,created_at)
		VALUES('new','unowned',NULL,'now')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_releases(id,device_id,owner_user_id,created_at)
		VALUES('duplicate','unowned',NULL,'now')`); err == nil {
		t.Fatal("duplicate pending release was accepted")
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

func TestP256MigrationFromEnrollmentSchema(t *testing.T) {
	for _, withFactory := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty registry", true: "existing factory"}[withFactory], func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "enrollment.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations(version TEXT PRIMARY KEY NOT NULL)`); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"001_baseline.sql", "002_unmatched_vehicles.sql", "003_device_credentials.sql", "004_device_pending_actions.sql", "005_server_enrollment.sql"} {
				content, err := migrations.ReadFile("migrations/" + name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(ctx, string(content)); err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (?)`, name); err != nil {
					t.Fatal(err)
				}
			}
			if withFactory {
				if _, err := db.ExecContext(ctx, `
					INSERT INTO devices(id,created_at,updated_at) VALUES('device','now','now');
					INSERT INTO factory_devices(factory_id,public_key,stable_device_id,created_at,updated_at)
					VALUES('factory',zeroblob(32),'device','now','now')`); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(ctx, path)
			if withFactory {
				if err == nil {
					db.Close()
					t.Fatal("migration discarded an existing factory identity")
				}
				db, err = sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var size int
				if err := db.QueryRowContext(ctx, `SELECT length(public_key) FROM factory_devices WHERE factory_id='factory'`).Scan(&size); err != nil || size != 32 {
					t.Fatalf("factory identity not preserved after failed migration: size=%d err=%v", size, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.ExecContext(ctx, `INSERT INTO devices(id,created_at,updated_at) VALUES('device','now','now')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO factory_devices(factory_id,public_key,stable_device_id,created_at,updated_at)
				VALUES('factory',zeroblob(65),'device','now','now')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO enrollment_challenges(id,factory_id,nonce_hash,expires_at,created_at)
				VALUES('challenge','factory',zeroblob(32),'later','now')`); err != nil {
				t.Fatalf("foreign key to migrated factory table failed: %v", err)
			}
		})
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
	var vehicle sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT vehicle_name FROM launches WHERE id = 'preserved'`).Scan(&vehicle); err != nil || vehicle.Valid {
		t.Fatalf("legacy vehicle name = %v, want NULL: %v", vehicle, err)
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
