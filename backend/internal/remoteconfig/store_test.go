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
		{"prohibited action", `{"resetNvs":true}`, true},
		{"timezone", `{"timezone":{"name":"America/Los_Angeles","posixRule":"PST8PDT,M3.2.0,M11.1.0"}}`, false},
		{"time format 12-hour", `{"timeFormat":"12-hour"}`, false},
		{"time format 24-hour", `{"timeFormat":"24-hour"}`, false},
		{"date format day first", `{"dateFormat":"DD/MM"}`, false},
		{"date format month first", `{"dateFormat":"MM/DD"}`, false},
		{"date format ISO", `{"dateFormat":"YYYY-MM-DD"}`, false},
		{"night schedule crossing midnight", `{"nightBrightness":{"enabled":true,"start":"22:30","end":"06:15","brightness":0}}`, false},
		{"disabled night schedule", `{"nightBrightness":{"enabled":false,"start":"22:30","end":"06:15","brightness":255}}`, false},
		{"wifi network", `{"wifi":{"ssid":"Rocket WiFi","password":"password123"}}`, false},
		{"open wifi network", `{"wifi":{"ssid":"Open Network","password":""}}`, false},
		{"negative", `{"brightness":-1}`, true},
		{"too high", `{"brightness":256}`, true},
		{"fraction", `{"brightness":12.5}`, true},
		{"string", `{"brightness":"128"}`, true},
		{"null", `{"brightness":null}`, true},
		{"reset false", `{"resetNvs":false}`, true},
		{"unknown timezone", `{"timezone":{"name":"Not/A_Real_Zone","posixRule":"UTC0"}}`, true},
		{"missing posix rule", `{"timezone":{"name":"UTC","posixRule":""}}`, true},
		{"whitespace in posix rule", `{"timezone":{"name":"UTC","posixRule":"UTC 0"}}`, true},
		{"timezone extra field", `{"timezone":{"name":"UTC","posixRule":"UTC0","offset":0}}`, true},
		{"invalid time format", `{"timeFormat":"12h"}`, true},
		{"invalid date format", `{"dateFormat":"MM-YYYY-DD"}`, true},
		{"invalid local time", `{"nightBrightness":{"enabled":true,"start":"24:00","end":"06:00","brightness":10}}`, true},
		{"equal schedule times", `{"nightBrightness":{"enabled":true,"start":"22:00","end":"22:00","brightness":10}}`, true},
		{"missing night schedule field", `{"nightBrightness":{"enabled":true,"start":"22:00","end":"06:00"}}`, true},
		{"invalid night brightness", `{"nightBrightness":{"enabled":true,"start":"22:00","end":"06:00","brightness":256}}`, true},
		{"empty wifi SSID", `{"wifi":{"ssid":"","password":"password123"}}`, true},
		{"SSID over 32 bytes", `{"wifi":{"ssid":"` + strings.Repeat("s", 33) + `","password":""}}`, true},
		{"missing wifi password", `{"wifi":{"ssid":"Rocket WiFi"}}`, true},
		{"password over 64 bytes", `{"wifi":{"ssid":"Rocket WiFi","password":"` + strings.Repeat("p", 65) + `"}}`, true},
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

func TestQueuedSettingsMergeAndSurviveReload(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.New(db).RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	for _, action := range []string{
		`{"brightness":10}`,
		`{"dateFormat":"YYYY-MM-DD"}`,
		`{"brightness":200}`,
	} {
		if err := actions.Publish(ctx, "device-a", json.RawMessage(action)); err != nil {
			t.Fatal(err)
		}
	}
	reloaded := NewStore(db)
	if err := reloaded.Load(ctx); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"brightness":200}`, `{"dateFormat":"YYYY-MM-DD"}`} {
		payload, ok, err := reloaded.Consume(ctx, "device-a")
		if err != nil || !ok || string(payload) != want {
			t.Fatalf("consume = %s, %v, %v; want %s", payload, ok, err, want)
		}
	}
	if reloaded.Pending("device-a") {
		t.Fatal("actions remained pending")
	}
	devices, err := repository.New(db).ListDevices(ctx)
	if err != nil || len(devices) != 1 || !strings.Contains(string(devices[0].Configuration), `"brightness":200`) ||
		!strings.Contains(string(devices[0].Configuration), `"dateFormat":"YYYY-MM-DD"`) {
		t.Fatalf("saved settings after consumption: %+v, %v", devices, err)
	}
}

func TestQueueAndSavedConfigurationAreAtomic(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.New(db).RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	if err := actions.SetBrightness(ctx, "device-a", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_saved_configuration BEFORE UPDATE ON device_saved_configurations
		BEGIN SELECT RAISE(FAIL, 'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := actions.SetBrightness(ctx, "device-a", 20); err == nil {
		t.Fatal("queue accepted an update that could not be saved")
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER reject_saved_configuration`); err != nil {
		t.Fatal(err)
	}
	payload, ok, err := actions.Consume(ctx, "device-a")
	if err != nil || !ok || string(payload) != `{"brightness":10}` {
		t.Fatalf("queue changed despite failed save: %s, %v, %v", payload, ok, err)
	}
}

func TestExistingDeviceSavedConfigurationIsPartial(t *testing.T) {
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
	if _, err := db.ExecContext(ctx, `DELETE FROM device_initial_configurations WHERE device_id='device-a';
		DELETE FROM device_saved_configurations WHERE device_id='device-a'`); err != nil {
		t.Fatal(err)
	}
	devices, err := repo.ListDevices(ctx)
	if err != nil || len(devices) != 1 || devices[0].Configuration != nil || devices[0].ConfigurationStatus != nil {
		t.Fatalf("unknown configuration: %+v, %v", devices, err)
	}
	if err := NewStore(db).SetBrightness(ctx, "device-a", 75); err != nil {
		t.Fatal(err)
	}
	devices, err = repo.ListDevices(ctx)
	if err != nil || len(devices) != 1 || string(devices[0].Configuration) != `{"brightness":75}` ||
		devices[0].ConfigurationStatus == nil || *devices[0].ConfigurationStatus != "assumed" {
		t.Fatalf("partial configuration: %+v, %v", devices, err)
	}
}

func TestConsumeRejectsProhibitedPersistedAction(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := repository.New(db).RegisterDevice(ctx, "device-a"); err != nil {
		t.Fatal(err)
	}
	actions := NewStore(db)
	if err := actions.SetBrightness(ctx, "device-a", 128); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE pending_device_actions SET payload=? WHERE device_id=?`,
		`{"resetNvs":true}`, "device-a"); err != nil {
		t.Fatal(err)
	}
	payload, ok, err := actions.Consume(ctx, "device-a")
	if err == nil || ok || len(payload) != 0 {
		t.Fatalf("prohibited action delivered: payload=%s ok=%v err=%v", payload, ok, err)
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
