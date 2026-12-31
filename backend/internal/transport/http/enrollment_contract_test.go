package http

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestP256EnrollmentHTTPContract(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("DASHBOARD_PUBLIC_ORIGIN", "https://dashboard.test")
	t.Setenv("DEVICE_RELEASE_ENABLED", "true")
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	broker := &acceptingBrokerLifecycle{}
	handler := newRouterWithDependencies(db, nil, remoteconfig.NewStore(db), "admin-secret", nil, true, broker)
	post := func(path string, body any, admin bool, want int, result any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		if admin {
			req.Header.Set("Authorization", "Bearer admin-secret")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("%s: got %d, want %d: %s", path, response.Code, want, response.Body)
		}
		if result != nil {
			if err := json.Unmarshal(response.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
		return response
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := base64.RawURLEncoding.EncodeToString(elliptic.Marshal(elliptic.P256(), key.X, key.Y))
	factoryID := `factory-"device`
	post("/api/v1/admin/factory-devices", map[string]string{"factory_id": factoryID, "public_key": publicKey}, true, http.StatusCreated, nil)
	post("/api/v1/admin/factory-devices", map[string]string{"factory_id": "bad", "public_key": base64.RawURLEncoding.EncodeToString(make([]byte, 65))}, true, http.StatusBadRequest, nil)

	var challenge struct {
		ID       string `json:"challenge_id"`
		Nonce    string `json:"nonce"`
		Protocol string `json:"protocol"`
	}
	post("/api/v1/enrollment/challenge", map[string]string{"factory_id": factoryID}, false, http.StatusCreated, &challenge)
	if challenge.ID == "" || challenge.Nonce == "" || challenge.Protocol != "2" {
		t.Fatalf("invalid challenge: %+v", challenge)
	}
	verifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	message := "enrollment-v2\n" + factoryID + "\n" + challenge.ID + "\n" + challenge.Nonce + "\nenroll\n2\n" + verifier
	digest := sha256.Sum256([]byte(message))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	startRequest := map[string]string{
		"factory_id": factoryID, "challenge_id": challenge.ID, "nonce": challenge.Nonce,
		"action": "enroll", "protocol": "2", "verifier": verifier,
		"signature": base64.RawURLEncoding.EncodeToString(signature),
	}
	var start struct {
		ID       string `json:"enrollment_id"`
		Code     string `json:"code"`
		Expires  int    `json:"expires_in_seconds"`
		Interval int    `json:"poll_interval_seconds"`
	}
	post("/api/v1/enrollment/start", startRequest, false, http.StatusCreated, &start)
	if start.ID == "" || start.Code == "" || start.Expires < 1 || start.Expires > 900 || start.Interval != 5 {
		t.Fatalf("invalid start: %+v", start)
	}
	post("/api/v1/enrollment/start", startRequest, false, http.StatusConflict, nil)
	pollRequest := map[string]string{"enrollment_id": start.ID, "verifier": verifier}
	var pending struct {
		State string `json:"state"`
	}
	post("/api/v1/enrollment/poll", pollRequest, false, http.StatusOK, &pending)
	if pending.State != "pending" {
		t.Fatalf("pending state: %+v", pending)
	}

	store := repository.New(db)
	user, err := store.CreateAdminOrCustomer(ctx, "enrollment@example.com", "password-at-least-twelve", "customer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEnrollment(ctx, start.Code, user.ID, false); err != nil {
		t.Fatal(err)
	}
	var delivery struct {
		State    string `json:"state"`
		DeviceID string `json:"device_id"`
		API      struct {
			Token string `json:"token"`
		} `json:"api"`
		MQTT struct {
			Username       string `json:"username"`
			Password       string `json:"password"`
			SubscribeTopic string `json:"subscribe_topic"`
		} `json:"mqtt"`
	}
	broker.failPending = true
	for range 2 {
		blockedDelivery := post("/api/v1/enrollment/poll", pollRequest, false, http.StatusServiceUnavailable, nil)
		if strings.Contains(blockedDelivery.Body.String(), "token") || strings.Contains(blockedDelivery.Body.String(), "password") {
			t.Fatalf("poll disclosed credentials before broker provisioning: %s", blockedDelivery.Body)
		}
	}
	broker.failPending = false
	post("/api/v1/enrollment/poll", pollRequest, false, http.StatusOK, &delivery)
	if delivery.State != "credentials_pending" || delivery.DeviceID == "" || delivery.API.Token == "" ||
		delivery.MQTT.SubscribeTopic != "launch/status/#" ||
		delivery.MQTT.Username == "" || delivery.MQTT.Password == "" {
		t.Fatalf("invalid credential delivery: %+v", delivery)
	}

	var retryDelivery struct {
		API struct {
			Token string `json:"token"`
		} `json:"api"`
		MQTT struct {
			SubscribeTopic string `json:"subscribe_topic"`
		} `json:"mqtt"`
	}
	post("/api/v1/enrollment/poll", pollRequest, false, http.StatusOK, &retryDelivery)
	if retryDelivery.API.Token != delivery.API.Token || retryDelivery.MQTT.SubscribeTopic != delivery.MQTT.SubscribeTopic {
		t.Fatal("poll retry returned different credentials")
	}
	ack := map[string]any{"enrollment_id": start.ID, "verifier": verifier, "api": map[string]string{"token": delivery.API.Token}}
	var expires string
	if err := db.QueryRowContext(ctx, `SELECT expires_at FROM enrollments WHERE id=?`, start.ID).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, start.ID); err != nil {
		t.Fatal(err)
	}
	post("/api/v1/enrollment/ack", ack, false, http.StatusGone, nil)
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at=? WHERE id=?`, expires, start.ID); err != nil {
		t.Fatal(err)
	}
	var result struct {
		State string `json:"state"`
	}
	post("/api/v1/enrollment/ack", ack, false, http.StatusOK, &result)
	if result.State != "active" {
		t.Fatalf("ack state: %+v", result)
	}
	post("/api/v1/enrollment/ack", ack, false, http.StatusOK, &result)
	session, _, err := store.SignInCustomer(ctx, "enrollment@example.com", "password-at-least-twelve")
	if err != nil {
		t.Fatal(err)
	}
	releaseRequest := httptest.NewRequest(http.MethodPost, "/api/v1/customer/devices/release?device_id="+delivery.DeviceID, nil)
	releaseRequest.AddCookie(&http.Cookie{Name: "customer_session", Value: session.Token})
	releaseRequest.Header.Set("Origin", "https://dashboard.test")
	releaseRequest.Header.Set("X-CSRF-Token", session.CSRFToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, releaseRequest)
	if response.Code != http.StatusAccepted {
		t.Fatalf("release request: %d %s", response.Code, response.Body)
	}
	var release struct {
		ID string `json:"release_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &release); err != nil || release.ID == "" {
		t.Fatalf("release response: %+v, %v", release, err)
	}
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/devices/config", nil)
		req.Header.Set("Authorization", "Bearer "+delivery.API.Token)
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusOK || response.Body.String() != "{\"releaseCredentials\":\""+release.ID+"\"}\n" {
			t.Fatalf("release config: %d %s", response.Code, response.Body)
		}
	}

	post("/api/v1/enrollment/challenge", map[string]string{"factory_id": factoryID}, false, http.StatusCreated, &challenge)
	digest = sha256.Sum256([]byte("release-v1\n" + factoryID + "\n" + release.ID + "\n" + challenge.ID + "\n" + challenge.Nonce))
	r, s, err = ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	post("/api/v1/enrollment/release/ack", map[string]string{
		"factory_id": factoryID, "release_id": release.ID, "challenge_id": challenge.ID,
		"nonce": challenge.Nonce, "signature": base64.RawURLEncoding.EncodeToString(signature),
	}, false, http.StatusNoContent, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/devices/config", nil)
	req.Header.Set("Authorization", "Bearer "+delivery.API.Token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("released credential: %d %s", response.Code, response.Body)
	}
}

type acceptingBrokerLifecycle struct {
	failPending bool
}

func TestAdminCancelEnrollmentHTTP(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const factoryID = "http-cancel"
	deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, elliptic.Marshal(elliptic.P256(), key.X, key.Y))
	if err != nil {
		t.Fatal(err)
	}
	challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	digest := sha256.Sum256([]byte("enrollment-v2\n" + factoryID + "\n" + challenge + "\n" + nonce + "\nenroll\n2\n" + verifier))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	enrollment, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier, signature)
	if err != nil {
		t.Fatal(err)
	}
	handler := newRouterWithDependencies(db, nil, nil, "admin-secret", nil, true, &acceptingBrokerLifecycle{})
	cancel := func(path, token, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("cancel: got %d want %d: %s", response.Code, want, response.Body)
		}
	}
	path := "/api/v1/admin/devices/enrollment/cancel?device_id=" + deviceID
	cancel(path, "", "", http.StatusUnauthorized)
	cancel("/api/v1/admin/devices/enrollment/cancel", "admin-secret", "", http.StatusBadRequest)
	cancel(path, "admin-secret", "{}", http.StatusBadRequest)
	cancel(path, "admin-secret", "", http.StatusNoContent)
	cancel(path, "admin-secret", "", http.StatusNotFound)
	body, err := json.Marshal(map[string]string{"enrollment_id": enrollment.EnrollmentID, "verifier": verifier})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/enrollment/poll", bytes.NewReader(body)))
	if response.Code != http.StatusGone {
		t.Fatalf("poll after cancellation: %d %s", response.Code, response.Body)
	}
}

