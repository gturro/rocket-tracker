package repository

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
)

func TestDeviceCredentialLifecycle(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()
	store := New(db)
	if _, _, err := store.IssueDeviceToken(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("issue for unknown device: %v", err)
	}
	if _, err := store.ListDeviceCredentials(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list unknown device: %v", err)
	}
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	if err := store.RegisterDevice(ctx, "device-a"); err == nil {
		t.Fatal("duplicate device registration succeeded")
	}
	firstID, first, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("issued tokens must be independent")
	}
	for _, token := range []string{first, second} {
		if id, err := store.AuthenticateDeviceToken(ctx, token); err != nil || id != "device-a" {
			t.Fatalf("authenticate: id=%q err=%v", id, err)
		}
	}
	var stored []byte
	if err := db.QueryRowContext(ctx, `SELECT token_hash FROM device_credentials WHERE id = ?`, firstID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if string(stored) == first || len(stored) != 32 {
		t.Fatal("credential was not stored as a SHA-256 verifier")
	}
	if err := store.RevokeDeviceCredential(ctx, "device-a", firstID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, first); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked credential: %v", err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, second); err != nil {
		t.Fatalf("rotation overlap: %v", err)
	}
	count, err := store.RevokeAllDeviceCredentials(ctx, "device-a")
	if err != nil || count != 1 {
		t.Fatalf("revoke all: count=%d err=%v", count, err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, second); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked second credential: %v", err)
	}
}

func TestDeviceCredentialRevocationQueuesBrokerDisable(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	firstID, _, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	_, secondToken, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, username := range []string{"mqtt-a", "mqtt-b"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO broker_credentials
			(device_id,username,password_hash,state,created_at,sync_generation,synced_generation)
			VALUES('device-a',?,zeroblob(32),'active',?,1,1)`, username, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RevokeDeviceCredential(ctx, "device-a", firstID); err != nil {
		t.Fatal(err)
	}
	assertBrokerRevocationsQueued(t, ctx, db, 2)
	if _, err := store.AuthenticateDeviceToken(ctx, secondToken); err != nil {
		t.Fatalf("revoking one API token unexpectedly revoked the other: %v", err)
	}
	if _, err := store.RevokeAllDeviceCredentials(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, secondToken); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke all left the second API credential active: %v", err)
	}
	assertBrokerRevocationsQueued(t, ctx, db, 2)
}

func assertBrokerRevocationsQueued(t *testing.T, ctx context.Context, db *sql.DB, want int) {
	t.Helper()
	var queued int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM broker_credentials
		WHERE device_id='device-a' AND state='revoked' AND sync_generation>synced_generation`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != want {
		t.Fatalf("queued broker revocations = %d, want %d", queued, want)
	}
}
