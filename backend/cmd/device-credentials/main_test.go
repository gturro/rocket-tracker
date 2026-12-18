package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestCredentialCommands(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	var out bytes.Buffer
	if err := run(ctx, store, []string{"register", "device"}, &out); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, store, []string{"issue", "device"}, &out); err != nil {
		t.Fatal(err)
	}
	var id int64
	var token string
	if _, err := fmt.Fscanf(&out, "credential_id: %d\ntoken: %s\n", &id, &token); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(ctx, store, []string{"list", "device"}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), token) {
		t.Fatal("listing exposed token")
	}
	if err := run(ctx, store, []string{"issue", "device"}, failingWriter{}); err == nil {
		t.Fatal("failed token delivery was accepted")
	}
	credentials, err := store.ListDeviceCredentials(ctx, "device")
	if err != nil || len(credentials) != 2 || !credentials[1].RevokedAt.Valid {
		t.Fatal("undelivered credential was not revoked")
	}
	if err := run(ctx, store, []string{"revoke", "device", fmt.Sprint(id)}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, token); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("revoked credential: %v", err)
	}
	if err := run(ctx, store, []string{"revoke-all", "unknown"}, &out); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("unknown device: %v", err)
	}
}
