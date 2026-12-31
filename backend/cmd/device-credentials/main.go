package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func run(ctx context.Context, store *repository.Store, args []string, out io.Writer) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: device-credentials register|issue|list|revoke-all DEVICE_ID, or revoke DEVICE_ID CREDENTIAL_ID")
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
	if os.Getenv("DOCKER_ENV") != "true" {
		if err := godotenv.Load(); err != nil {
			log.Printf("Failed to load .env: %v", err)
		}
	}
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
