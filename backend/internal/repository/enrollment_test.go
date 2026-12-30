package repository

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"testing"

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
	if _, err := store.RegisterFactoryDevice(ctx, factoryID, publicKey); err != nil {
		t.Fatal(err)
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
	if _, err := store.AcknowledgeEnrollment(ctx, one.EnrollmentID, verifierOne, oldDelivery.API.Token); err != ErrConflict {
		t.Fatalf("superseded acknowledgment: %v", err)
	}
	var oldRevoked bool
	oldHash := hashBytes([]byte(oldDelivery.API.Token))
	if err := db.QueryRowContext(ctx, `SELECT revoked_at IS NOT NULL FROM device_credentials WHERE token_hash=?`,
		oldHash[:]).Scan(&oldRevoked); err != nil || !oldRevoked {
		t.Fatalf("old credential not revoked: %v, %v", oldRevoked, err)
	}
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
	releaseID, err := store.RequestDeviceRelease(ctx, second.ID, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := store.RequestDeviceRelease(ctx, second.ID, deviceID); err != nil || retry != releaseID {
		t.Fatalf("release retry: %q, %v", retry, err)
	}
	if _, err := store.ClaimEnrollment(ctx, three.Code, first.ID, true); err != ErrConflict {
		t.Fatalf("pending release allowed claim: %v", err)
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
