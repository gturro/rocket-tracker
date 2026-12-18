package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/publisher"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

func main() {
	log.Println("Starting publisher...")
	if os.Getenv("DOCKER_ENV") != "true" {
		if err := godotenv.Load(".env"); err != nil {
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

	opts := appmqtt.Options{
		Broker:   os.Getenv("MQTT_BROKER"),
		ClientID: os.Getenv("PUBLISHER_MQTT_CLIENT_ID"),
		Username: os.Getenv("PUBLISHER_MQTT_USERNAME"),
		Password: os.Getenv("PUBLISHER_MQTT_PASSWORD"),
	}

	mqttClient, err := appmqtt.NewPublisherClient(opts)
	if err != nil {
		log.Fatalf("failed to create MQTT client: %v", err)
	}
	defer mqttClient.Close()
	log.Println("MQTT client connected")

	service := publisher.New(repository.New(db), func() (publisher.Client, error) {
		return appmqtt.NewPublisherClient(opts)
	})
	service.Run(ctx)
}
