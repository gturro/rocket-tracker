package repository

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gturro/rocket-tracker/backend/internal/domain"
	"golang.org/x/crypto/argon2"
)

const (
	enrollmentLifetime = 15 * time.Minute
	sessionLifetime    = 12 * time.Hour
)

var ErrEnrollmentExpired = errors.New("enrollment expired")
var ErrBrokerSyncPending = errors.New("broker credential synchronization pending")

type FactoryDevice struct {
	FactoryID      string         `json:"factory_id"`
	StableDeviceID string         `json:"device_id"`
	RevokedAt      sql.NullString `json:"-"`
}

type EnrollmentStatus struct {
	EnrollmentID         string `json:"enrollment_id"`
	State                string `json:"state"`
	ExpiresAt            string `json:"expires_at"`
	PollInterval         int    `json:"poll_interval_seconds"`
	Code                 string `json:"code,omitempty"`
	RequiresConfirmation bool   `json:"requires_confirmation,omitempty"`
	ExistingOwner        bool   `json:"existing_owner,omitempty"`
}

type CredentialDelivery struct {
	API struct {
		Token string `json:"token"`
	} `json:"api"`
	MQTT struct {
		Username       string `json:"username"`
		Password       string `json:"password"`
		SubscribeTopic string `json:"subscribe_topic"`
	} `json:"mqtt"`
	DeviceID string `json:"device_id"`
}

type User struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}

type OwnedDevice struct {
	Device
	EnrollmentState string `json:"enrollment_state"`
}

type Device struct {
	ID                      string          `json:"id"`
	DisplayName             *string         `json:"display_name"`
	LastHeartbeatReceivedAt *string         `json:"last_heartbeat_received_at"`
	CreatedAt               string          `json:"created_at"`
	UpdatedAt               string          `json:"updated_at"`
	Configuration           json.RawMessage `json:"configuration"`
	ConfigurationStatus     *string         `json:"configuration_status"`
}

