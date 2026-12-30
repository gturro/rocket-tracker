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

func (b *acceptingBrokerLifecycle) WaitForEnrollment(_ context.Context, _, state string) error {
	if state == "pending" && b.failPending {
		return errors.New("simulated broker outage")
	}
	return nil
}

func (*acceptingBrokerLifecycle) WaitForDeviceRevocation(context.Context, string) error  { return nil }
func (*acceptingBrokerLifecycle) WaitForReleaseRevocation(context.Context, string) error { return nil }
func (*acceptingBrokerLifecycle) RevokeDevice(context.Context, string) error             { return nil }
