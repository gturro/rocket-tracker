package brokerprovisioning

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

type fakeDynamicSecurity struct {
	roles    map[string]bool
	clients  map[string]bool
	requests []recordedRequest
}

type recordedRequest struct {
	command string
	fields  map[string]any
}

func newFakeDynamicSecurity() *fakeDynamicSecurity {
	return &fakeDynamicSecurity{
		roles:   map[string]bool{adminRole: true},
		clients: make(map[string]bool),
	}
}

func (f *fakeDynamicSecurity) Request(_ context.Context, command string, fields map[string]any) (json.RawMessage, error) {
	f.requests = append(f.requests, recordedRequest{command: command, fields: fields})
	username, _ := fields["username"].(string)
	role, _ := fields["rolename"].(string)
	switch command {
	case "modifyRole":
		if !f.roles[role] {
			return nil, fmt.Errorf("role not found")
		}
	case "createRole":
		if f.roles[role] {
			return nil, fmt.Errorf("role already exists")
		}
		f.roles[role] = true
	case "getClient":
		if !f.clients[username] {
			return nil, fmt.Errorf("client not found")
		}
	case "createClient":
		if f.clients[username] {
			return nil, fmt.Errorf("client already exists")
		}
		f.clients[username] = true
	case "modifyClient":
		if !f.clients[username] {
			return nil, fmt.Errorf("client not found")
		}
	case "enableClient", "disableClient":
		if !f.clients[username] {
			return nil, fmt.Errorf("client not found")
		}
	case "setDefaultACLAccess":
		if _, ok := fields["acls"]; !ok {
			return nil, errors.New("missing ACL defaults")
		}
	}
	return json.RawMessage(`{}`), nil
}