type Invitation struct {
	ID        string `json:"invitation_id"`
	Email     string `json:"email"`
	State     string `json:"state"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

type CustomerSession struct {
	Token     string `json:"-"`
	CSRFToken string `json:"-"`
	UserID    string `json:"-"`
	ExpiresAt string `json:"-"`
}

func randomBytes(n int) ([]byte, error) {
	value := make([]byte, n)
	_, err := rand.Read(value)
	return value, err
}

func hashBytes(value []byte) [32]byte { return sha256.Sum256(value) }

func encodeToken(value []byte) string { return base64.RawURLEncoding.EncodeToString(value) }

func (s *Store) RegisterFactoryDevice(ctx context.Context, factoryID string, publicKey []byte) (string, error) {
	if len(factoryID) == 0 || len(factoryID) > 128 {
		return "", fmt.Errorf("invalid factory identity")
	}
	for _, c := range factoryID {
		if c < 33 || c > 126 {
			return "", fmt.Errorf("invalid factory identity")
		}
	}
	x, _ := elliptic.Unmarshal(elliptic.P256(), publicKey)
	if x == nil {
		return "", fmt.Errorf("invalid factory identity")
	}
	stableID := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices(id, created_at, updated_at) VALUES(?,?,?)`, stableID, now, now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO factory_devices(factory_id, public_key, stable_device_id, created_at, updated_at) VALUES(?,?,?,?,?)`,
		factoryID, publicKey, stableID, now, now); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return "", ErrConflict
		}
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return stableID, nil
}

func (s *Store) RevokeFactoryDevice(ctx context.Context, factoryID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `UPDATE factory_devices SET revoked_at=?, updated_at=? WHERE factory_id=? AND revoked_at IS NULL`, now, now, factoryID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	var deviceID string
	if err := tx.QueryRowContext(ctx, `SELECT stable_device_id FROM factory_devices WHERE factory_id=?`, factoryID).Scan(&deviceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE device_credentials SET revoked_at=?
		WHERE device_id=? AND revoked_at IS NULL`, now, deviceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE broker_credentials SET state='revoked',revoked_at=?,
		sync_generation=sync_generation+1,sync_next_attempt_at=?,sync_error=NULL
		WHERE device_id=? AND state!='revoked'`, now, now, deviceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE enrollments SET state='revoked',escrow_ciphertext=NULL,
		escrow_nonce=NULL,ack_token_hash=NULL,updated_at=?
		WHERE stable_device_id=? AND state IN ('pending','claimed','credentials_pending','active')`,
		now, deviceID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateEnrollmentChallenge(ctx context.Context, factoryID string) (id, nonce string, err error) {
	var revoked sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM factory_devices WHERE factory_id=?`, factoryID).Scan(&revoked); err != nil {
		return "", "", notFound(err)
	}
	if revoked.Valid {
		return "", "", ErrNotFound
	}
	nonceBytes, err := randomBytes(32)
	if err != nil {
		return "", "", err
	}
	challengeID := uuid.NewString()
	nonce = encodeToken(nonceBytes)
	nonceHash := hashBytes(nonceBytes)
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `INSERT INTO enrollment_challenges(id,factory_id,nonce_hash,expires_at,created_at) VALUES(?,?,?,?,?)`,
		challengeID, factoryID, nonceHash[:], now.Add(5*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return "", "", err
	}
	return challengeID, nonce, nil
}

func (s *Store) StartEnrollment(ctx context.Context, factoryID, challengeID, nonce, action, protocol, verifier string, signature []byte) (*EnrollmentStatus, error) {
	if action != "enroll" || protocol != "2" || len(verifier) != 43 {
		return nil, fmt.Errorf("invalid enrollment request")
	}
	verifierRaw, err := base64.RawURLEncoding.DecodeString(verifier)
	if err != nil || len(verifierRaw) != 32 {
		return nil, fmt.Errorf("invalid verifier")
	}
	nonceRaw, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil || len(nonceRaw) != 32 {
		return nil, fmt.Errorf("invalid challenge")
	}
	nonceHash := hashBytes(nonceRaw)
	var expires, factoryFromDB, consumed string
	err = s.db.QueryRowContext(ctx, `SELECT e.expires_at,e.factory_id,COALESCE(e.consumed_at,'') FROM enrollment_challenges e WHERE e.id=? AND e.nonce_hash=?`,
		challengeID, nonceHash[:]).Scan(&expires, &factoryFromDB, &consumed)
	if err != nil {
		return nil, ErrNotFound
	}
	if consumed != "" {
		return nil, ErrConflict
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || expiry.Before(time.Now()) {
		return nil, ErrConflict
	}
	if factoryFromDB != factoryID {
		return nil, ErrConflict
	}

	var publicKey []byte
	var revoked sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT public_key,revoked_at FROM factory_devices WHERE factory_id=?`, factoryID).Scan(&publicKey, &revoked); err != nil {
		return nil, notFound(err)
	}
	if revoked.Valid {
		return nil, ErrNotFound
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), publicKey)
	message := []byte("enrollment-v2\n" + factoryID + "\n" + challengeID + "\n" + nonce + "\n" + action + "\n" + protocol + "\n" + verifier)
	digest := sha256.Sum256(message)
	if x == nil || len(signature) != 64 || !ecdsa.Verify(
		&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, digest[:],
		new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:]),
	) {
		return nil, ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var stableDeviceID string
	if err := tx.QueryRowContext(ctx, `SELECT stable_device_id FROM factory_devices WHERE factory_id=?`, factoryID).Scan(&stableDeviceID); err != nil {
		return nil, notFound(err)
	}
	pendingRelease, err := pendingDeviceReleaseTx(ctx, tx, stableDeviceID)
	if err != nil {
		return nil, err
	}
	if pendingRelease {
		return nil, ErrConflict
	}
	pendingRevocation, err := s.HasUnconfirmedBrokerRevocations(ctx, tx, stableDeviceID)
	if err != nil {
		return nil, err
	}
	if pendingRevocation {
		return nil, ErrBrokerSyncPending
	}
	res, err := tx.ExecContext(ctx, `UPDATE enrollment_challenges SET consumed_at=? WHERE id=? AND consumed_at IS NULL`, time.Now().UTC().Format(time.RFC3339Nano), challengeID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return nil, ErrConflict
	}
	verifierHash := hashBytes(verifierRaw)
	var existingID, existingExpiry, existingState string
	var existingCodeCiphertext, existingCodeNonce []byte
	err = tx.QueryRowContext(ctx, `SELECT id,expires_at,state,code_ciphertext,code_nonce FROM enrollments
		WHERE factory_id=? AND verifier_hash=?`, factoryID, verifierHash[:]).
		Scan(&existingID, &existingExpiry, &existingState, &existingCodeCiphertext, &existingCodeNonce)
	if err == nil {
		if existingState != "pending" && existingState != "claimed" && existingState != "credentials_pending" && existingState != "active" {
			return nil, ErrEnrollmentExpired
		}
		expiry, parseErr := time.Parse(time.RFC3339Nano, existingExpiry)
		if parseErr != nil {
			return nil, fmt.Errorf("invalid enrollment expiry: %w", parseErr)
		}
		if !expiry.After(time.Now()) {
			return nil, ErrEnrollmentExpired
		}
		plainCode, decryptErr := s.decryptEscrow(existingCodeCiphertext, existingCodeNonce)
		if decryptErr != nil {
			return nil, decryptErr
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &EnrollmentStatus{EnrollmentID: existingID, State: existingState, ExpiresAt: existingExpiry, PollInterval: 5, Code: string(plainCode)}, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}

	nowText := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE device_credentials SET revoked_at=?
		WHERE revoked_at IS NULL AND id IN (SELECT credential_id FROM enrollments
		WHERE factory_id=? AND state IN ('claimed','credentials_pending'))`, nowText, factoryID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE broker_credentials SET state='revoked',revoked_at=?,
		sync_generation=sync_generation+1,sync_next_attempt_at=?,sync_error=NULL
		WHERE device_id=(SELECT stable_device_id FROM factory_devices WHERE factory_id=?) AND state='pending'`,
		nowText, nowText, factoryID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE enrollments SET state='expired',escrow_ciphertext=NULL,escrow_nonce=NULL,ack_token_hash=NULL,updated_at=?
		WHERE factory_id=? AND state IN ('pending','claimed','credentials_pending')`, nowText, factoryID); err != nil {
		return nil, err
	}

	code, err := generateEnrollmentCode(tx)
	if err != nil {
		return nil, err
	}
	codeHash := hashBytes([]byte(code))
	encryptedCode, codeNonce, err := s.encryptEscrow([]byte(code))
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	now := time.Now().UTC()
	expiresAt := now.Add(enrollmentLifetime)
	var stableID string
	if err := tx.QueryRowContext(ctx, `SELECT stable_device_id FROM factory_devices WHERE factory_id=?`, factoryID).Scan(&stableID); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO enrollments(id,factory_id,verifier_hash,code_hash,code_ciphertext,code_nonce,stable_device_id,state,expires_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,'pending',?,?,?)`, id, factoryID, verifierHash[:], codeHash[:], encryptedCode, codeNonce, stableID,
		expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &EnrollmentStatus{EnrollmentID: id, State: "pending", Code: code, ExpiresAt: expiresAt.Format(time.RFC3339Nano), PollInterval: 5}, nil
}

func generateEnrollmentCode(tx *sql.Tx) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	for i := 0; i < 20; i++ {
		raw, err := randomBytes(6)
		if err != nil {
			return "", err
		}
		code := make([]byte, 6)
		for j := range code {
			code[j] = alphabet[int(raw[j])%len(alphabet)]
		}
		codeStr := string(code[:3]) + "-" + string(code[3:])
		hash := hashBytes([]byte(codeStr))
		var count int
		if err := tx.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM enrollments WHERE code_hash=?`, hash[:]).Scan(&count); err != nil {
			return "", err
		}
		if count == 0 {
			return codeStr, nil
		}
	}
	return "", ErrConflict
}

func (s *Store) LookupEnrollmentClaim(ctx context.Context, code string) (*EnrollmentStatus, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	hash := hashBytes([]byte(code))
	var id, factoryID, stableID, state, expires string
	err := s.db.QueryRowContext(ctx, `SELECT id,factory_id,stable_device_id,state,expires_at FROM enrollments WHERE code_hash=?`, hash[:]).
		Scan(&id, &factoryID, &stableID, &state, &expires)
	if err != nil {
		return nil, notFound(err)
	}
	if state == "expired" {
		return nil, ErrConflict
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || expiry.Before(time.Now()) {
		return nil, ErrConflict
	}
	var existingOwner bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_ownership WHERE device_id=?)`, stableID).Scan(&existingOwner); err != nil {
		return nil, err
	}
	return &EnrollmentStatus{EnrollmentID: id, State: state, ExistingOwner: existingOwner, ExpiresAt: expires, PollInterval: 5}, nil
}

