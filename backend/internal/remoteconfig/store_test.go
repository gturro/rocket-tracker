package remoteconfig

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestParsePayload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		wantErr bool
	}{
		{"brightness minimum", `{"brightness":0}`, false},
		{"brightness maximum", `{"brightness":255}`, false},
		{"timezone", `{"timezone":{"name":"Europe/Madrid","posix":"CET-1CEST,M3.5.0/2,M10.5.0/3"}}`, false},
		{"time format", `{"timeFormat":"24h"}`, false},
		{"date format", `{"dateFormat":"YYYY-MM-DD"}`, false},
		{"night mode", `{"nightMode":{"enabled":true,"start":"22:00","end":"07:00","brightness":32}}`, false},
		{"wifi open", `{"wifi":{"ssid":"network-name","password":""}}`, false},
		{"wifi password", `{"wifi":{"ssid":"network-name","password":"example-password"}}`, false},
		{"reset", `{"resetNvs":true}`, true},
		{"negative", `{"brightness":-1}`, true},
		{"too high", `{"brightness":256}`, true},
		{"fraction", `{"brightness":12.5}`, true},
		{"string", `{"brightness":"128"}`, true},
		{"null", `{"brightness":null}`, true},
		{"reset false", `{"resetNvs":false}`, true},
		{"unknown", `{"contrast":128}`, true},
		{"extra field", `{"brightness":128,"resetNvs":true}`, true},
		{"array", `[]`, true},
		{"trailing JSON", `{"brightness":128}{}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParsePayload([]byte(tc.payload))
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParsePayload(%s) error = %v, wantErr %v", tc.payload, err, tc.wantErr)
			}
		})
	}
}

func TestPublishConsumeAndReload(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}

	actions := NewStore(db)
	if err := actions.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := actions.SetBrightness(ctx, "device-a", 192); err != nil {
		t.Fatal(err)
	}
	if !actions.Pending("device-a") {
		t.Fatal("brightness action is not pending")
	}

	reloaded := NewStore(db)
	if err := reloaded.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !reloaded.Pending("device-a") {
		t.Fatal("action was not rehydrated")
	}
	payload, ok, err := reloaded.Consume(ctx, "device-a")
	if err != nil || !ok {
		t.Fatalf("consume = %s, %v, %v", payload, ok, err)
	}
	if string(payload) != `{"brightness":192}` {
		t.Fatalf("payload = %s", payload)
	}
	if reloaded.Pending("device-a") {
		t.Fatal("action remained pending after consume")
	}
	if _, ok, err := reloaded.Consume(ctx, "device-a"); err != nil || ok {
		t.Fatalf("second consume = ok %v, err %v", ok, err)
	}
}

func TestDesiredConfigIsStoredWithoutWiFiPassword(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	if err := actions.Publish(ctx, "device-a", json.RawMessage(`{"timezone":{"name":"Europe/Madrid","posix":"CET-1CEST,M3.5.0/2,M10.5.0/3"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := actions.Publish(ctx, "device-a", json.RawMessage(`{"wifi":{"ssid":"office","password":"super-secret"}}`)); err != nil {
		t.Fatal(err)
	}
	payload, ok, err := actions.DesiredConfig(ctx, "device-a")
	if err != nil || !ok {
		t.Fatalf("DesiredConfig = %s, %v, %v", payload, ok, err)
	}
	if string(payload) != `{"timezone":{"name":"Europe/Madrid","posix":"CET-1CEST,M3.5.0/2,M10.5.0/3"},"wifi":{"ssid":"office"}}` {
		t.Fatalf("desired payload = %s", payload)
	}
	if strings.Contains(string(payload), "super-secret") {
		t.Fatal("desired config exposed Wi-Fi password")
	}
}

func TestPublishValidationAndUnknownDevice(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	if err := actions.Publish(ctx, "device-a", json.RawMessage(`{"brightness":-1}`)); err == nil {
		t.Fatal("invalid payload was accepted")
	}
	if err := actions.SetBrightness(ctx, "missing", 128); err == nil {
		t.Fatal("unknown device was accepted")
	}
}

func TestConcurrentConsume(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	if err := store.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	if err := actions.SetBrightness(ctx, "device-a", 128); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	results := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := actions.Consume(ctx, "device-a")
			results <- err == nil && ok
		}()
	}
	wg.Wait()
	close(results)
	delivered := 0
	for result := range results {
		if result {
			delivered++
		}
	}
	if delivered != 1 {
		t.Fatalf("delivered %d payloads, want 1", delivered)
	}
}

func TestConsumeDoesNotDeliverActionAfterOutOfBandDeleteAndRecreate(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := repository.New(db)
	if err := repo.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	if err := actions.SetBrightness(ctx, "device-a", 128); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, "device-a"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}

	payload, ok, err := actions.Consume(ctx, "device-a")
	if err != nil || ok || len(payload) != 0 {
		t.Fatalf("consumed stale action %s, ok=%v err=%v", payload, ok, err)
	}
	if actions.Pending("device-a") {
		t.Fatal("stale action remained in cache after consume")
	}
}
