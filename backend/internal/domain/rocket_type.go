package domain

import "encoding/json"

type RocketType struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Priority        string          `json:"priority"`
	Characteristics json.RawMessage `json:"characteristics"`
	Trajectory      json.RawMessage `json:"trajectory"`
	Events          json.RawMessage `json:"events"`
}