func (s *Store) ClaimEnrollment(ctx context.Context, code, userID string, _ bool) (*EnrollmentStatus, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	hash := hashBytes([]byte(code))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id, stableID, state, expires string
	err = tx.QueryRowContext(ctx, `SELECT e.id,e.stable_device_id,e.state,e.expires_at FROM enrollments e WHERE e.code_hash=?`, hash[:]).
		Scan(&id, &stableID, &state, &expires)
	if err != nil {
		return nil, notFound(err)
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return nil, fmt.Errorf("invalid enrollment expiry: %w", err)
	}
	if !expiry.After(time.Now()) {
		return nil, ErrConflict
	}
	if state != "pending" {
		return nil, ErrConflict
	}
	var owned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_ownership WHERE device_id=?)`, stableID).Scan(&owned); err != nil {
		return nil, err
	}
	if owned {
		return nil, ErrConflict
	}
	pendingRelease, err := pendingDeviceReleaseTx(ctx, tx, stableID)
	if err != nil {
		return nil, err
	}
	if pendingRelease {
		return nil, ErrConflict
	}
	pendingRevocation, err := s.HasUnconfirmedBrokerRevocations(ctx, tx, stableID)
	if err != nil {
		return nil, err
	}
	if pendingRevocation {
		return nil, ErrBrokerSyncPending
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := tx.ExecContext(ctx, `UPDATE enrollments SET owner_user_id=?,state='claimed',claimed_at=?,updated_at=? WHERE id=? AND state='pending'`,
		userID, now, now, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return nil, ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO enrollment_audit(actor_type,actor_id,device_id,event,created_at) VALUES('user',?,?,?,?)`,
		userID, stableID, "claimed", now); err != nil { /* audit is persisted in the same transaction */
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &EnrollmentStatus{EnrollmentID: id, State: "claimed", ExpiresAt: expires, PollInterval: 5}, nil
}

