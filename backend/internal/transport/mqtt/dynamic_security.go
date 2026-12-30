package mqtt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	dynamicSecurityTopic         = "$CONTROL/dynamic-security/v1"
	dynamicSecurityResponseTopic = "$CONTROL/dynamic-security/v1/response"
)

var errUnmatchedDynamicSecurityResponse = errors.New("dynamic security response does not match request")

type DynamicSecurityClient struct {
	client    *Client
	responses chan []byte
	requestMu sync.Mutex
}

type dynamicSecurityResponse struct {
	Responses []struct {
		Command         string          `json:"command"`
		CorrelationData string          `json:"correlationData"`
		Error           string          `json:"error"`
		Data            json.RawMessage `json:"data"`
	} `json:"responses"`
}

func NewDynamicSecurityClient(opts Options) (*DynamicSecurityClient, error) {
	if opts.Broker == "" || opts.ClientID == "" || opts.Username == "" || opts.Password == "" {
		return nil, fmt.Errorf("dynamic security MQTT connection options are incomplete")
	}
	client, err := NewClient(opts)
	if err != nil {
		return nil, fmt.Errorf("connect dynamic security client: %w", err)
	}
	d := &DynamicSecurityClient{
		client:    client,
		responses: make(chan []byte, 16),
	}
	if err := client.Subscribe(dynamicSecurityResponseTopic, 1, func(_ Client, _ string, payload []byte) {
		select {
		case d.responses <- append([]byte(nil), payload...):
		default:
			log.Printf("Dynamic Security response queue is full")
		}
	}); err != nil {
		client.Close()
		return nil, fmt.Errorf("subscribe to dynamic security responses: %w", err)
	}
	return d, nil
}

func (d *DynamicSecurityClient) Request(ctx context.Context, command string, fields map[string]any) (json.RawMessage, error) {
	d.requestMu.Lock()
	defer d.requestMu.Unlock()

	requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	correlationData := uuid.NewString()
	commandObject := make(map[string]any, len(fields)+2)
	commandObject["command"] = command
	commandObject["correlationData"] = correlationData
	for key, value := range fields {
		if key != "command" && key != "correlationData" {
			commandObject[key] = value
		}
	}
	payload, err := json.Marshal(map[string]any{"commands": []any{commandObject}})
	if err != nil {
		return nil, fmt.Errorf("encode dynamic security command: %w", err)
	}
	if err := d.client.PublishContext(requestCtx, dynamicSecurityTopic, 1, false, payload); err != nil {
		return nil, fmt.Errorf("publish dynamic security command: %w", err)
	}

	for {
		select {
		case raw := <-d.responses:
			response, err := parseDynamicSecurityResponse(raw, command, correlationData)
			if err != nil {
				if errors.Is(err, errUnmatchedDynamicSecurityResponse) {
					continue
				}
				return nil, err
			}
			return response, nil
		case <-requestCtx.Done():
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("dynamic security command %s timed out", command)
		}
	}
}

func parseDynamicSecurityResponse(raw []byte, command, correlationData string) (json.RawMessage, error) {
	var envelope dynamicSecurityResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("decode dynamic security response: %w", err)
	}
	for _, response := range envelope.Responses {
		if response.CorrelationData != correlationData {
			continue
		}
		if response.Command != command {
			return nil, fmt.Errorf("dynamic security response command does not match request")
		}
		if response.Error != "" {
			return nil, fmt.Errorf("dynamic security command %s failed: %s", command, response.Error)
		}
		return response.Data, nil
	}
	return nil, errUnmatchedDynamicSecurityResponse
}

func (d *DynamicSecurityClient) Close() {
	if d != nil && d.client != nil {
		d.client.Close()
	}
}
