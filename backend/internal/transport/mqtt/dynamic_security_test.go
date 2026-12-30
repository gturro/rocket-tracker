package mqtt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestParseDynamicSecurityResponse(t *testing.T) {
	tests := []struct {
		name        string
		payload     string
		command     string
		correlation string
		wantErr     bool
	}{
		{
			name:        "success",
			payload:     `{"responses":[{"command":"createClient","correlationData":"request-1","data":{"username":"device"}}]}`,
			command:     "createClient",
			correlation: "request-1",
		},
		{
			name:        "plugin failure",
			payload:     `{"responses":[{"command":"createClient","correlationData":"request-1","error":"Client already exists"}]}`,
			command:     "createClient",
			correlation: "request-1",
			wantErr:     true,
		},
		{
			name:        "unmatched response",
			payload:     `{"responses":[{"command":"createClient","correlationData":"other"}]}`,
			command:     "createClient",
			correlation: "request-1",
			wantErr:     true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, err := parseDynamicSecurityResponse([]byte(test.payload), test.command, test.correlation)
			if (err != nil) != test.wantErr {
				t.Fatalf("error = %v, want error %t", err, test.wantErr)
			}
			if err == nil && len(data) == 0 {
				t.Fatal("successful response had no data")
			}
			if test.name == "unmatched response" && !errors.Is(err, errUnmatchedDynamicSecurityResponse) {
				t.Fatalf("unmatched response error = %v", err)
			}
		})
	}
}

func TestDynamicSecurityClientAgainstBroker(t *testing.T) {
	broker := os.Getenv("BROKER_DYNSEC_TEST_BROKER")
	username := os.Getenv("BROKER_DYNSEC_TEST_USERNAME")
	password := os.Getenv("BROKER_DYNSEC_TEST_PASSWORD")
	if broker == "" || username == "" || password == "" {
		t.Skip("set BROKER_DYNSEC_TEST_BROKER, BROKER_DYNSEC_TEST_USERNAME, and BROKER_DYNSEC_TEST_PASSWORD to run broker integration test")
	}
	client, err := NewDynamicSecurityClient(Options{
		Broker: broker, ClientID: "dynamic-security-integration-test",
		Username: username, Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	response, err := client.Request(context.Background(), "getDefaultACLAccess", nil)
	if err != nil {
		t.Fatal(err)
	}
	var defaults map[string]any
	if err := json.Unmarshal(response, &defaults); err != nil || len(defaults) == 0 {
		t.Fatalf("invalid default ACL response %s: %v", response, err)
	}
	_, err = client.Request(context.Background(), "getClient", map[string]any{"username": "dynsec-test-client-that-does-not-exist"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "not found") {
		t.Fatalf("plugin error was not surfaced as not found: %v", err)
	}
}
