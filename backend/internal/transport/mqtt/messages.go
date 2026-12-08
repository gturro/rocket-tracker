package mqtt

import "time"

type TelemetryMessage struct {
	DeviceID    string    `json:"device_id"`
	Timestamp   time.Time `json:"timestamp"`
	Temperature float64   `json:"temperature"`
	Battery     float64   `json:"battery"`
	Status      string    `json:"status"`
}