func (s *Store) PollEnrollment(ctx context.Context, enrollmentID, verifier string) (*EnrollmentStatus, *CredentialDelivery, error) {
	raw, err := base64.RawURLEncoding.DecodeString(verifier)
	if err != nil || len(raw) != 32 {
		return nil, nil, fmt.Errorf("invalid verifier")
	}
	hash := hashBytes(raw)
	var state, expires, stableID string
	var credentialID sql.NullInt64
	var escrow []byte
	var nonce []byte
	err = s.db.QueryRowContext(ctx, `SELECT state,expires_at,stable_device_id,credential_id,escrow_ciphertext,escrow_nonce FROM enrollments WHERE id=? AND verifier_hash=?`,
		enrollmentID, hash[:]).Scan(&state, &expires, &stableID, &credentialID, &escrow, &nonce)
	if err != nil {
		return nil, nil, notFound(err)
	}
	if state == "expired" {
		return nil, nil, ErrConflict
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid enrollment expiry: %w", err)
	}
	if expiry.Before(time.Now()) {
		if _, err := s.ExpirePendingEnrollments(ctx); err != nil {
			return nil, nil, err
		}
		return nil, nil, ErrConflict
	}
	if state == "pending" {
		return &EnrollmentStatus{EnrollmentID: enrollmentID, State: "pending", ExpiresAt: expires, PollInterval: 5}, nil, nil
	}
	if state == "claimed" {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, nil, err
		}
		defer tx.Rollback()
		apiTokenBytes, err := randomBytes(32)
		if err != nil {
			return nil, nil, err
		}
		apiToken := encodeToken(apiTokenBytes)
		apiHash := hashBytes([]byte(apiToken))
		now := time.Now().UTC().Format(time.RFC3339Nano)
		res, err := tx.ExecContext(ctx, `INSERT INTO device_credentials(device_id,token_hash,created_at) VALUES(?,?,?)`, stableID, apiHash[:], now)
		if err != nil {
			return nil, nil, err
		}
		credentialID, err := res.LastInsertId()
		if err != nil {
			return nil, nil, err
		}
		mqttPasswordBytes, err := randomBytes(32)
		if err != nil {
			return nil, nil, err
		}
		mqttPassword := encodeToken(mqttPasswordBytes)
		mqttUsername := "device-" + uuid.NewString()
		mqttHash := hashBytes([]byte(mqttPassword))
		if _, err := tx.ExecContext(ctx, `INSERT INTO broker_credentials(device_id,username,password_hash,state,created_at,
			sync_generation,sync_next_attempt_at) VALUES(?,?,?,?,?,1,?)`,
			stableID, mqttUsername, mqttHash[:], "pending", now, now); err != nil {
			return nil, nil, err
		}
		delivery := CredentialDelivery{DeviceID: stableID}
		delivery.API.Token = apiToken
		delivery.MQTT.Username = mqttUsername
		delivery.MQTT.Password = mqttPassword
		delivery.MQTT.SubscribeTopic = "launch/status/"
		plain, err := json.Marshal(delivery)
		if err != nil {
			return nil, nil, err
		}
		escrowCipher, nonce, err := s.encryptEscrow(plain)
		if err != nil {
			return nil, nil, err
		}
		ackBytes, err := randomBytes(32)
		if err != nil {
			return nil, nil, err
		}
		ackHash := hashBytes(ackBytes)
		res, err = tx.ExecContext(ctx, `UPDATE enrollments SET state='credentials_pending',credential_id=?,escrow_ciphertext=?,escrow_nonce=?,ack_token_hash=?,updated_at=? WHERE id=? AND state='claimed'`,
			credentialID, escrowCipher, nonce, ackHash[:], now, enrollmentID)
		if err != nil {
			return nil, nil, err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return nil, nil, ErrConflict
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		return &EnrollmentStatus{EnrollmentID: enrollmentID, State: "credentials_pending", ExpiresAt: expires, PollInterval: 5}, &delivery, nil
	}
	if state == "credentials_pending" {
		if len(escrow) == 0 || len(nonce) == 0 {
			return nil, nil, fmt.Errorf("credential escrow is missing")
		}
		plain, err := s.decryptEscrow(escrow, nonce)
		if err != nil {
			return nil, nil, fmt.Errorf("decrypt credential escrow: %w", err)
		}
		var delivery CredentialDelivery
		if err := json.Unmarshal(plain, &delivery); err != nil {
			return nil, nil, fmt.Errorf("decode credential escrow: %w", err)
		}
		return &EnrollmentStatus{EnrollmentID: enrollmentID, State: state, ExpiresAt: expires, PollInterval: 5}, &delivery, nil
	}
	return &EnrollmentStatus{EnrollmentID: enrollmentID, State: state, ExpiresAt: expires, PollInterval: 5}, nil, nil
}

