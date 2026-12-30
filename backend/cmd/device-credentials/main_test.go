package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

type capturingFailingWriter struct{ bytes.Buffer }

func (w *capturingFailingWriter) Write(p []byte) (int, error) {
	w.Buffer.Write(p)
	return 0, errors.New("write failed")
}

func TestFactoryProvision(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)

	var out bytes.Buffer
	if err := run(ctx, store, []string{"factory-provision"}, &out); err != nil {
		t.Fatal(err)
	}
	var factoryID, deviceID, publicKey, privateKey string
	if _, err := fmt.Fscanf(&out, "factory_id: %s\ndevice_id: %s\npublic_key: %s\nprivate_key: %s\n",
		&factoryID, &deviceID, &publicKey, &privateKey); err != nil {
		t.Fatal(err)
	}
	private, err := base64.RawURLEncoding.DecodeString(privateKey)
	if err != nil || len(private) != ed25519.PrivateKeySize {
		t.Fatal("invalid private key")
	}
	public := ed25519.PrivateKey(private).Public().(ed25519.PublicKey)
	if base64.RawURLEncoding.EncodeToString(public) != publicKey {
		t.Fatal("key pair mismatch")
	}
	if _, _, err := store.CreateEnrollmentChallenge(ctx, factoryID); err != nil {
		t.Fatalf("factory identity not registered: %v", err)
	}

	failed := &capturingFailingWriter{}
	if err := run(ctx, store, []string{"factory-provision"}, failed); err == nil {
		t.Fatal("failed key delivery was accepted")
	}
	if _, err := fmt.Fscanf(&failed.Buffer, "factory_id: %s\n", &factoryID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateEnrollmentChallenge(ctx, factoryID); err == nil {
		t.Fatal("undelivered factory identity was not revoked")
	}
}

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
