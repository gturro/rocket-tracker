package repository

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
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

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	factoryID := "factory-test"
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
	message := []byte(factoryID + "\n" + challengeID + "\n" + nonce + "\nenroll\n1")
	signature := ed25519.Sign(privateKey, message)
	start, err := store.StartEnrollment(ctx, factoryID, challengeID, nonce, "enroll", "1", verifier, signature)
	if err != nil {
		t.Fatal(err)
	}
	if start.Code == "" {
		t.Fatal("start did not return a code")
	}
	store = New(db)
	retryChallengeID, retryNonce, err := store.CreateEnrollmentChallenge(ctx, factoryID)
	if err != nil {
		t.Fatal(err)
	}
	retryMessage := []byte(factoryID + "\n" + retryChallengeID + "\n" + retryNonce + "\nenroll\n1")
	retrySignature := ed25519.Sign(privateKey, retryMessage)
	retried, err := store.StartEnrollment(ctx, factoryID, retryChallengeID, retryNonce, "enroll", "1", verifier, retrySignature)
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
	status, delivery, err := store.PollEnrollment(ctx, start.EnrollmentID, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "credentials_pending" || delivery == nil || delivery.API.Token == "" {
		t.Fatalf("poll = %+v delivery=%+v err=%v", status, delivery, err)
	}
	status, err = store.AcknowledgeEnrollment(ctx, start.EnrollmentID, verifier, delivery.API.Token)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "active" {
		t.Fatalf("ack state = %q", status.State)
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
