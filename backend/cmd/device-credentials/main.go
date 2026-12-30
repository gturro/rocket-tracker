package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"

	"github.com/google/uuid"
	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

// provisionFactory registers a new factory identity. Only the public key is
// stored, so the printed private key cannot be recovered later.
func provisionFactory(ctx context.Context, store *repository.Store, out io.Writer) error {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generate factory key: %w", err)
	}
	factoryID := uuid.NewString()
	deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, publicKey)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "factory_id: %s\ndevice_id: %s\npublic_key: %s\nprivate_key: %s\n",
		factoryID, deviceID,
		base64.RawURLEncoding.EncodeToString(publicKey),
		base64.RawURLEncoding.EncodeToString(privateKey)); err != nil {
		if revokeErr := store.RevokeFactoryDevice(ctx, factoryID); revokeErr != nil {
			return fmt.Errorf("key output failed and factory revocation failed: %w", revokeErr)
		}
		return fmt.Errorf("key output failed; factory identity revoked: %w", err)
	}
	return nil
}

func run(ctx context.Context, store *repository.Store, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "factory-provision" {
		return provisionFactory(ctx, store, out)
	}
	if len(args) < 2 {
		return fmt.Errorf("usage: device-credentials factory-provision, register|issue|list|revoke-all DEVICE_ID, or revoke DEVICE_ID CREDENTIAL_ID")
	}
	command, deviceID := args[0], args[1]
	switch command {
	case "register":
		if len(args) != 2 {
			return fmt.Errorf("register requires a device ID")
		}
		return store.RegisterDevice(ctx, deviceID)
	case "issue":
		if len(args) != 2 {
			return fmt.Errorf("issue requires a device ID")
		}
		id, token, err := store.IssueDeviceToken(ctx, deviceID)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "credential_id: %d\ntoken: %s\n", id, token); err != nil {
			if revokeErr := store.RevokeDeviceCredential(ctx, deviceID, id); revokeErr != nil {
				return fmt.Errorf("token output failed and credential revocation failed: %w", revokeErr)
			}
			return fmt.Errorf("token output failed; credential revoked: %w", err)
		}
		return nil
	case "list":
		if len(args) != 2 {
			return fmt.Errorf("list requires a device ID")
		}
		credentials, err := store.ListDeviceCredentials(ctx, deviceID)
		if err != nil {
			return err
		}
		for _, credential := range credentials {
			status := "active"
			if credential.RevokedAt.Valid {
				status = "revoked at " + credential.RevokedAt.String
			}
			if _, err := fmt.Fprintf(out, "%d\t%s\t%s\n", credential.ID, credential.CreatedAt, status); err != nil {
				return err
			}
		}
		return nil
	case "revoke":
		if len(args) != 3 {
			return fmt.Errorf("revoke requires a device ID and credential ID")
		}
		id, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil || id < 1 {
			return fmt.Errorf("invalid credential ID")
		}
		return store.RevokeDeviceCredential(ctx, deviceID, id)
	case "revoke-all":
		if len(args) != 2 {
			return fmt.Errorf("revoke-all requires a device ID")
		}
		count, err := store.RevokeAllDeviceCredentials(ctx, deviceID)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "revoked: %d\n", count)
		return err
	default:
		return fmt.Errorf("unknown command")
	}
}

func main() {
	path := os.Getenv("DATABASE_PATH")
	if path == "" {
		path = "rocket-tracker.db"
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		log.Fatal("database must be an existing regular file; set DATABASE_PATH")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, path)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()
	if err := run(ctx, repository.New(db), os.Args[1:], os.Stdout); err != nil {
		log.Fatalf("credential command failed: %v", err)
	}
}
