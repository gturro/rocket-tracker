package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/ingestion"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

func main() {
	log.Println("Starting ingestion service...")

	if os.Getenv("DOCKER_ENV") != "true" {
		if err := godotenv.Load(); err != nil {
			log.Println("No local .env file found, using system environment")
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dbPath := os.Getenv("DATABASE_PATH")
	if dbPath == "" {
		dbPath = "rocket-tracker.db"
	}
	db, err := database.Open(ctx, dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()
	service, err := ingestion.New(ctx, repository.New(db), os.Getenv("ORBITALRADAR_COOKIE"),
		os.Getenv("ORBITALRADAR_TOKEN"), os.Getenv("ORBITALRADAR_USER_AGENT"))
	if err != nil {
		log.Fatalf("configure ingestion: %v", err)
	}

	if err := service.Run(ctx); err != nil {
		log.Fatalf("ingestion service: %v", err)
	}
}

func subscribeMQTT(ctx context.Context, opts appmqtt.Options) {
	for ctx.Err() == nil {
		client, err := appmqtt.NewClient(opts)
		if err == nil {
			err = client.Subscribe(
				"launch/status",
				1,
				func(client appmqtt.Client, topic string, payload []byte) {
					log.Printf("Received message on topic %s: %s", topic, string(payload))
				},
			)
			if err == nil {
				<-ctx.Done()
				client.Close()
				return
			}
			client.Close()
		}
		log.Printf("ingestion MQTT subscription failed: %v", err)
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
