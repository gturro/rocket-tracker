package repository

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
)

func TestEnrollmentEndToEnd(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	factoryID := "factory-test"
	publicKey := elliptic.Marshal(elliptic.P256(), privateKey.X, privateKey.Y)
	deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := store.InitialDeviceConfiguration(ctx, deviceID)
	if err != nil || initial == nil || initial.Status != "assumed" {
		t.Fatalf("factory device initial configuration: %+v, %v", initial, err)
	}
	challengeID, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		t.Fatal(err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	signature := signEnrollment(t, privateKey, factoryID, challengeID, nonce, verifier)
	otherVerifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	wrongKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrongSignature := signEnrollment(t, wrongKey, factoryID, challengeID, nonce, verifier)
	if _, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "2", verifier, wrongSignature); err != ErrNotFound {
		t.Fatalf("wrong factory key: %v", err)
	}
	if _, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "1", verifier, signature); err == nil {
		t.Fatal("accepted obsolete protocol")
	}
	if _, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "2", otherVerifier, signature); err != ErrNotFound {
		t.Fatalf("substituted verifier: %v", err)
	}
	start, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "2", verifier, signature)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "2", verifier, signature); err != ErrConflict {
		t.Fatalf("replayed challenge: %v", err)
	}
	if start.Code == "" {
		t.Fatal("start did not return a code")
	}
	store = New(db)
	retryChallengeID, retryNonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	retrySignature := signEnrollment(t, privateKey, factoryID, retryChallengeID, retryNonce, verifier)
	retried, err := store.StartEnrollment(ctx, factoryID, retryChallengeID, retryNonce, "enroll", "2", verifier, retrySignature)
	if err != nil || retried.EnrollmentID != start.EnrollmentID || retried.Code != start.Code {
		t.Fatalf("idempotent enrollment retry = %+v, %v", retried, err)
	}

	user, err := store.CreateAdminOrCustomer(ctx, "owner@example.com", "a-long-password", "customer")
	if err != nil {
		t.Fatal(err)
	}

	status, err := store.LookupEnrollmentClaim(ctx, start.Code)
	if err != nil || status.RequiresConfirmation {
		t.Fatalf("lookup = %+v, %v", status, err)
	}
	status, err = store.ClaimEnrollment(ctx, start.Code, user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "claimed" {
		t.Fatalf("state = %q", status.State)
	}
	claimedChallenge, claimedNonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	claimedSignature := signEnrollment(t, privateKey, factoryID, claimedChallenge, claimedNonce, verifier)
	retried, err = store.StartEnrollment(ctx, factoryID, claimedChallenge, claimedNonce, "enroll", "2", verifier, claimedSignature)
	if err != nil || retried.EnrollmentID != start.EnrollmentID || retried.Code != start.Code || retried.State != "claimed" {
		t.Fatalf("retry after claim = %+v, %v", retried, err)
	}
	status, delivery, err := store.PollEnrollment(ctx, start.EnrollmentID, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "credentials_pending" || delivery == nil || delivery.API.Token == "" {
		t.Fatalf("poll = %+v delivery=%+v err=%v", status, delivery, err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); err != ErrNotFound {
		t.Fatalf("pending credential authenticated: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, start.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, start.EnrollmentID, verifier, delivery.API.Token); err != ErrEnrollmentExpired {
		t.Fatalf("expired acknowledgment: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at=? WHERE id=?`, start.ExpiresAt, start.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	status, err = store.AcknowledgeEnrollment(ctx, start.EnrollmentID, verifier, delivery.API.Token)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "active" {
		t.Fatalf("ack state = %q", status.State)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); err != nil {
		t.Fatalf("active credential rejected: %v", err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, start.EnrollmentID, verifier, otherVerifier); err != ErrNotFound {
		t.Fatalf("ack accepted substituted token: %v", err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, start.EnrollmentID, verifier, delivery.API.Token); err != nil {
		t.Fatalf("ack retry: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, start.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	expiredChallenge, expiredNonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	expiredSignature := signEnrollment(t, privateKey, factoryID, expiredChallenge, expiredNonce, verifier)
	if _, err := store.StartEnrollment(ctx, factoryID, expiredChallenge, expiredNonce, "enroll", "2", verifier, expiredSignature); err != ErrEnrollmentExpired {
		t.Fatalf("expired enrollment retry: %v", err)
	}
}

func TestFactoryRevocationQueuesBrokerDisable(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := store.RegisterFactoryDevice(ctx, "factory-revoke", elliptic.Marshal(elliptic.P256(), key.X, key.Y))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `INSERT INTO broker_credentials
		(device_id,username,password_hash,state,created_at,sync_generation,synced_generation)
		VALUES(?,?,zeroblob(32),'active',?,1,1)`, deviceID, "mqtt-device", now); err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeFactoryDevice(ctx, "factory-revoke"); err != nil {
		t.Fatal(err)
	}
	var state string
	var generation, synced int64
	if err := db.QueryRowContext(ctx, `SELECT state,sync_generation,synced_generation
		FROM broker_credentials WHERE device_id=?`, deviceID).Scan(&state, &generation, &synced); err != nil {
		t.Fatal(err)
	}
	if state != "revoked" || generation <= synced {
		t.Fatalf("factory revocation not queued: state=%s generation=%d synced=%d", state, generation, synced)
	}
}

func TestExpiredPendingEnrollmentQueuesBrokerDisable(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const factoryID = "factory-expire"
	if _, err := store.RegisterFactoryDevice(ctx, factoryID, elliptic.Marshal(elliptic.P256(), key.X, key.Y)); err != nil {
		t.Fatal(err)
	}
	challengeID, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	enrollment, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "2", verifier,
		signEnrollment(t, key, factoryID, challengeID, nonce, verifier))
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateAdminOrCustomer(ctx, "expiry@example.com", "password-at-least-twelve", "customer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEnrollment(ctx, enrollment.Code, user.ID, false); err != nil {
		t.Fatal(err)
	}
	deliveryStatus, delivery, err := store.PollEnrollment(ctx, enrollment.EnrollmentID, verifier)
	if err != nil || delivery == nil || deliveryStatus.State != "credentials_pending" {
		t.Fatalf("pending poll: status=%+v delivery=%+v err=%v", deliveryStatus, delivery, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, enrollment.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	expired, err := store.ExpirePendingEnrollments(ctx)
	if err != nil || expired != 1 {
		t.Fatalf("expire enrollment: count=%d err=%v", expired, err)
	}
	var state string
	var generation, synced int64
	if err := db.QueryRowContext(ctx, `SELECT c.state,c.sync_generation,c.synced_generation
		FROM broker_credentials c JOIN enrollments e ON e.credential_id=c.id WHERE e.id=?`,
		enrollment.EnrollmentID).Scan(&state, &generation, &synced); err != nil {
		t.Fatal(err)
	}
	if state != "revoked" || generation <= synced {
		t.Fatalf("expired broker credential not queued: state=%s generation=%d synced=%d", state, generation, synced)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired enrollment API credential remained active: %v", err)
	}
}

func TestCancelPendingEnrollment(t *testing.T) {
	for _, stage := range []string{"pending", "claimed", "credentials_pending", "active"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
			db, err := database.Open(ctx, ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			store := New(db)
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			const factoryID = "cancel-test"
			deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, elliptic.Marshal(elliptic.P256(), key.X, key.Y))
			if err != nil {
				t.Fatal(err)
			}
			start := func(verifier string) *EnrollmentStatus {
				t.Helper()
				challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
				if err != nil {
					t.Fatal(err)
				}
				status, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier,
					signEnrollment(t, key, factoryID, challenge, nonce, verifier))
				if err != nil {
					t.Fatal(err)
				}
				return status
			}
			verifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
			enrollment := start(verifier)
			var delivery *CredentialDelivery
			if stage != "pending" {
				user, err := store.CreateAdminOrCustomer(ctx, "cancel@example.com", "password-at-least-twelve", "customer")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.ClaimEnrollment(ctx, enrollment.Code, user.ID, false); err != nil {
					t.Fatal(err)
				}
				if stage != "claimed" {
					if stage == "credentials_pending" {
						now := time.Now().UTC().Format(time.RFC3339Nano)
						if _, err := db.ExecContext(ctx, `INSERT INTO broker_credentials(device_id,username,password_hash,state,created_at)
							VALUES(?,'existing-active',zeroblob(32),'active',?)`, deviceID, now); err != nil {
							t.Fatal(err)
						}
					}
					_, delivery, err = store.PollEnrollment(ctx, enrollment.EnrollmentID, verifier)
					if err != nil || delivery == nil {
						t.Fatalf("poll: delivery=%+v err=%v", delivery, err)
					}
					if stage == "active" {
						if _, err := store.AcknowledgeEnrollment(ctx, enrollment.EnrollmentID, verifier, delivery.API.Token); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			err = store.CancelPendingEnrollment(ctx, deviceID)
			if stage == "active" {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("cancel active: %v", err)
				}
				if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); err != nil {
					t.Fatalf("active credential affected: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CancelPendingEnrollment(ctx, deviceID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("repeat cancel: %v", err)
			}
			if _, _, err := store.PollEnrollment(ctx, enrollment.EnrollmentID, verifier); !errors.Is(err, ErrConflict) {
				t.Fatalf("cancelled poll: %v", err)
			}
			if _, err := store.LookupEnrollmentClaim(ctx, enrollment.Code); !errors.Is(err, ErrConflict) {
				t.Fatalf("cancelled code: %v", err)
			}
			challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier,
				signEnrollment(t, key, factoryID, challenge, nonce, verifier)); delivery == nil && !errors.Is(err, ErrEnrollmentExpired) {
				t.Fatalf("cancelled verifier retry: %v", err)
			} else if delivery != nil && !errors.Is(err, ErrBrokerSyncPending) {
				t.Fatalf("retry before broker revocation: %v", err)
			}
			if delivery != nil {
				if _, err := store.AcknowledgeEnrollment(ctx, enrollment.EnrollmentID, verifier, delivery.API.Token); !errors.Is(err, ErrEnrollmentExpired) {
					t.Fatalf("cancelled acknowledgment: %v", err)
				}
				var state string
				var generation, synced int64
				if err := db.QueryRowContext(ctx, `SELECT state,sync_generation,synced_generation FROM broker_credentials WHERE username=?`, delivery.MQTT.Username).
					Scan(&state, &generation, &synced); err != nil || state != "revoked" || generation <= synced {
					t.Fatalf("broker revocation: state=%s generation=%d synced=%d err=%v", state, generation, synced, err)
				}
				var revoked, escrowCleared, existingActive bool
				tokenHash := hashBytes([]byte(delivery.API.Token))
				if err := db.QueryRowContext(ctx, `SELECT revoked_at IS NOT NULL FROM device_credentials WHERE token_hash=?`, tokenHash[:]).Scan(&revoked); err != nil || !revoked {
					t.Fatalf("API credential revocation: revoked=%v err=%v", revoked, err)
				}
				if err := db.QueryRowContext(ctx, `SELECT escrow_ciphertext IS NULL AND escrow_nonce IS NULL AND ack_token_hash IS NULL FROM enrollments WHERE id=?`,
					enrollment.EnrollmentID).Scan(&escrowCleared); err != nil || !escrowCleared {
					t.Fatalf("escrow cleanup: cleared=%v err=%v", escrowCleared, err)
				}
				if err := db.QueryRowContext(ctx, `SELECT state='active' FROM broker_credentials WHERE username='existing-active'`).Scan(&existingActive); err != nil || !existingActive {
					t.Fatalf("existing broker credential: active=%v err=%v", existingActive, err)
				}
				syncRevokedBrokerCredentials(t, ctx, db, store, deviceID)
			}
			newVerifierBytes := make([]byte, 32)
			newVerifierBytes[0] = 1
			next := start(base64.RawURLEncoding.EncodeToString(newVerifierBytes))
			if next.EnrollmentID == enrollment.EnrollmentID || next.State != "pending" {
				t.Fatalf("new enrollment: %+v", next)
			}
		})
	}
}

func signEnrollment(t *testing.T, key *ecdsa.PrivateKey, factoryID, challengeID, nonce, verifier string) []byte {
	t.Helper()
	message := []byte("enrollment-v2\n" + factoryID + "\n" + challengeID + "\n" + nonce + "\nenroll\n2\n" + verifier)
	digest := sha256.Sum256(message)
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signature
}

func TestEnrollmentSupersessionAndConfirmedRelease(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const factoryID = "release-test"
	deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, elliptic.Marshal(elliptic.P256(), key.X, key.Y))
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.CreateAdminOrCustomer(ctx, "first@example.com", "password-at-least-twelve", "customer")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateAdminOrCustomer(ctx, "second@example.com", "password-at-least-twelve", "customer")
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*EnrollmentStatus, string) {
		t.Helper()
		challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
		if err != nil {
			t.Fatal(err)
		}
		verifierBytes := make([]byte, 32)
		if _, err := rand.Read(verifierBytes); err != nil {
			t.Fatal(err)
		}
		verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
		enrollment, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier, signEnrollment(t, key, factoryID, challenge, nonce, verifier))
		if err != nil {
			t.Fatal(err)
		}
		return enrollment, verifier
	}
	one, verifierOne := start()
	if _, err := store.ClaimEnrollment(ctx, one.Code, first.ID, false); err != nil {
		t.Fatal(err)
	}
	devices, err := store.ListOwnedDevices(ctx, first.ID)
	if err != nil || len(devices) != 0 {
		t.Fatalf("unacknowledged ownership: %+v, %v", devices, err)
	}
	_, oldDelivery, err := store.PollEnrollment(ctx, one.EnrollmentID, verifierOne)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE enrollments SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, one.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	two, verifierTwo := start()
	lookup, err := store.LookupEnrollmentClaim(ctx, two.Code)
	if err != nil || lookup.ExistingOwner || lookup.RequiresConfirmation {
		t.Fatalf("new claim lookup: %+v, %v", lookup, err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, one.EnrollmentID, verifierOne, oldDelivery.API.Token); err != ErrEnrollmentExpired {
		t.Fatalf("superseded acknowledgment: %v", err)
	}
	var oldRevoked bool
	oldHash := hashBytes([]byte(oldDelivery.API.Token))
	if err := db.QueryRowContext(ctx, `SELECT revoked_at IS NOT NULL FROM device_credentials WHERE token_hash=?`,
		oldHash[:]).Scan(&oldRevoked); err != nil || !oldRevoked {
		t.Fatalf("old credential not revoked: %v, %v", oldRevoked, err)
	}
	if _, err := store.ClaimEnrollment(ctx, two.Code, second.ID, false); err != ErrBrokerSyncPending {
		t.Fatalf("claim before broker revocation: %v", err)
	}
	syncRevokedBrokerCredentials(t, ctx, db, store, deviceID)
	if _, err := store.ClaimEnrollment(ctx, two.Code, second.ID, false); err != nil {
		t.Fatal(err)
	}
	_, delivery, err := store.PollEnrollment(ctx, two.EnrollmentID, verifierTwo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, two.EnrollmentID, verifierTwo, delivery.API.Token); err != nil {
		t.Fatal(err)
	}
	three, _ := start()
	lookup, err = store.LookupEnrollmentClaim(ctx, three.Code)
	if err != nil || !lookup.ExistingOwner || lookup.RequiresConfirmation {
		t.Fatalf("owned device lookup: %+v, %v", lookup, err)
	}
	if _, err := store.ClaimEnrollment(ctx, three.Code, first.ID, true); err != ErrConflict {
		t.Fatalf("transferred active device: %v", err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); err != nil {
		t.Fatalf("claim revoked active credential: %v", err)
	}
	if _, err := store.RequestDeviceRelease(ctx, first.ID, deviceID); err != ErrNotFound {
		t.Fatalf("non-owner release: %v", err)
	}
	releaseID, err := store.RequestAdminDeviceRelease(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := store.RequestDeviceRelease(ctx, second.ID, deviceID); err != nil || retry != releaseID {
		t.Fatalf("owner retry after admin release: %q, %v", retry, err)
	}
	if retry, err := store.RequestAdminDeviceRelease(ctx, deviceID); err != nil || retry != releaseID {
		t.Fatalf("admin release retry: %q, %v", retry, err)
	}
	if _, err := store.ClaimEnrollment(ctx, three.Code, first.ID, true); err != ErrConflict {
		t.Fatalf("owned device allowed claim: %v", err)
	}
	challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AcknowledgeDeviceRelease(ctx, factoryID, releaseID, challenge, nonce, make([]byte, 64)); err != ErrNotFound {
		t.Fatalf("invalid release proof: %v", err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); err != nil {
		t.Fatalf("invalid release proof revoked credential: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO pending_device_actions(device_id,payload,created_at,updated_at)
		VALUES(?, '{"wifi":{"ssid":"private-network","password":"secret"}}', 'now', 'now')`, deviceID); err != nil {
		t.Fatal(err)
	}
	ack := func(release string) error {
		t.Helper()
		challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte("release-v1\n" + factoryID + "\n" + release + "\n" + challenge + "\n" + nonce))
		r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		signature := make([]byte, 64)
		r.FillBytes(signature[:32])
		s.FillBytes(signature[32:])
		return store.AcknowledgeDeviceRelease(ctx, factoryID, release, challenge, nonce, signature)
	}
	if err := ack(releaseID); err != nil {
		t.Fatal(err)
	}
	var hasWifi bool
	if err := db.QueryRowContext(ctx, `SELECT json_type(configuration,'$.wifi') IS NOT NULL
		FROM device_saved_configurations WHERE device_id=?`, deviceID).Scan(&hasWifi); err != nil || hasWifi {
		t.Fatalf("released device retained saved Wi-Fi details: %v, %v", hasWifi, err)
	}
	if _, err := store.ClaimEnrollment(ctx, three.Code, first.ID, true); err != ErrConflict {
		t.Fatalf("revoked enrollment allowed claim before broker revocation confirmation: %v", err)
	}
	syncRevokedBrokerCredentials(t, ctx, db, store, deviceID)
	if _, err := store.AuthenticateDeviceToken(ctx, delivery.API.Token); err != ErrNotFound {
		t.Fatalf("released credential still active: %v", err)
	}
	if pending, err := store.PendingDeviceRelease(ctx, deviceID); err != nil || pending != "" {
		t.Fatalf("release still pending: %q, %v", pending, err)
	}
	four, verifierFour := start()
	if _, err := store.ClaimEnrollment(ctx, four.Code, first.ID, false); err != nil {
		t.Fatal(err)
	}
	_, nextDelivery, err := store.PollEnrollment(ctx, four.EnrollmentID, verifierFour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcknowledgeEnrollment(ctx, four.EnrollmentID, verifierFour, nextDelivery.API.Token); err != nil {
		t.Fatal(err)
	}
	if err := ack(releaseID); err != nil {
		t.Fatalf("release acknowledgment retry: %v", err)
	}
	if _, err := store.AuthenticateDeviceToken(ctx, nextDelivery.API.Token); err != nil {
		t.Fatalf("old acknowledgment revoked new owner: %v", err)
	}
}

func syncRevokedBrokerCredentials(t *testing.T, ctx context.Context, db *sql.DB, store *Store, deviceID string) {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT id,sync_generation FROM broker_credentials
		WHERE device_id=? AND state='revoked' AND sync_generation>synced_generation`, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	type operation struct{ id, generation int64 }
	var operations []operation
	for rows.Next() {
		var item operation
		if err := rows.Scan(&item.id, &item.generation); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		operations = append(operations, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, item := range operations {
		if err := store.MarkBrokerSyncApplied(ctx, item.id, item.generation); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAdminReleaseUnownedDeviceBlocksEnrollmentUntilAcknowledged(t *testing.T) {
	for _, stage := range []string{"pending", "credentials_pending"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			t.Setenv("ENROLLMENT_ESCROW_KEY", base64.RawStdEncoding.EncodeToString(make([]byte, 32)))
			db, err := database.Open(ctx, ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			store := New(db)
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			const factoryID = "unowned-release"
			deviceID, err := store.RegisterFactoryDevice(ctx, factoryID, elliptic.Marshal(elliptic.P256(), key.X, key.Y))
			if err != nil {
				t.Fatal(err)
			}
			_, token, err := store.IssueDeviceToken(ctx, deviceID)
			if err != nil {
				t.Fatal(err)
			}
			user, err := store.CreateAdminOrCustomer(ctx, "unowned@example.com", "password-at-least-twelve", "customer")
			if err != nil {
				t.Fatal(err)
			}
			verifier := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
			challenge, nonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
			if err != nil {
				t.Fatal(err)
			}
			enrollment, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier,
				signEnrollment(t, key, factoryID, challenge, nonce, verifier))
			if err != nil {
				t.Fatal(err)
			}
			var delivery *CredentialDelivery
			if stage == "credentials_pending" {
				if _, err := store.ClaimEnrollment(ctx, enrollment.Code, user.ID, false); err != nil {
					t.Fatal(err)
				}
				_, delivery, err = store.PollEnrollment(ctx, enrollment.EnrollmentID, verifier)
				if err != nil || delivery == nil {
					t.Fatalf("credential delivery: %v", err)
				}
			}
			if _, err := store.RequestDeviceRelease(ctx, user.ID, deviceID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("customer release of unowned device: %v", err)
			}
			releaseID, err := store.RequestAdminDeviceRelease(ctx, deviceID)
			if err != nil {
				t.Fatal(err)
			}
			if retry, err := store.RequestAdminDeviceRelease(ctx, deviceID); err != nil || retry != releaseID {
				t.Fatalf("release retry: %s %v", retry, err)
			}
			if _, err := store.AuthenticateDeviceToken(ctx, token); err != nil {
				t.Fatalf("pending release revoked credential: %v", err)
			}
			challenge, nonce, err = store.CreateEnrollmentChallenge(ctx, factoryID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", verifier,
				signEnrollment(t, key, factoryID, challenge, nonce, verifier)); !errors.Is(err, ErrConflict) {
				t.Fatalf("start during release: %v", err)
			}
			if stage == "pending" {
				if _, err := store.ClaimEnrollment(ctx, enrollment.Code, user.ID, false); !errors.Is(err, ErrConflict) {
					t.Fatalf("claim during release: %v", err)
				}
			} else if _, err := store.AcknowledgeEnrollment(ctx, enrollment.EnrollmentID, verifier, delivery.API.Token); !errors.Is(err, ErrConflict) {
				t.Fatalf("acknowledgment during release: %v", err)
			}
			challenge, nonce, err = store.CreateEnrollmentChallenge(ctx, factoryID)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte("release-v1\n" + factoryID + "\n" + releaseID + "\n" + challenge + "\n" + nonce))
			r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
			if err != nil {
				t.Fatal(err)
			}
			signature := make([]byte, 64)
			r.FillBytes(signature[:32])
			s.FillBytes(signature[32:])
			if err := store.AcknowledgeDeviceRelease(ctx, factoryID, releaseID, challenge, nonce, signature); err != nil {
				t.Fatal(err)
			}
			if _, err := store.AuthenticateDeviceToken(ctx, token); !errors.Is(err, ErrNotFound) {
				t.Fatalf("released credential: %v", err)
			}
			syncRevokedBrokerCredentials(t, ctx, db, store, deviceID)
			challenge, nonce, err = store.CreateEnrollmentChallenge(ctx, factoryID)
			if err != nil {
				t.Fatal(err)
			}
			newVerifierBytes := make([]byte, 32)
			newVerifierBytes[0] = 1
			newVerifier := base64.RawURLEncoding.EncodeToString(newVerifierBytes)
			next, err := store.StartEnrollment(ctx, factoryID, challenge, nonce, "enroll", "2", newVerifier,
				signEnrollment(t, key, factoryID, challenge, nonce, newVerifier))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.ClaimEnrollment(ctx, next.Code, user.ID, false); err != nil {
				t.Fatalf("claim after release: %v", err)
			}
		})
	}
}

func TestInvitationRequiresSuccessfulDeliveryAndAcceptsOnlyOnce(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)
	if _, _, err := store.CreateInvitation(ctx, "admin", "not an email\r\nBcc: victim@example.com"); err == nil {
		t.Fatal("accepted an invalid invitation address")
	}
	id, secret, err := store.CreateInvitation(ctx, "admin", "invite@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcceptInvitation(ctx, id, secret, "invite@example.com", "password-at-least-twelve"); err == nil {
		t.Fatal("accepted an invitation before delivery was confirmed")
	}
	if err := store.SetInvitationDelivery(ctx, id, "sent"); err != nil {
		t.Fatal(err)
	}
	user, err := store.AcceptInvitation(ctx, id, secret, "invite@example.com", "password-at-least-twelve")
	if err != nil || user.Role != "customer" {
		t.Fatalf("accept invitation: user=%+v err=%v", user, err)
	}
	if _, err := store.AcceptInvitation(ctx, id, secret, "invite@example.com", "password-at-least-twelve"); err != ErrConflict {
		t.Fatalf("reused invitation error = %v", err)
	}
}