func (s *Store) AcknowledgeEnrollment(ctx context.Context, enrollmentID, verifier, apiToken string) (*EnrollmentStatus, error) {
	raw, err := base64.RawURLEncoding.DecodeString(verifier)
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("invalid verifier")
	}
	verifierHash := hashBytes(raw)
	apiRaw, err := base64.RawURLEncoding.DecodeString(apiToken)
	if err != nil || len(apiRaw) != 32 {
		return nil, fmt.Errorf("invalid token")
	}
	apiHash := hashBytes([]byte(apiToken))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var state, expires, stableID string
	var credentialID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT state,expires_at,credential_id,stable_device_id FROM enrollments WHERE id=? AND verifier_hash=?`, enrollmentID, verifierHash[:]).
		Scan(&state, &expires, &credentialID, &stableID)
	if err != nil {
		return nil, notFound(err)
	}
	if state == "expired" {
		return nil, ErrEnrollmentExpired
	}
	if (state != "credentials_pending" && state != "active") || !credentialID.Valid {
		return nil, ErrConflict
	}
	var count int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_credentials WHERE id=? AND token_hash=? AND revoked_at IS NULL`, credentialID.Int64, apiHash[:]).Scan(&count)
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, ErrNotFound
	}
	if state == "active" {
		return &EnrollmentStatus{EnrollmentID: enrollmentID, State: "active", ExpiresAt: expires, PollInterval: 5}, tx.Commit()
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return nil, fmt.Errorf("invalid enrollment expiry: %w", err)
	}
	if !expiry.After(time.Now()) {
		return nil, ErrEnrollmentExpired
	}
	pendingRelease, err := pendingDeviceReleaseTx(ctx, tx, stableID)
	if err != nil {
		return nil, err
	}
	if pendingRelease {
		return nil, ErrConflict
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := tx.ExecContext(ctx, `INSERT INTO device_ownership(device_id,owner_user_id,claimed_at,updated_at)
		SELECT stable_device_id,owner_user_id,claimed_at,? FROM enrollments
		WHERE id=? AND state='credentials_pending' AND owner_user_id IS NOT NULL
		ON CONFLICT(device_id) DO NOTHING`, now, enrollmentID)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE broker_credentials SET state='active',
		sync_generation=sync_generation+1,sync_next_attempt_at=?,sync_error=NULL
		WHERE id=? AND state='pending'`, now, credentialID.Int64); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE enrollments SET state='active',escrow_ciphertext=NULL,escrow_nonce=NULL,ack_token_hash=NULL,updated_at=? WHERE id=? AND state='credentials_pending'`, now, enrollmentID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &EnrollmentStatus{EnrollmentID: enrollmentID, State: "active", ExpiresAt: expires, PollInterval: 5}, nil
}

func (s *Store) encryptEscrow(plain []byte) ([]byte, []byte, error) {
	block, err := aes.NewCipher(s.enrollmentKey)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plain, nil), nonce, nil
}

func (s *Store) decryptEscrow(ciphertext, nonce []byte) ([]byte, error) {
	block, err := aes.NewCipher(s.enrollmentKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}

func hashPassword(password string) (string, error) {
	salt, err := randomBytes(16)
	if err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=4$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	saltText, hashText := parts[4], parts[5]
	salt, err := base64.RawStdEncoding.DecodeString(saltText)
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(hashText)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, uint32(len(want)))
	if len(got) != len(want) {
		return false
	}
	var diff byte
	for i := range got {
		diff |= got[i] ^ want[i]
	}
	return diff == 0
}

