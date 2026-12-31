package domain

import "encoding/json"

type Device struct {
	ID                      string          `json:"id"`
	DisplayName             *string         `json:"display_name"`
	LastHeartbeatReceivedAt *string         `json:"last_heartbeat_received_at"`
	CreatedAt               string          `json:"created_at"`
	UpdatedAt               string          `json:"updated_at"`
	Configuration           json.RawMessage `json:"configuration"`
	ConfigurationStatus     *string         `json:"configuration_status"`
}
