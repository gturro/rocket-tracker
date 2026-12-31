package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type testInvitationMailer struct {
	links []string
	err   error
}

func (m *testInvitationMailer) SendInvitation(_ context.Context, _ string, link string) error {
	m.links = append(m.links, link)
	return m.err
}

func (m *testInvitationMailer) InvitationLink(id, secret string) string {
	return "https://dashboard.test/dashboard/invitations/accept#invitation_id=" + id + "&secret=" + secret
}

func TestCustomerRoutesEnforceOwnershipRoleCSRFAndOrigin(t *testing.T) {
	t.Setenv("DASHBOARD_PUBLIC_ORIGIN", "https://dashboard.test")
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
	for _, id := range []string{"owned-device", "another-device"} {
		if err := actions.CreateDevice(ctx, id, nil); err != nil {
			t.Fatal(err)
		}
	}
	store := repository.New(db)
	owner, err := store.CreateAdminOrCustomer(ctx, "owner@example.com", "customer-password-long", "customer")
	if err != nil {
		t.Fatal(err)
	}
	ownerSession, _, err := store.SignIn(ctx, owner.Email, "customer-password-long")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO device_ownership(device_id,owner_user_id,claimed_at,updated_at)
		VALUES(?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, "owned-device", owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := store.CreateAdminOrCustomer(ctx, "admin@example.com", "admin-password-long", "admin")
	if err != nil {
		t.Fatal(err)
	}
	adminSession, _, err := store.SignIn(ctx, admin.Email, "admin-password-long")
	if err != nil {
		t.Fatal(err)
	}

	handler := newRouterWithDependencies(db, nil, actions, "admin-secret", nil, false, nil)
	signIn := httptest.NewRequest(http.MethodPost, "/api/v1/customer/auth/sign-in",
		strings.NewReader(`{"email":"admin@example.com","password":"admin-password-long"}`))
	signIn.Header.Set("Origin", "https://dashboard.test")
	signInResponse := httptest.NewRecorder()
	handler.ServeHTTP(signInResponse, signIn)
	if signInResponse.Code != http.StatusUnauthorized || len(signInResponse.Result().Cookies()) != 0 {
		t.Fatalf("administrator signed in through customer endpoint: status=%d cookies=%v body=%s",
			signInResponse.Code, signInResponse.Result().Cookies(), signInResponse.Body)
	}

	request := func(method, path, body, token, csrf, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "customer_session", Value: token})
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	anonymousClaim := request(http.MethodPost, "/api/v1/customer/claims", `{"code":"ABC-234"}`,
		"", ownerSession.CSRFToken, "https://dashboard.test")
	if anonymousClaim.Code != http.StatusForbidden {
		t.Fatalf("disabled enrollment leaked to anonymous caller: status=%d body=%s", anonymousClaim.Code, anonymousClaim.Body)
	}

	listed := request(http.MethodGet, "/api/v1/customer/devices", "", ownerSession.Token, "", "")
	if listed.Code != http.StatusOK || listed.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("customer device list: status=%d cache=%q body=%s", listed.Code, listed.Header().Get("Cache-Control"), listed.Body)
	}
	var devices struct {
		Devices []struct {
			ID              string `json:"id"`
			EnrollmentState string `json:"enrollment_state"`
			Configuration   struct {
				Brightness int `json:"brightness"`
			} `json:"configuration"`
			ConfigurationStatus string `json:"configuration_status"`
		} `json:"devices"`
		PollInterval int `json:"poll_interval_seconds"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &devices); err != nil {
		t.Fatal(err)
	}
	if len(devices.Devices) != 1 || devices.Devices[0].ID != "owned-device" || devices.PollInterval != 5 ||
		devices.Devices[0].Configuration.Brightness != 128 || devices.Devices[0].ConfigurationStatus != "assumed" {
		t.Fatalf("customer saw non-owned device or invalid polling data: %+v", devices)
	}

	query := url.Values{"device_id": {"owned-device"}}.Encode()
	initial := request(http.MethodGet, "/api/v1/customer/devices/initial-config?"+query, "", ownerSession.Token, "", "")
	if initial.Code != http.StatusOK || initial.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(initial.Body.String(), `"status":"assumed"`) ||
		!strings.Contains(initial.Body.String(), `"brightness":128`) {
		t.Fatalf("owned initial configuration: status=%d body=%s", initial.Code, initial.Body)
	}
	otherInitial := request(http.MethodGet, "/api/v1/customer/devices/initial-config?device_id=another-device", "", ownerSession.Token, "", "")
	if otherInitial.Code != http.StatusNotFound {
		t.Fatalf("cross-owner initial configuration: status=%d body=%s", otherInitial.Code, otherInitial.Body)
	}
	anonymousInitial := request(http.MethodGet, "/api/v1/customer/devices/initial-config?"+query, "", "", "", "")
	if anonymousInitial.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous initial configuration: status=%d", anonymousInitial.Code)
	}
	renamed := request(http.MethodPatch, "/api/v1/customer/devices?"+query, `{"display_name":"Desk"}`,
		ownerSession.Token, ownerSession.CSRFToken, "https://dashboard.test")
	if renamed.Code != http.StatusOK || !strings.Contains(renamed.Body.String(), `"display_name":"Desk"`) {
		t.Fatalf("owner rename: status=%d body=%s", renamed.Code, renamed.Body)
	}
	queued := request(http.MethodPut, "/api/v1/customer/devices/brightness?"+query, `{"brightness":255}`,
		ownerSession.Token, ownerSession.CSRFToken, "https://dashboard.test")
	if queued.Code != http.StatusNoContent || !actions.Pending("owned-device") {
		t.Fatalf("owner action: status=%d pending=%v body=%s", queued.Code, actions.Pending("owned-device"), queued.Body)
	}
	wifiConfig := `{"wifi":{"ssid":"Rocket WiFi","password":"new-password"}}`
	queuedConfig := request(http.MethodPut, "/api/v1/customer/devices/config?"+query, wifiConfig,
		ownerSession.Token, ownerSession.CSRFToken, "https://dashboard.test")
	if queuedConfig.Code != http.StatusNoContent || !actions.Pending("owned-device") {
		t.Fatalf("owner config action: status=%d pending=%v body=%s",
			queuedConfig.Code, actions.Pending("owned-device"), queuedConfig.Body)
	}
	saved := request(http.MethodGet, "/api/v1/customer/devices", "", ownerSession.Token, "", "")
	if saved.Code != http.StatusOK || !strings.Contains(saved.Body.String(), `"brightness":255`) ||
		!strings.Contains(saved.Body.String(), `"ssid":"Rocket WiFi"`) || strings.Contains(saved.Body.String(), "new-password") ||
		strings.Contains(saved.Body.String(), `"password"`) || !strings.Contains(saved.Body.String(), `"configuration_status":"assumed"`) {
		t.Fatalf("saved configuration: status=%d body=%s", saved.Code, saved.Body)
	}
	initial = request(http.MethodGet, "/api/v1/customer/devices/initial-config?"+query, "", ownerSession.Token, "", "")
	if initial.Code != http.StatusOK || !strings.Contains(initial.Body.String(), `"brightness":128`) ||
		strings.Contains(initial.Body.String(), `"wifi"`) {
		t.Fatalf("initial template changed: status=%d body=%s", initial.Code, initial.Body)
	}
	consumedConfig, ok, err := actions.Consume(ctx, "owned-device")
	if err != nil || !ok || string(consumedConfig) != `{"brightness":255}` || !actions.Pending("owned-device") {
		t.Fatalf("owner brightness payload = %s, ok=%v, err=%v", consumedConfig, ok, err)
	}
	consumedConfig, ok, err = actions.Consume(ctx, "owned-device")
	if err != nil || !ok || string(consumedConfig) != wifiConfig {
		t.Fatalf("owner config payload = %s, ok=%v, err=%v", consumedConfig, ok, err)
	}
	refreshedDevices := request(http.MethodGet, "/api/v1/customer/devices", "", ownerSession.Token, "", "")
	if !strings.Contains(refreshedDevices.Body.String(), `"brightness":255`) ||
		!strings.Contains(refreshedDevices.Body.String(), `"ssid":"Rocket WiFi"`) {
		t.Fatalf("saved settings lost after consumption: %s", refreshedDevices.Body)
	}
	resetThroughConfig := request(http.MethodPut, "/api/v1/customer/devices/config?"+query, `{"resetNvs":true}`,
		ownerSession.Token, ownerSession.CSRFToken, "https://dashboard.test")
	if resetThroughConfig.Code != http.StatusBadRequest || actions.Pending("owned-device") {
		t.Fatalf("prohibited action accepted: status=%d pending=%v body=%s",
			resetThroughConfig.Code, actions.Pending("owned-device"), resetThroughConfig.Body)
	}

	otherQuery := url.Values{"device_id": {"another-device"}}.Encode()
	otherAction := request(http.MethodPut, "/api/v1/customer/devices/brightness?"+otherQuery, `{"brightness":1}`,
		ownerSession.Token, ownerSession.CSRFToken, "https://dashboard.test")
	if otherAction.Code != http.StatusNotFound || actions.Pending("another-device") {
		t.Fatalf("cross-owner action: status=%d pending=%v", otherAction.Code, actions.Pending("another-device"))
	}
	otherRename := request(http.MethodPatch, "/api/v1/customer/devices?"+otherQuery, `{"display_name":"stolen"}`,
		ownerSession.Token, ownerSession.CSRFToken, "https://dashboard.test")
	if otherRename.Code != http.StatusNotFound {
		t.Fatalf("cross-owner rename: status=%d body=%s", otherRename.Code, otherRename.Body)
	}
	if response := request(http.MethodPut, "/api/v1/customer/devices/brightness?"+query, `{"brightness":2}`,
		ownerSession.Token, ownerSession.CSRFToken, ""); response.Code != http.StatusForbidden {
		t.Fatalf("mutation without Origin: status=%d", response.Code)
	}
	if response := request(http.MethodPut, "/api/v1/customer/devices/brightness?"+query, `{"brightness":2}`,
		ownerSession.Token, ownerSession.CSRFToken, "https://evil.test"); response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin mutation: status=%d", response.Code)
	}

	refreshed := request(http.MethodGet, "/api/v1/customer/auth/session", "", ownerSession.Token, "", "")
	if refreshed.Code != http.StatusOK {
		t.Fatalf("customer session refresh: status=%d body=%s", refreshed.Code, refreshed.Body)
	}
	var sessionResponse struct {
		User struct {
			Role string `json:"role"`
		} `json:"user"`
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(refreshed.Body.Bytes(), &sessionResponse); err != nil ||
		sessionResponse.User.Role != "customer" || sessionResponse.CSRF == "" || sessionResponse.CSRF == ownerSession.CSRFToken {
		t.Fatalf("invalid refreshed customer session: %+v (error %v)", sessionResponse, err)
	}
	if response := request(http.MethodPost, "/api/v1/customer/auth/sign-out", "", adminSession.Token,
		adminSession.CSRFToken, "https://dashboard.test"); response.Code != http.StatusForbidden {
		t.Fatalf("admin cookie crossed into customer route: status=%d", response.Code)
	}
	if response := request(http.MethodGet, "/api/v1/admin/devices", "", ownerSession.Token, "", ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("customer cookie crossed into admin route: status=%d", response.Code)
	}
	features := request(http.MethodGet, "/api/v1/customer/features", "", ownerSession.Token, "", "")
	if features.Code != http.StatusOK || !strings.Contains(features.Body.String(), `"enrollment_enabled":false`) {
		t.Fatalf("disabled enrollment feature: status=%d body=%s", features.Code, features.Body)
	}
	reset := request(http.MethodPost, "/api/v1/customer/devices/reset-nvs?"+query, "", ownerSession.Token,
		sessionResponse.CSRF, "https://dashboard.test")
	if reset.Code != http.StatusNotFound {
		t.Fatalf("removed endpoint: status=%d body=%s", reset.Code, reset.Body)
	}
	loggedOut := request(http.MethodPost, "/api/v1/customer/auth/sign-out", "", ownerSession.Token,
		sessionResponse.CSRF, "https://dashboard.test")
	if loggedOut.Code != http.StatusNoContent {
		t.Fatalf("customer sign-out: status=%d body=%s", loggedOut.Code, loggedOut.Body)
	}
	if response := request(http.MethodGet, "/api/v1/customer/devices", "", ownerSession.Token, "", ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("revoked customer session remained active: status=%d", response.Code)
	}
}

func TestInvitationEmailDeliveryNeverReturnsSecretAndTracksFailures(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mailer := &testInvitationMailer{}
	handler := newRouterWithDependencies(db, nil, remoteconfig.NewStore(db), "admin-secret", mailer, false, nil)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer admin-secret")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	created := request(http.MethodPost, "/api/v1/admin/invitations", `{"email":"new@example.com"}`)
	if created.Code != http.StatusCreated || strings.Contains(created.Body.String(), "secret") ||
		len(mailer.links) != 1 || !strings.Contains(mailer.links[0], "#invitation_id=") {
		t.Fatalf("invitation create: status=%d body=%s links=%v", created.Code, created.Body, mailer.links)
	}
	var createdResult struct {
		ID    string `json:"invitation_id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &createdResult); err != nil ||
		createdResult.ID == "" || createdResult.State != "pending" {
		t.Fatalf("invalid invitation response: %+v (%v)", createdResult, err)
	}
	listed := request(http.MethodGet, "/api/v1/admin/invitations", "")
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), "verifier_hash") ||
		!strings.Contains(listed.Body.String(), `"state":"pending"`) {
		t.Fatalf("invitation list exposed secrets or invalid state: status=%d body=%s", listed.Code, listed.Body)
	}
	query := url.Values{"invitation_id": {createdResult.ID}}.Encode()
	resent := request(http.MethodPost, "/api/v1/admin/invitations/resend?"+query, "")
	if resent.Code != http.StatusOK || len(mailer.links) != 2 || mailer.links[0] == mailer.links[1] {
		t.Fatalf("invitation resend: status=%d links=%v body=%s", resent.Code, mailer.links, resent.Body)
	}
	revoked := request(http.MethodDelete, "/api/v1/admin/invitations?"+query, "")
	if revoked.Code != http.StatusNoContent {
		t.Fatalf("invitation revoke: status=%d body=%s", revoked.Code, revoked.Body)
	}
	listed = request(http.MethodGet, "/api/v1/admin/invitations", "")
	if !strings.Contains(listed.Body.String(), `"state":"revoked"`) {
		t.Fatalf("revoked state not reported: %s", listed.Body)
	}

	failedMailer := &testInvitationMailer{err: errors.New("Resend secret must not be exposed")}
	failedHandler := newRouterWithDependencies(db, nil, remoteconfig.NewStore(db), "admin-secret", failedMailer, false, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/invitations", strings.NewReader(`{"email":"failed@example.com"}`))
	req.Header.Set("Authorization", "Bearer admin-secret")
	failed := httptest.NewRecorder()
	failedHandler.ServeHTTP(failed, req)
	if failed.Code != http.StatusBadGateway || strings.Contains(failed.Body.String(), "secret") ||
		strings.Contains(failed.Body.String(), "Resend") {
		t.Fatalf("email failure was not sanitized: status=%d body=%s", failed.Code, failed.Body)
	}
	listed = request(http.MethodGet, "/api/v1/admin/invitations", "")
	if !strings.Contains(listed.Body.String(), `"state":"failed_to_send"`) {
		t.Fatalf("failed delivery state not reported: %s", listed.Body)
	}
}

func TestEnrollmentRuntimeRequiresExplicitBrokerAndEscrowReadiness(t *testing.T) {
	t.Setenv("ENROLLMENT_ENABLED", "true")
	t.Setenv("BROKER_PROVISIONING_READY", "false")
	t.Setenv("ENROLLMENT_ESCROW_KEY", strings.Repeat("A", 43))
	if enrollmentRuntimeReady() {
		t.Fatal("enrollment enabled without verified broker provisioning")
	}
	t.Setenv("BROKER_PROVISIONING_READY", "true")
	t.Setenv("ENROLLMENT_ESCROW_KEY", "")
	if enrollmentRuntimeReady() {
		t.Fatal("enrollment enabled without a persistent escrow key")
	}
	t.Setenv("ENROLLMENT_ESCROW_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	if !enrollmentRuntimeReady() {
		t.Fatal("valid explicit enrollment dependencies were rejected")
	}
}