func (s *Store) CreateAdminOrCustomer(ctx context.Context, email, password, role string) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || len(email) > 254 || len(password) < 12 {
		return nil, fmt.Errorf("invalid account")
	}
	if role != "customer" && role != "admin" {
		return nil, fmt.Errorf("invalid role")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `INSERT INTO users(id,email,password_hash,role,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		id, email, hash, role, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, ErrConflict
		}
		return nil, err
	}
	return &User{ID: id, Email: email, Role: role}, nil
}

func (s *Store) SignIn(ctx context.Context, email, password string) (*CustomerSession, *User, error) {
	return s.signIn(ctx, email, password, "")
}

func (s *Store) SignInCustomer(ctx context.Context, email, password string) (*CustomerSession, *User, error) {
	return s.signIn(ctx, email, password, "customer")
}

func (s *Store) signIn(ctx context.Context, email, password, requiredRole string) (*CustomerSession, *User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var id, hash, role, disabled string
	err := s.db.QueryRowContext(ctx, `SELECT id,password_hash,role,COALESCE(disabled_at,'') FROM users WHERE email=?`, email).
		Scan(&id, &hash, &role, &disabled)
	if err != nil {
		return nil, nil, notFound(err)
	}
	if disabled != "" || (requiredRole != "" && role != requiredRole) {
		return nil, nil, ErrConflict
	}
	if !verifyPassword(password, hash) {
		return nil, nil, ErrNotFound
	}
	tokenBytes, err := randomBytes(32)
	if err != nil {
		return nil, nil, err
	}
	csrfBytes, err := randomBytes(32)
	if err != nil {
		clear(tokenBytes)
		return nil, nil, err
	}
	token := encodeToken(tokenBytes)
	csrf := encodeToken(csrfBytes)
	tokenHash := hashBytes([]byte(token))
	csrfHash := hashBytes([]byte(csrf))
	now := time.Now().UTC()
	expires := now.Add(sessionLifetime)
	sessionID := uuid.NewString()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO customer_sessions(id,token_hash,csrf_hash,user_id,expires_at,created_at) VALUES(?,?,?,?,?,?)`,
		sessionID, tokenHash[:], csrfHash[:], id, expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		return nil, nil, err
	}
	return &CustomerSession{Token: token, CSRFToken: csrf, UserID: id, ExpiresAt: expires.Format(time.RFC3339Nano)}, &User{ID: id, Email: email, Role: role}, nil
}

func (s *Store) AuthenticateCustomerSession(ctx context.Context, token string) (*User, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, "", ErrNotFound
	}
	hash := hashBytes([]byte(token))
	var csrf string
	var userID, expires, role, email, disabled string
	err = s.db.QueryRowContext(ctx, `SELECT cs.user_id,cs.expires_at,u.role,u.email,COALESCE(u.disabled_at,''),hex(cs.csrf_hash) FROM customer_sessions cs JOIN users u ON u.id=cs.user_id
		WHERE cs.token_hash=? AND cs.revoked_at IS NULL`, hash[:]).
		Scan(&userID, &expires, &role, &email, &disabled, &csrf)
	if err != nil {
		return nil, "", notFound(err)
	}
	if disabled != "" {
		return nil, "", ErrConflict
	}
	expiry, _ := time.Parse(time.RFC3339Nano, expires)
	if expiry.Before(time.Now()) {
		return nil, "", ErrConflict
	}
	return &User{ID: userID, Email: email, Role: role}, csrf, nil
}

func (s *Store) SignOut(ctx context.Context, token string) error {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return ErrNotFound
	}
	hash := hashBytes([]byte(token))
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `UPDATE customer_sessions SET revoked_at=? WHERE token_hash=? AND revoked_at IS NULL`, now, hash[:])
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ValidateCustomerMutation(ctx context.Context, token, csrf string) (*User, error) {
	if strings.TrimSpace(csrf) == "" {
		return nil, ErrNotFound
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrNotFound
	}
	tokenHash := hashBytes([]byte(token))
	csrfHash := hashBytes([]byte(csrf))
	var userID, expires, role, email, disabled string
	err = s.db.QueryRowContext(ctx, `SELECT cs.user_id,cs.expires_at,u.role,u.email,COALESCE(u.disabled_at,'')
		FROM customer_sessions cs JOIN users u ON u.id=cs.user_id
		WHERE cs.token_hash=? AND cs.csrf_hash=? AND cs.revoked_at IS NULL`,
		tokenHash[:], csrfHash[:]).Scan(&userID, &expires, &role, &email, &disabled)
	if err != nil {
		return nil, notFound(err)
	}
	if disabled != "" {
		return nil, ErrConflict
	}
	expiry, _ := time.Parse(time.RFC3339Nano, expires)
	if expiry.Before(time.Now()) {
		return nil, ErrConflict
	}
	return &User{ID: userID, Email: email, Role: role}, nil
}