func TestAdminAndOwnerDeviceReleaseHTTP(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("DASHBOARD_PUBLIC_ORIGIN", "https://dashboard.test")
	t.Setenv("DEVICE_RELEASE_ENABLED", "true")
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	owner, err := store.CreateAdminOrCustomer(ctx, "release-owner@example.com", "password-at-least-twelve", "customer")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateAdminOrCustomer(ctx, "release-other@example.com", "password-at-least-twelve", "customer")
	if err != nil {
		t.Fatal(err)
	}
	ownerSession, _, err := store.SignInCustomer(ctx, owner.Email, "password-at-least-twelve")
	if err != nil {
		t.Fatal(err)
	}
	otherSession, _, err := store.SignInCustomer(ctx, other.Email, "password-at-least-twelve")
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const factoryID = "admin-release"
	deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, elliptic.Marshal(elliptic.P256(), key.X, key.Y))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_ownership(device_id,owner_user_id,claimed_at,updated_at)
		VALUES(?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, deviceID, owner.ID); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueDeviceToken(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO broker_credentials(device_id,username,password_hash,state,created_at,sync_generation,synced_generation)
		VALUES(?,'release-client',zeroblob(32),'active',CURRENT_TIMESTAMP,1,1)`, deviceID); err != nil {
		t.Fatal(err)
	}
	handler := newRouterWithDependencies(db, nil, remoteconfig.NewStore(db), "admin-secret", nil, true, &acceptingBrokerLifecycle{})
	request := func(method, path, body, bearer string, session *repository.CustomerSession) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if session != nil {
			req.AddCookie(&http.Cookie{Name: "customer_session", Value: session.Token})
			req.Header.Set("X-CSRF-Token", session.CSRFToken)
			req.Header.Set("Origin", "https://dashboard.test")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	adminPath := "/api/v1/admin/devices/release?device_id=" + deviceID
	customerPath := "/api/v1/customer/devices/release?device_id=" + deviceID
	if response := request(http.MethodPost, adminPath, "", "", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous admin release: %d", response.Code)
	}
	if response := request(http.MethodPost, customerPath, "", "", otherSession); response.Code != http.StatusNotFound {
		t.Fatalf("other customer release: %d %s", response.Code, response.Body)
	}
	if response := request(http.MethodPost, customerPath, "", "", nil); response.Code != http.StatusForbidden {
		t.Fatalf("anonymous customer release: %d", response.Code)
	}
	if response := request(http.MethodPost, adminPath, "{}", "admin-secret", nil); response.Code != http.StatusBadRequest {
		t.Fatalf("admin release with body: %d", response.Code)
	}
	if response := request(http.MethodPost, "/api/v1/admin/devices/release?device_id=missing", "", "admin-secret", nil); response.Code != http.StatusNotFound {
		t.Fatalf("unknown admin release: %d", response.Code)
	}
	if err := store.RegisterDevice(ctx, "legacy-release"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_ownership(device_id,owner_user_id,claimed_at,updated_at)
		VALUES('legacy-release',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, other.ID); err != nil {
		t.Fatal(err)
	}
	if response := request(http.MethodPost, "/api/v1/admin/devices/release?device_id=legacy-release", "", "admin-secret", nil); response.Code != http.StatusConflict {
		t.Fatalf("release without factory identity: %d %s", response.Code, response.Body)
	}
	if response := request(http.MethodPost, "/api/v1/customer/devices/release?device_id=legacy-release", "", "", otherSession); response.Code != http.StatusConflict {
		t.Fatalf("owner release without factory identity: %d %s", response.Code, response.Body)
	}
	unownedID, err := store.RegisterFactoryDevice(ctx, "http-unowned-release", elliptic.Marshal(elliptic.P256(), key.X, key.Y))
	if err != nil {
		t.Fatal(err)
	}
	unownedPath := "/api/v1/admin/devices/release?device_id=" + unownedID
	if response := request(http.MethodPost, unownedPath, "", "admin-secret", nil); response.Code != http.StatusConflict {
		t.Fatalf("release without active credential: %d %s", response.Code, response.Body)
	}
	_, unownedToken, err := store.IssueDeviceToken(ctx, unownedID)
	if err != nil {
		t.Fatal(err)
	}
	if response := request(http.MethodPost, "/api/v1/customer/devices/release?device_id="+unownedID, "", "", otherSession); response.Code != http.StatusNotFound {
		t.Fatalf("customer release of unowned device: %d", response.Code)
	}
	unownedResponse := request(http.MethodPost, unownedPath, "", "admin-secret", nil)
	var unownedRelease struct {
		ID string `json:"release_id"`
	}
	if unownedResponse.Code != http.StatusAccepted || json.Unmarshal(unownedResponse.Body.Bytes(), &unownedRelease) != nil || unownedRelease.ID == "" {
		t.Fatalf("unowned admin release: %d %s", unownedResponse.Code, unownedResponse.Body)
	}
	unownedConfig := request(http.MethodGet, "/api/v1/devices/config", "", unownedToken, nil)
	if unownedConfig.Code != http.StatusOK || unownedConfig.Body.String() != "{\"releaseCredentials\":\""+unownedRelease.ID+"\"}\n" {
		t.Fatalf("unowned release config: %d %s", unownedConfig.Code, unownedConfig.Body)
	}
	t.Setenv("DEVICE_RELEASE_ENABLED", "false")
	if response := request(http.MethodPost, adminPath, "", "admin-secret", nil); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled admin release: %d", response.Code)
	}
	t.Setenv("DEVICE_RELEASE_ENABLED", "true")
	response := request(http.MethodPost, adminPath, "", "admin-secret", nil)
	if response.Code != http.StatusAccepted {
		t.Fatalf("admin release: %d %s", response.Code, response.Body)
	}
	var release struct {
		ID    string `json:"release_id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &release); err != nil || release.ID == "" || release.State != "pending" {
		t.Fatalf("release response: %+v, %v", release, err)
	}
	response = request(http.MethodPost, customerPath, "", "", ownerSession)
	var ownerRelease struct {
		ID string `json:"release_id"`
	}
	if response.Code != http.StatusAccepted || json.Unmarshal(response.Body.Bytes(), &ownerRelease) != nil || ownerRelease.ID != release.ID {
		t.Fatalf("owner release retry: %d %s", response.Code, response.Body)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, token); err != nil {
		t.Fatalf("pending release revoked credential: %v", err)
	}
	devices, err := store.ListOwnedDevices(ctx, owner.ID)
	if err != nil || len(devices) != 1 {
		t.Fatalf("pending release removed ownership: %+v %v", devices, err)
	}
	response = request(http.MethodGet, "/api/v1/devices/config", "", token, nil)
	if response.Code != http.StatusOK || response.Body.String() != "{\"releaseCredentials\":\""+release.ID+"\"}\n" {
		t.Fatalf("release config: %d %s", response.Code, response.Body)
	}
	challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("release-v1\n" + factoryID + "\n" + release.ID + "\n" + challenge + "\n" + nonce))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	body, err := json.Marshal(map[string]string{
		"factory_id": factoryID, "release_id": release.ID, "challenge_id": challenge,
		"nonce": nonce, "signature": base64.RawURLEncoding.EncodeToString(signature),
	})
	if err != nil {
		t.Fatal(err)
	}
	response = request(http.MethodPost, "/api/v1/enrollment/release/ack", string(body), "", nil)
	if response.Code != http.StatusNoContent {
		t.Fatalf("release acknowledgment: %d %s", response.Code, response.Body)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, token); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("released credential: %v", err)
	}
	devices, err = store.ListOwnedDevices(ctx, owner.ID)
	if err != nil || len(devices) != 0 {
		t.Fatalf("ownership after release: %+v %v", devices, err)
	}
	var state string
	var generation, synced int
	if err := db.QueryRowContext(ctx, `SELECT state,sync_generation,synced_generation FROM broker_credentials WHERE username='release-client'`).
		Scan(&state, &generation, &synced); err != nil || state != "revoked" || generation <= synced {
		t.Fatalf("broker revocation: %s %d %d %v", state, generation, synced, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE broker_credentials SET synced_generation=sync_generation WHERE username='release-client'`); err != nil {
		t.Fatal(err)
	}
	challenge, nonce, err = store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	digest = sha256.Sum256([]byte("enrollment-v2\n" + factoryID + "\n" + challenge + "\n" + nonce + "\nenroll\n2\n" + verifier))
	r, s, err = ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	enrollment, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier, signature)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEnrollment(ctx, enrollment.Code, other.ID, false); err != nil {
		t.Fatalf("new owner claim after release: %v", err)
	}
	_, delivery, err := store.PollEnrollment(ctx, enrollment.EnrollmentID, verifier)
	if err != nil || delivery == nil {
		t.Fatalf("new enrollment delivery: %v", err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, enrollment.EnrollmentID, verifier, delivery.API.Token); err != nil {
		t.Fatal(err)
	}
	if response := request(http.MethodPost, customerPath, "", "", ownerSession); response.Code != http.StatusNotFound {
		t.Fatalf("former owner release: %d", response.Code)
	}
	response = request(http.MethodPost, customerPath, "", "", otherSession)
	var newRelease struct {
		ID string `json:"release_id"`
	}
	if response.Code != http.StatusAccepted || json.Unmarshal(response.Body.Bytes(), &newRelease) != nil || newRelease.ID == "" || newRelease.ID == release.ID {
		t.Fatalf("new owner release: %d %s", response.Code, response.Body)
	}
	response = request(http.MethodPost, adminPath, "", "admin-secret", nil)
	var adminRetry struct {
		ID string `json:"release_id"`
	}
	if response.Code != http.StatusAccepted || json.Unmarshal(response.Body.Bytes(), &adminRetry) != nil || adminRetry.ID != newRelease.ID {
		t.Fatalf("admin retry after owner release: %d %s", response.Code, response.Body)
	}
}

func (b *acceptingBrokerLifecycle) WaitForEnrollment(_ context.Context, _, state string) error {
	if state == "pending" && b.failPending {
		return errors.New("simulated broker outage")
	}
	return nil
}

func (*acceptingBrokerLifecycle) WaitForDeviceRevocation(context.Context, string) error  { return nil }
func (*acceptingBrokerLifecycle) WaitForReleaseRevocation(context.Context, string) error { return nil }
func (*acceptingBrokerLifecycle) RevokeDevice(context.Context, string) error             { return nil }
