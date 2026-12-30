package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func requestDevice(t *testing.T, h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestRemoteConfigHeartbeatAndOneTimeConsumption(t *testing.T) {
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
	_, token, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	h := NewRouter(db)

	if w := requestDevice(t, h, http.MethodPost, "/api/v1/devices/heartbeat", token); w.Code != http.StatusNoContent {
		t.Fatalf("clean heartbeat: %d %s", w.Code, w.Body)
	}
	if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", token); w.Code != http.StatusNoContent {
		t.Fatalf("clean config: %d %s", w.Code, w.Body)
	}

	actions := remoteconfig.NewStore(db)
	if err := actions.SetBrightness(ctx, "device-a", 192); err != nil {
		t.Fatal(err)
	}
	// NewRouter owns a cache instance, so publish through that instance indirectly
	// by creating the router after the action has been persisted.
	h = NewRouter(db)

	if w := requestDevice(t, h, http.MethodPost, "/api/v1/devices/heartbeat", token); w.Code != http.StatusOK ||
		w.Header().Get("Content-Type") != "application/json" ||
		w.Body.String() != "{\"config\":true}\n" {
		t.Fatalf("pending heartbeat: status=%d content-type=%q body=%q",
			w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", token); w.Code != http.StatusOK ||
		w.Body.String() != `{"brightness":192}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("config: status=%d body=%q", w.Code, w.Body.String())
	}
	if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", token); w.Code != http.StatusNoContent ||
		w.Body.Len() != 0 {
		t.Fatalf("second config: status=%d body=%q", w.Code, w.Body.String())
	}
	if w := requestDevice(t, h, http.MethodPost, "/api/v1/devices/heartbeat", token); w.Code != http.StatusNoContent {
		t.Fatalf("post-consume heartbeat: %d %s", w.Code, w.Body)
	}
}

func TestConfigDeviceAuthorization(t *testing.T) {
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
	if err := store.RegisterDevice(ctx, "device-b"); err != nil {
		t.Fatal(err)
	}
	_, tokenA, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	_, tokenB, err := store.IssueDeviceToken(ctx, "device-b")
	if err != nil {
		t.Fatal(err)
	}
	h := NewRouter(db)
	actions := remoteconfig.NewStore(db)
	if err := actions.SetBrightness(ctx, "device-a", 128); err != nil {
		t.Fatal(err)
	}
	h = NewRouter(db)

	if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", tokenB); w.Code != http.StatusNoContent {
		t.Fatalf("device-b config: %d %s", w.Code, w.Body)
	}
	if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", tokenA); w.Code != http.StatusOK ||
		w.Body.String() != `{"brightness":128}` {
		t.Fatalf("device-a config: status=%d body=%q", w.Code, w.Body.String())
	}
}

func TestAdminConfigEndpoints(t *testing.T) {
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
	_, deviceToken, err := store.IssueDeviceToken(ctx, "device-a")
	if err != nil {
		t.Fatal(err)
	}
	actions := remoteconfig.NewStore(db)
	h := NewRouterWithActions(db, nil, actions, "admin-secret")

	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/config", "", `{"brightness":128}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("missing admin auth: %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/config", "wrong", `{"brightness":128}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid admin auth: %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/config", deviceToken, `{"brightness":128}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("device token used as admin auth: %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/config", "admin-secret", `{"brightness":256}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid brightness: %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/brightness", "admin-secret", `{"brightness":192}`); w.Code != http.StatusNoContent {
		t.Fatalf("brightness endpoint: %d %s", w.Code, w.Body)
	}
	if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", deviceToken); w.Code != http.StatusOK ||
		w.Body.String() != `{"brightness":192}` {
		t.Fatalf("consume brightness: status=%d body=%q", w.Code, w.Body.String())
	}
	for _, path := range []string{
		"/api/v1/admin/devices/device-a/reset-nvs",
		"/api/v1/admin/devices/device-a/config/reset-nvs",
		"/api/v1/admin/devices/reset-nvs?device_id=device-a",
	} {
		if w := request(http.MethodPost, path, "admin-secret", ""); w.Code != http.StatusNotFound {
			t.Fatalf("removed endpoint %s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/config", "admin-secret", `{"resetNvs":true}`); w.Code != http.StatusBadRequest {
		t.Fatalf("prohibited action: %d %s", w.Code, w.Body)
	}
	if actions.Pending("device-a") {
		t.Fatal("prohibited action was queued")
	}
	for _, payload := range []string{
		`{"timezone":{"name":"America/Los_Angeles","posixRule":"PST8PDT,M3.2.0,M11.1.0"}}`,
		`{"timeFormat":"24-hour"}`,
		`{"dateFormat":"YYYY-MM-DD"}`,
		`{"nightBrightness":{"enabled":true,"start":"22:00","end":"06:00","brightness":16}}`,
		`{"wifi":{"ssid":"Rocket WiFi","password":"new-password"}}`,
	} {
		if w := request(http.MethodPut, "/api/v1/admin/devices/device-a/config", "admin-secret", payload); w.Code != http.StatusNoContent {
			t.Fatalf("queue config %s: %d %s", payload, w.Code, w.Body)
		}
		if w := requestDevice(t, h, http.MethodGet, "/api/v1/devices/config", deviceToken); w.Code != http.StatusOK ||
			strings.TrimSpace(w.Body.String()) != payload || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("consume config %s: status=%d body=%q cache=%q",
				payload, w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
		}
	}
	if w := request(http.MethodPut, "/api/v1/admin/devices/missing/config", "admin-secret", `{"brightness":128}`); w.Code != http.StatusNotFound {
		t.Fatalf("missing device: %d %s", w.Code, w.Body)
	}
}