func (s *Store) RefreshCustomerCSRF(ctx context.Context, token string) (*User, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, "", ErrNotFound
	}
	csrfBytes, err := randomBytes(32)
	if err != nil {
		return nil, "", err
	}
	csrf := encodeToken(csrfBytes)
	tokenHash := hashBytes([]byte(token))
	csrfHash := hashBytes([]byte(csrf))
	var userID, email, role, disabled, expires string
	result, err := s.db.ExecContext(ctx, `UPDATE customer_sessions
		SET csrf_hash=?
		WHERE token_hash=? AND revoked_at IS NULL
		  AND expires_at > strftime('%Y-%m-%dT%H:%M:%fZ','now')
		  AND user_id IN (SELECT id FROM users WHERE disabled_at IS NULL)`,
		csrfHash[:], tokenHash[:])
	if err != nil {
		return nil, "", err
	}
	updated, err := result.RowsAffected()
	if err != nil || updated != 1 {
		return nil, "", ErrNotFound
	}
	err = s.db.QueryRowContext(ctx, `SELECT cs.user_id,cs.expires_at,u.role,u.email,COALESCE(u.disabled_at,'')
		FROM customer_sessions cs JOIN users u ON u.id=cs.user_id
		WHERE cs.token_hash=? AND cs.csrf_hash=? AND cs.revoked_at IS NULL`,
		tokenHash[:], csrfHash[:]).Scan(&userID, &expires, &role, &email, &disabled)
	if err != nil || disabled != "" {
		if err != nil {
			return nil, "", notFound(err)
		}
		return nil, "", ErrNotFound
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || !time.Now().Before(expiry) {
		return nil, "", ErrNotFound
	}
	return &User{ID: userID, Email: email, Role: role}, csrf, nil
}

func (s *Store) CreateInvitation(ctx context.Context, createdBy, email string) (string, string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !validInvitationEmail(email) {
		return "", "", fmt.Errorf("invalid email")
	}
	secretBytes, err := randomBytes(32)
	if err != nil {
		return "", "", err
	}
	secret := encodeToken(secretBytes)
	hash := hashBytes(secretBytes)
	id := uuid.NewString()
	now := time.Now().UTC()
	expires := now.Add(24 * time.Hour)
	_, err = s.db.ExecContext(ctx, `INSERT INTO invitations(id,email,verifier_hash,created_by,expires_at,created_at) VALUES(?,?,?,?,?,?)`,
		id, email, hash[:], createdBy, expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return "", "", err
	}
	return id, secret, nil
}

