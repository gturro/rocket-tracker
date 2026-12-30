package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode"
)

type DeviceCredential struct {
	ID        int64
	CreatedAt string
	RevokedAt sql.NullString
}

func ValidDeviceID(id string) bool {
	if id == "" || len(id) > 96 || strings.TrimSpace(id) != id {
		return false
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (s *Store) RegisterDevice(ctx context.Context, id string) error {
	return s.CreateDevice(ctx, id, nil)
}

func (s *Store) CreateDevice(ctx context.Context, id string, displayName *string) error {
	if !ValidDeviceID(id) {
		return fmt.Errorf("invalid device ID")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO devices(id, display_name, created_at, updated_at)
		VALUES (?, ?, ?, ?)`, id, displayName, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: devices.id") {
		return ErrConflict
	}
	return err
}

// IssueDeviceToken returns the secret only to the caller; only its hash is stored.
func (s *Store) IssueDeviceToken(ctx context.Context, deviceID string) (int64, string, error) {
	if !ValidDeviceID(deviceID) {
		return 0, "", fmt.Errorf("invalid device ID")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return 0, "", fmt.Errorf("generate device token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO device_credentials(device_id, token_hash, created_at)
		SELECT id, ?, ? FROM devices WHERE id = ?`,
		hash[:], time.Now().UTC().Format(time.RFC3339Nano), deviceID)
	if err != nil {
		return 0, "", fmt.Errorf("store credential: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, "", err
	}
	if affected != 1 {
		return 0, "", ErrNotFound
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return id, token, nil
}

func (s *Store) AuthenticateDeviceToken(ctx context.Context, token string) (string, error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return "", ErrNotFound
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return "", ErrNotFound
	}
	hash := sha256.Sum256([]byte(token))
	var id string
	err = s.db.QueryRowContext(ctx, `
		SELECT device_id FROM device_credentials AS c
		WHERE token_hash = ? AND revoked_at IS NULL
		AND NOT EXISTS (
			SELECT 1 FROM enrollments AS e WHERE e.credential_id = c.id AND e.state != 'active'
		)`,
		hash[:]).Scan(&id)
	return id, notFound(err)
}

func (s *Store) ListDeviceCredentials(ctx context.Context, deviceID string) ([]DeviceCredential, error) {
	if !ValidDeviceID(deviceID) {
		return nil, fmt.Errorf("invalid device ID")
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM devices WHERE id = ?`, deviceID).Scan(&exists); err != nil {
		return nil, notFound(err)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, created_at, revoked_at FROM device_credentials
		WHERE device_id = ? ORDER BY id`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var credentials []DeviceCredential
	for rows.Next() {
		var credential DeviceCredential
		if err := rows.Scan(&credential.ID, &credential.CreatedAt, &credential.RevokedAt); err != nil {
			return nil, err
		}
		credentials = append(credentials, credential)
	}
	return credentials, rows.Err()
}

func (s *Store) RevokeDeviceCredential(ctx context.Context, deviceID string, credentialID int64) error {
	if !ValidDeviceID(deviceID) || credentialID < 1 {
		return fmt.Errorf("invalid device or credential ID")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `
		UPDATE device_credentials SET revoked_at = ?
		WHERE device_id = ? AND id = ? AND revoked_at IS NULL`,
		now, deviceID, credentialID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE enrollments SET state='revoked',escrow_ciphertext=NULL,
		escrow_nonce=NULL,ack_token_hash=NULL,updated_at=?
		WHERE credential_id=? AND state IN ('pending','claimed','credentials_pending','active')`,
		now, credentialID); err != nil {
		return err
	}
	if err := revokeBrokerCredentialsForDevice(ctx, tx, deviceID, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RevokeAllDeviceCredentials(ctx context.Context, deviceID string) (int64, error) {
	if !ValidDeviceID(deviceID) {
		return 0, fmt.Errorf("invalid device ID")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM devices WHERE id = ?`, deviceID).Scan(&exists); err != nil {
		return 0, notFound(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `
		UPDATE device_credentials SET revoked_at = ?
		WHERE device_id = ? AND revoked_at IS NULL`,
		now, deviceID)
	if err != nil {
		return 0, err
	}
	if err := revokeBrokerCredentialsForDevice(ctx, tx, deviceID, now); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE enrollments SET state='revoked',escrow_ciphertext=NULL,
		escrow_nonce=NULL,ack_token_hash=NULL,updated_at=?
		WHERE stable_device_id=? AND state IN ('pending','claimed','credentials_pending','active')`,
		now, deviceID); err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}