func TestInitializeCreatesLeastPrivilegeRolesAndServiceClients(t *testing.T) {
	control := newFakeDynamicSecurity()
	store, _ := newTestRepository(t)
	service, err := New(store, control, ServiceCredentials{
		PublisherUsername: "publisher", PublisherPassword: "publisher-secret",
		IngestionUsername: "ingestion", IngestionPassword: "ingestion-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !control.roles[deviceRole] || !control.roles[publisherRole] || !control.roles[ingestionRole] {
		t.Fatalf("missing roles: %+v", control.roles)
	}
	if !control.clients["publisher"] || !control.clients["ingestion"] {
		t.Fatalf("missing service clients: %+v", control.clients)
	}
	var deviceACLs []any
	for _, request := range control.requests {
		if request.command == "createRole" && request.fields["rolename"] == deviceRole {
			deviceACLs, _ = request.fields["acls"].([]any)
		}
	}
	if len(deviceACLs) != 2 {
		t.Fatalf("device role ACLs = %d, want exactly the two read ACLs", len(deviceACLs))
	}
}

func TestEnsureClientReconcilesAlreadyExistingClient(t *testing.T) {
	control := newFakeDynamicSecurity()
	control.roles[deviceRole] = true
	control.clients["device-a"] = true
	store, _ := newTestRepository(t)
	service, err := New(store, control, ServiceCredentials{
		PublisherUsername: "publisher", PublisherPassword: "publisher-secret",
		IngestionUsername: "ingestion", IngestionPassword: "ingestion-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ensureClient(context.Background(), "device-a", "new-password", deviceRole, false); err != nil {
		t.Fatal(err)
	}
	var modified, disabled bool
	for _, request := range control.requests {
		if request.command == "modifyClient" && request.fields["username"] == "device-a" {
			modified = request.fields["password"] == "new-password"
		}
		if request.command == "disableClient" && request.fields["username"] == "device-a" {
			disabled = true
		}
	}
	if !modified || !disabled {
		t.Fatalf("existing client was not reconciled: modified=%t disabled=%t", modified, disabled)
	}
}

func TestWorkerAppliesLatestDesiredCredentialState(t *testing.T) {
	ctx := context.Background()
	store, db := newTestRepository(t)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := db.ExecContext(ctx, `INSERT INTO broker_credentials
		(device_id,username,password_hash,state,created_at,sync_generation,sync_next_attempt_at)
		VALUES('device-a','mqtt-device-a',zeroblob(32),'active',?,1,?)`, now, now)
	if err != nil {
		t.Fatal(err)
	}
	credentialID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	control := newFakeDynamicSecurity()
	control.clients["mqtt-device-a"] = true
	service, err := New(store, control, ServiceCredentials{
		PublisherUsername: "publisher", PublisherPassword: "publisher-secret",
		IngestionUsername: "ingestion", IngestionPassword: "ingestion-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := service.processOne(ctx)
	if err != nil || !processed {
		t.Fatalf("apply active state: processed=%t err=%v", processed, err)
	}
	if err := store.RevokeBrokerCredentialsForDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	processed, err = service.processOne(ctx)
	if err != nil || !processed {
		t.Fatalf("apply revoked state: processed=%t err=%v", processed, err)
	}
	synced, err := store.DeviceBrokerRevocationsSynced(ctx, "device-a")
	if err != nil || !synced {
		t.Fatalf("revocation sync: synced=%t err=%v", synced, err)
	}
	var state string
	if err := db.QueryRowContext(ctx, `SELECT state FROM broker_credentials WHERE id=?`, credentialID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "revoked" {
		t.Fatalf("credential state = %q, want revoked", state)
	}
}

func TestWorkerConfirmsRevocationWhenClientIsAlreadyAbsent(t *testing.T) {
	ctx := context.Background()
	store, db := newTestRepository(t)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `INSERT INTO broker_credentials
		(device_id,username,password_hash,state,created_at,sync_generation,sync_next_attempt_at)
		VALUES('device-a','mqtt-device-a',zeroblob(32),'revoked',?,1,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	control := newFakeDynamicSecurity()
	service, err := New(store, control, ServiceCredentials{
		PublisherUsername: "publisher", PublisherPassword: "publisher-secret",
		IngestionUsername: "ingestion", IngestionPassword: "ingestion-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := service.processOne(ctx)
	if err != nil || !processed {
		t.Fatalf("confirm absent client revocation: processed=%t err=%v", processed, err)
	}
	synced, err := store.DeviceBrokerRevocationsSynced(ctx, "device-a")
	if err != nil || !synced {
		t.Fatalf("revocation was not confirmed: synced=%t err=%v", synced, err)
	}
}

func TestInitializeAgainstBroker(t *testing.T) {
	broker := os.Getenv("BROKER_DYNSEC_TEST_BROKER")
	username := os.Getenv("BROKER_DYNSEC_TEST_USERNAME")
	password := os.Getenv("BROKER_DYNSEC_TEST_PASSWORD")
	if broker == "" || username == "" || password == "" {
		t.Skip("set BROKER_DYNSEC_TEST_BROKER, BROKER_DYNSEC_TEST_USERNAME, and BROKER_DYNSEC_TEST_PASSWORD to run broker integration test")
	}
	control, err := appmqtt.NewDynamicSecurityClient(appmqtt.Options{
		Broker: broker, ClientID: "broker-provisioning-integration-test",
		Username: username, Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	store, db := newTestRepository(t)
	service, err := New(store, control, ServiceCredentials{
		PublisherUsername: "integration-publisher", PublisherPassword: "integration-publisher-secret",
		IngestionUsername: "integration-ingestion", IngestionPassword: "integration-ingestion-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.Initialize(context.Background()); err != nil {
		t.Fatalf("reconcile existing Dynamic Security state: %v", err)
	}
	if err := store.RegisterDevice(context.Background(), "integration-device"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.ExecContext(context.Background(), `INSERT INTO broker_credentials
		(device_id,username,password_hash,state,created_at,sync_generation,sync_next_attempt_at)
		VALUES('integration-device','integration-client-absent',zeroblob(32),'revoked',?,1,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	processed, err := service.processOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("confirm absent client revocation: processed=%t err=%v", processed, err)
	}
	synced, err := store.DeviceBrokerRevocationsSynced(context.Background(), "integration-device")
	if err != nil || !synced {
		t.Fatalf("absent client revocation remains pending: synced=%t err=%v", synced, err)
	}
}

func newTestRepository(t *testing.T) (*repository.Store, *sql.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return repository.New(db), db
}
