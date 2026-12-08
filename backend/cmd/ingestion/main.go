package main

import (
	"log"
	"os"

	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

func main() {
	mqttClient, err := appmqtt.NewClient(appmqtt.Options{
		Broker:   os.Getenv("MQTT_BROKER"),
		ClientID: "rocket-ingestion",
		Username: os.Getenv("MQTT_USERNAME"),
		Password: os.Getenv("MQTT_PASSWORD"),
	})

	if err != nil {
		log.Fatal(err)
	}
	defer mqttClient.Close()

	err = mqttClient.Subscribe(
		"launch/status",
		1,
		func(client appmqtt.Client, topic string, payload []byte) {
			log.Printf("Received message on topic %s: %s", topic, string(payload))
		},
	)

	if err != nil {
		log.Printf("Failed to subscribe to MQTT topic: %v", err)
	}

	select {}
}
