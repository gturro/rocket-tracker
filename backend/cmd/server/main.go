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

	apphttp "github.com/gturro/rocket-tracker/backend/internal/transport/http"
	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

func main() {
	// Docker Compose already injects environment variables.
	// godotenv is optional for local development.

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

	mqttClient, err := appmqtt.NewClient(appmqtt.Options{
		Broker:   os.Getenv("MQTT_BROKER"),
		ClientID: "rocket-launch-service",
		Username: os.Getenv("MQTT_USERNAME"),
		Password: os.Getenv("MQTT_PASSWORD"),
	})

	if err != nil {
		log.Fatal(err)
	}
	defer mqttClient.Close()

	time.Sleep(10 * time.Second)

	err = mqttClient.Publish(
		"launch/status",
		1,
		false,
		"Test from server",
	)

	if err != nil {
		log.Printf("Failed to publish MQTT message: %v", err)
	}

	router := apphttp.NewRouter()

	server := &http.Server{
		Addr:              ":8080",
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Println("HTTP server listening on :8080")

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
