package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	apphttp "github.com/gturro/rocket-tracker/backend/internal/transport/http"
)

func main() {
	// Docker Compose already injects environment variables.
	// godotenv is optional for local development.

	log.Println("Starting server...")

	if os.Getenv("DOCKER_ENV") != "true" {
		if err := godotenv.Load(); err != nil {
			log.Println("No local .env file found, using system environment")
		}
	}

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// Initialize database
	dbPath := os.Getenv("DATABASE_PATH")
	if dbPath == "" {
		dbPath = "rocket-tracker.db"
	}

	db, err := database.Open(ctx, dbPath)
	log.Printf("DATABASE: opening %q", dbPath)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}
	defer db.Close()

	var ota *apphttp.OTAStore
	otaDir, otaOrigin := os.Getenv("OTA_STORAGE_DIR"), os.Getenv("OTA_PUBLIC_ORIGIN")
	if otaDir != "" || otaOrigin != "" {
		ota, err = apphttp.OpenOTAStore(otaDir, otaOrigin, os.Getenv("OTA_RELEASE_MODE"))
		if err != nil {
			log.Fatalf("OTA configuration: %v", err)
		}
		defer ota.Close()
	} else {
		log.Println("OTA endpoints disabled: OTA storage and public origin not configured")
	}
	actions := remoteconfig.NewStore(db)
	if err := actions.Load(ctx); err != nil {
		log.Fatalf("Remote configuration: failed to load pending actions: %v", err)
	}
	router := apphttp.NewRouterWithActions(db, ota, actions, os.Getenv("ADMIN_API_TOKEN"))

	serverPort := os.Getenv("HTTP_ADDR")
	if serverPort == "" {
		serverPort = ":8088"
	}
	server := &http.Server{
		Addr:              serverPort,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("HTTP server listening on %s", serverPort)

		if err := server.ListenAndServe(); err != nil &&
			err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
			stop()
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP shutdown error: %v", err)
	}
}
