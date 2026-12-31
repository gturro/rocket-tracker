package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestAdminDeviceAndCredentialLifecycle(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	actions := remoteconfig.NewStore(db)
	if err := actions.Load(ctx); err != nil {
		t.Fatal(err)
	}
	handler := NewRouterWithActions(db, nil, actions, "admin-secret")
	request := func(method, path, body string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if authenticated {
			req.Header.Set("Authorization", "Bearer admin-secret")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	if response := request(http.MethodGet, "/api/v1/admin/devices", "", false); response.Code != http.StatusUnauthorized ||
		response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unauthorized list: status=%d cache=%q", response.Code, response.Header().Get("Cache-Control"))
	}
	deviceID := "device/雪?&= office"
	query := url.Values{"device_id": {deviceID}}.Encode()
	body, _ := json.Marshal(map[string]any{"id": deviceID, "display_name": "Office"})
	created := request(http.MethodPost, "/api/v1/admin/devices", string(body), true)
	if created.Code != http.StatusCreated {
		t.Fatalf("create: status=%d body=%s", created.Code, created.Body)
	}
	var device map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &device); err != nil {
		t.Fatal(err)
	}
	if device["id"] != deviceID || device["display_name"] != "Office" {
		t.Fatalf("created device = %#v", device)
	}
	for _, key := range []string{"created_at", "updated_at"} {
		if value, ok := device[key].(string); !ok {
			t.Fatalf("missing %s timestamp: %#v", key, device)
		} else if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
			t.Fatalf("invalid RFC 3339 %s timestamp %q: %v", key, value, err)
		}
	}
	duplicate := request(http.MethodPost, "/api/v1/admin/devices", string(body), true)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate create: status=%d body=%s", duplicate.Code, duplicate.Body)
	}

	if response := request(http.MethodPut, "/api/v1/admin/devices/brightness?"+query, `{"brightness":128}`, true); response.Code != http.StatusNoContent {
		t.Fatalf("queue brightness: status=%d body=%s", response.Code, response.Body)
	}
	if response := request(http.MethodGet, "/api/v1/admin/devices", "", true); response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"configuration_status":"assumed"`) ||
		!strings.Contains(response.Body.String(), `"brightness":128`) {
		t.Fatalf("admin saved configuration: status=%d body=%s", response.Code, response.Body)
	}
	credentialResponse := request(http.MethodPost, "/api/v1/admin/credentials?"+query, "", true)
	if credentialResponse.Code != http.StatusCreated {
		t.Fatalf("issue credential: status=%d body=%s", credentialResponse.Code, credentialResponse.Body)
	}
	var issued struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(credentialResponse.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	if issued.ID < 1 || issued.Token == "" || strings.Contains(credentialResponse.Body.String(), "token_hash") {
		t.Fatalf("invalid issued credential response: %s", credentialResponse.Body)
	}

	edited := request(http.MethodPatch, "/api/v1/admin/devices?"+query, `{"display_name":null}`, true)
	if edited.Code != http.StatusOK {
		t.Fatalf("clear device name: status=%d body=%s", edited.Code, edited.Body)
	}
	if !actions.Pending(deviceID) {
		t.Fatal("editing a device removed its pending action")
	}
	listed := request(http.MethodGet, "/api/v1/admin/credentials?"+query, "", true)
	var listedCredentials []struct {
		ID        int64   `json:"id"`
		CreatedAt string  `json:"created_at"`
		RevokedAt *string `json:"revoked_at"`
	}
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), "token_hash") {
		t.Fatalf("list credentials: status=%d body=%s", listed.Code, listed.Body)
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &listedCredentials); err != nil ||
		len(listedCredentials) != 1 || listedCredentials[0].ID != issued.ID || listedCredentials[0].RevokedAt != nil {
		t.Fatalf("unexpected credential metadata: %+v (error: %v)", listedCredentials, err)
	}
	credentialQuery := url.Values{
		"device_id":     {deviceID},
		"credential_id": {strconv.FormatInt(issued.ID, 10)},
	}
	revoked := request(http.MethodDelete, "/api/v1/admin/credentials?"+credentialQuery.Encode(), "", true)
	if revoked.Code != http.StatusNoContent {
		t.Fatalf("revoke credential: status=%d body=%s", revoked.Code, revoked.Body)
	}
	_, _, err = repository.New(db).IssueDeviceToken(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	revokeAll := request(http.MethodPost, "/api/v1/admin/credentials/revoke-all?"+query, "", true)
	if revokeAll.Code != http.StatusNoContent {
		t.Fatalf("revoke all credentials: status=%d body=%s", revokeAll.Code, revokeAll.Body)
	}

	deleted := request(http.MethodDelete, "/api/v1/admin/devices?"+query, "", true)
	if deleted.Code != http.StatusNoContent || actions.Pending(deviceID) {
		t.Fatalf("delete: status=%d body=%s pending=%v", deleted.Code, deleted.Body, actions.Pending(deviceID))
	}
	if err := repository.New(db).RegisterDevice(ctx, deviceID); err != nil {
		t.Fatal(err)
	}
	if actions.Pending(deviceID) {
		t.Fatal("recreated device inherited a stale pending action")
	}
	var credentialCount, actionCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_credentials WHERE device_id = ?`, deviceID).Scan(&credentialCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_device_actions WHERE device_id = ?`, deviceID).Scan(&actionCount); err != nil {
		t.Fatal(err)
	}
	if credentialCount != 0 || actionCount != 0 {
		t.Fatalf("delete left credential/action rows: credentials=%d actions=%d", credentialCount, actionCount)
	}
}

func TestAdminDeviceValidationAndActionStatus(t *testing.T) {
	db, err := database.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := NewRouterWithActions(db, nil, remoteconfig.NewStore(db), "admin-secret")
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer admin-secret")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	for _, body := range []string{
		`{"id":"bad","display_name":""}`,
		`{"id":"bad","display_name":"` + strings.Repeat("x", 121) + `"}`,
		`{"id":"bad","display_name":"name","unexpected":true}`,
		`{"id":"bad","display_name":null}` + strings.Repeat(" ", 16*1024),
	} {
		if response := request(http.MethodPost, "/api/v1/admin/devices", body); response.Code != http.StatusBadRequest {
			t.Errorf("invalid create %s: status=%d body=%s", body, response.Code, response.Body)
		}
	}
	query := url.Values{"device_id": {"missing"}}.Encode()
	if response := request(http.MethodPut, "/api/v1/admin/devices/brightness?"+query, `{"brightness":128}`); response.Code != http.StatusNotFound {
		t.Fatalf("missing action target: status=%d body=%s", response.Code, response.Body)
	}
	if response := request(http.MethodPut, "/api/v1/admin/devices/brightness?"+query, `{"brightness":256}`); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid brightness: status=%d body=%s", response.Code, response.Body)
	}
}
