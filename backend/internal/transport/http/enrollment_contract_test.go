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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestP256EnrollmentHTTPContract(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := newRouterWithDependencies(db, nil, remoteconfig.NewStore(db), "admin-secret", nil, true)
	post := func(path string, body any, admin bool, want int, result any) {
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
	post("/api/v1/enrollment/poll", pollRequest, false, http.StatusOK, &delivery)
	if delivery.State != "credentials_pending" || delivery.DeviceID == "" || delivery.API.Token == "" ||
		delivery.MQTT.SubscribeTopic != "launch/status" ||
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
}
