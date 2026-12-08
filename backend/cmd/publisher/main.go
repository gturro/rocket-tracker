package main

import (
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"

	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

func main() {
	if os.Getenv("DOCKER_ENV") != "true" {
		if err := godotenv.Load(); err != nil {
			log.Println("No local .env file found, using system environment")
		}
	}
	mqttClient, err := appmqtt.NewClient(appmqtt.Options{
		Broker:   os.Getenv("MQTT_BROKER"),
		ClientID: "rocket-publisher",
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
		"Test from publisher",
	)

	if err != nil {
		log.Printf("Failed to publish MQTT message: %v", err)
	}

	select {}
}
