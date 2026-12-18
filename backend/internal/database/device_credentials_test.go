package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDeviceCredentialsMigrationPreservesDevices(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "devices.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO devices(id) VALUES ('existing');
		DROP TABLE device_credentials;
		DELETE FROM schema_migrations WHERE version = '003_device_credentials.sql';`)
	if err != nil {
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
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE id = 'existing'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("existing device count=%d, err=%v", count, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_credentials(device_id, token_hash, created_at) VALUES ('missing', zeroblob(32), 'now')`); err == nil {
		t.Fatal("credential for unknown device was accepted")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_credentials(device_id, token_hash, created_at) VALUES ('existing', zeroblob(31), 'now')`); err == nil {
		t.Fatal("invalid verifier length was accepted")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_credentials(device_id, token_hash, created_at) VALUES ('existing', zeroblob(32), 'now')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_credentials(device_id, token_hash, created_at) VALUES ('existing', zeroblob(32), 'now')`); err == nil {
		t.Fatal("duplicate verifier was accepted")
	}
}