func validInvitationEmail(value string) bool {
	if value == "" || len(value) > 254 || strings.ContainsAny(value, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value
}

func (s *Store) SetInvitationDelivery(ctx context.Context, invitationID, status string) error {
	if status != "sent" && status != "failed" {
		return fmt.Errorf("invalid invitation delivery status")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	revokedAt := any(nil)
	if status == "failed" {
		revokedAt = now
	}
	result, err := s.db.ExecContext(ctx, `UPDATE invitations
		SET delivery_status=?, revoked_at=CASE WHEN ?='failed' THEN ? ELSE revoked_at END
		WHERE id=? AND used_at IS NULL`,
		status, status, revokedAt, invitationID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListInvitations(ctx context.Context) ([]Invitation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,email,
		CASE
			WHEN used_at IS NOT NULL THEN 'accepted'
			WHEN delivery_status='failed' THEN 'failed_to_send'
			WHEN revoked_at IS NOT NULL THEN 'revoked'
			WHEN expires_at <= ? THEN 'expired'
			ELSE 'pending'
		END,
		expires_at,created_at
		FROM invitations ORDER BY created_at DESC LIMIT 200`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	invitations := make([]Invitation, 0)
	for rows.Next() {
		var invitation Invitation
		if err := rows.Scan(&invitation.ID, &invitation.Email, &invitation.State, &invitation.ExpiresAt, &invitation.CreatedAt); err != nil {
			return nil, err
		}
		invitations = append(invitations, invitation)
	}
	return invitations, rows.Err()
}

func (s *Store) ResendInvitation(ctx context.Context, invitationID string) (string, string, error) {
	secretBytes, err := randomBytes(32)
	if err != nil {
		return "", "", err
	}
	secret := encodeToken(secretBytes)
	secretHash := hashBytes(secretBytes)
	now := time.Now().UTC()
	expires := now.Add(24 * time.Hour)
	result, err := s.db.ExecContext(ctx, `UPDATE invitations SET verifier_hash=?,expires_at=?,revoked_at=NULL,delivery_status='pending'
		WHERE id=? AND used_at IS NULL`, secretHash[:], expires.Format(time.RFC3339Nano), invitationID)
	if err != nil {
		return "", "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", "", err
	}
	if n != 1 {
		return "", "", ErrNotFound
	}
	var email string
	if err := s.db.QueryRowContext(ctx, `SELECT email FROM invitations WHERE id=?`, invitationID).Scan(&email); err != nil {
		return "", "", err
	}
	return email, secret, nil
}

func (s *Store) AcceptInvitation(ctx context.Context, invitationID, secret, email, password string) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(password) < 12 || len(password) > 1024 {
		return nil, fmt.Errorf("invalid password")
	}
	secretBytes, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(secretBytes) != 32 {
		return nil, ErrNotFound
	}
	hash := hashBytes(secretBytes)
	var storedEmail, expires, used, revoked, deliveryStatus string
	err = s.db.QueryRowContext(ctx, `SELECT email,expires_at,COALESCE(used_at,''),COALESCE(revoked_at,''),delivery_status
		FROM invitations WHERE id=? AND verifier_hash=?`, invitationID, hash[:]).
		Scan(&storedEmail, &expires, &used, &revoked, &deliveryStatus)
	if err != nil {
		return nil, notFound(err)
	}
	if used != "" || revoked != "" || deliveryStatus != "sent" {
		return nil, ErrConflict
	}
	expiry, _ := time.Parse(time.RFC3339Nano, expires)
	if expiry.Before(time.Now()) {
		return nil, ErrConflict
	}
	if email != storedEmail {
		return nil, ErrNotFound
	}
	passwordHash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := tx.ExecContext(ctx, `UPDATE invitations SET used_at=? WHERE id=? AND verifier_hash=?
		AND used_at IS NULL AND revoked_at IS NULL AND delivery_status='sent' AND expires_at>?`,
		now, invitationID, hash[:], now)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return nil, ErrConflict
	}
	userID := uuid.NewString()
	if _, err := tx.ExecContext(ctx, `INSERT INTO users(id,email,password_hash,role,created_at,updated_at)
		VALUES(?,?,?,'customer',?,?)`, userID, storedEmail, passwordHash, now, now); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, ErrConflict
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	user := &User{ID: userID, Email: storedEmail, Role: "customer"}
	return user, nil
}

func (s *Store) ListOwnedDevices(ctx context.Context, userID string) ([]OwnedDevice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,d.display_name,d.last_heartbeat_received_at,d.created_at,d.updated_at,c.configuration,
		COALESCE((SELECT e.state FROM enrollments e
			WHERE e.stable_device_id=d.id AND e.owner_user_id=o.owner_user_id
			ORDER BY e.created_at DESC LIMIT 1),'active')
		FROM devices d JOIN device_ownership o ON o.device_id=d.id
		LEFT JOIN device_saved_configurations c ON c.device_id=d.id
		WHERE o.owner_user_id=? ORDER BY d.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := make([]OwnedDevice, 0)
	for rows.Next() {
		var device OwnedDevice
		var displayName, heartbeat, configuration sql.NullString
		if err := rows.Scan(&device.ID, &displayName, &heartbeat, &device.CreatedAt, &device.UpdatedAt, &configuration, &device.EnrollmentState); err != nil {
			return nil, err
		}
		if configuration.Valid {
			device.Configuration = json.RawMessage(configuration.String)
			status := "assumed"
			device.ConfigurationStatus = &status
		}
		if displayName.Valid {
			device.DisplayName = &displayName.String
		}
		if heartbeat.Valid {
			value := normalizeDeviceTimestamp(heartbeat.String)
			device.LastHeartbeatReceivedAt = &value
		}
		device.CreatedAt = normalizeDeviceTimestamp(device.CreatedAt)
		device.UpdatedAt = normalizeDeviceTimestamp(device.UpdatedAt)
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

func (s *Store) UpdateOwnedDeviceName(ctx context.Context, userID, deviceID string, displayName *string) (domain.Device, error) {
	if !ValidDeviceID(deviceID) {
		return domain.Device{}, fmt.Errorf("invalid device ID")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `UPDATE devices SET display_name=?,updated_at=?
		WHERE id=? AND EXISTS (SELECT 1 FROM device_ownership WHERE device_id=? AND owner_user_id=?)`,
		displayName, now, deviceID, deviceID, userID)
	if err != nil {
		return domain.Device{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Device{}, err
	}
	if affected != 1 {
		return domain.Device{}, ErrNotFound
	}
	return s.GetDevice(ctx, deviceID)
}

func (s *Store) RevokeInvitation(ctx context.Context, invitationID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `UPDATE invitations SET revoked_at=? WHERE id=? AND used_at IS NULL AND revoked_at IS NULL`, now, invitationID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetUserDisabled(ctx context.Context, userID string, disabled bool) error {
	now := sql.NullString{}
	if disabled {
		now.String = time.Now().UTC().Format(time.RFC3339Nano)
		now.Valid = true
	}
	result, err := s.db.ExecContext(ctx, `UPDATE users SET disabled_at=?,updated_at=? WHERE id=?`,
		now, time.Now().UTC().Format(time.RFC3339Nano), userID)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return ErrNotFound
	}
	if disabled {
		_, _ = s.db.ExecContext(ctx, `UPDATE customer_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`,
			time.Now().UTC().Format(time.RFC3339Nano), userID)
	}
	return nil
}
