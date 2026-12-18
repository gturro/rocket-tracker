package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestDeviceAuthorization(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	for _, id := range []string{"a", "b"} {
		if err := store.RegisterDevice(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	result, err := db.ExecContext(ctx, `
		INSERT INTO launches (id, name, mission_name, rocket_id, status, net)
		SELECT 'next', 'Test', 'Mission', r.id, s.id, '2099-01-01T00:00:00Z'
		FROM rockets r JOIN launch_statuses s ON s.name = 'SCHEDULED'
		WHERE r.name = 'Falcon' AND r.rocket_type = 'RT-002' LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	if count, _ := result.RowsAffected(); count != 1 {
		t.Fatal("launch fixture was not inserted")
	}
	credentialID, token, err := store.IssueDeviceToken(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	_, replacement, err := store.IssueDeviceToken(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	h := NewRouter(db)
	compactRequest := httptest.NewRequest("GET", "/api/v1/launches/next/compact", nil)
	compactRequest.Header.Set("Authorization", "Bearer "+token)
	compactResponse := httptest.NewRecorder()
	h.ServeHTTP(compactResponse, compactRequest)
	var body map[string]json.RawMessage
	if compactResponse.Code != http.StatusOK || json.Unmarshal(compactResponse.Body.Bytes(), &body) != nil || string(body["id"]) != `"next"` {
		t.Fatalf("authenticated compact response: status=%d body=%s", compactResponse.Code, compactResponse.Body)
	}
	request := func(method, path string, headers ...string) int {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		for _, header := range headers {
			r.Header.Add("Authorization", header)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		method, path string
		headers      []string
		want         int
	}{
		{"GET", "/health", nil, http.StatusOK},
		{"GET", "/api/v1/launches/next/compact", nil, http.StatusUnauthorized},
		{"GET", "/api/v1/launches/next/compact", []string{"Basic abc"}, http.StatusUnauthorized},
		{"GET", "/api/v1/launches/next/compact", []string{"Bearer " + strings.Repeat("x", 129)}, http.StatusUnauthorized},
		{"GET", "/api/v1/launches/next/compact", []string{"Bearer " + token, "Bearer " + token}, http.StatusUnauthorized},
		{"POST", "/api/v1/devices/a/heartbeat", []string{"Bearer " + token}, http.StatusNoContent},
		{"POST", "/api/v1/devices/b/heartbeat", []string{"Bearer " + token}, http.StatusForbidden},
		{"GET", "/api/v1/devices", []string{"Bearer " + token}, http.StatusForbidden},
		{"GET", "/api/v1/testlaunch/time", []string{"Bearer " + token}, http.StatusForbidden},
		{"POST", "/api/v1/launches/next/compact", []string{"Bearer " + token}, http.StatusForbidden},
		{"GET", "/api/v1/unknown", []string{"Bearer " + token}, http.StatusForbidden},
	} {
		if got := request(tc.method, tc.path, tc.headers...); got != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, got, tc.want)
		}
	}
	if err := store.RevokeDeviceCredential(ctx, "a", credentialID); err != nil {
		t.Fatal(err)
	}
	if got := request("POST", "/api/v1/devices/a/heartbeat", "Bearer "+token); got != http.StatusUnauthorized {
		t.Errorf("revoked credential: %d", got)
	}
	if got := request("POST", "/api/v1/devices/a/heartbeat", "Bearer "+replacement); got != http.StatusNoContent {
		t.Errorf("replacement credential: %d", got)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if got := request("POST", "/api/v1/devices/a/heartbeat", "Bearer "+replacement); got != http.StatusServiceUnavailable {
		t.Errorf("closed database: %d", got)
	}
}

func TestAuthenticatedTestLaunchTime(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	if err := store.RegisterDevice(ctx, "test-device"); err != nil {
		t.Fatal(err)
	}
	credentialID, token, err := store.IssueDeviceToken(ctx, "test-device")
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecContext(ctx, `
				INSERT INTO launches (id, name, mission_name, rocket_id, status, net)
				SELECT 'test-launch', 'Test', 'Mission', r.id, s.id, '2099-01-01T00:00:00Z'
				FROM rockets r JOIN launch_statuses s ON s.name = 'SCHEDULED'
				WHERE r.name = 'Falcon' AND r.rocket_type = 'RT-002' LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		t.Fatalf("launch fixture: inserted %d rows: %v", count, err)
	}
	h := NewRouter(db)
	request := func(token, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/testlaunch/time", strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		name, token, body string
		want              int
	}{
		{"missing token", "", `{"time":120}`, http.StatusUnauthorized},
		{"invalid token", "invalid", `{"time":120}`, http.StatusUnauthorized},
		{"invalid body", token, `{`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := request(tc.token, tc.body); w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}

	before := time.Now().UTC().Add(120 * time.Second)
	if w := request(token, `{"time":120}`); w.Code != http.StatusNoContent {
		t.Fatalf("set test time: %d (%s)", w.Code, w.Body)
	}
	after := time.Now().UTC().Add(120 * time.Second)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/launches/next/compact", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("get compact launch: %d (%s)", w.Code, w.Body)
	}
	var launch compactLaunchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &launch); err != nil {
		t.Fatal(err)
	}
	net, err := time.Parse(time.RFC3339Nano, launch.Net)
	if err != nil || net.Before(before) || net.After(after) {
		t.Fatalf("test launch time = %q, want between %s and %s (parse error: %v)", launch.Net, before, after, err)
	}
	if err := store.RevokeDeviceCredential(ctx, "test-device", credentialID); err != nil {
		t.Fatal(err)
	}
	if w := request(token, `{"time":120}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked credential: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}
