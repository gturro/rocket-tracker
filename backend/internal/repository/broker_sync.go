package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type BrokerSyncOperation struct {
	CredentialID int64
	Generation   int64
	DeviceID     string
	Username     string
	DesiredState string
	Password     string
}

func revokeBrokerCredentialsForDevice(ctx context.Context, tx *sql.Tx, deviceID, now string) error {
	_, err := tx.ExecContext(ctx, `UPDATE broker_credentials SET state='revoked',revoked_at=?,
		sync_generation=sync_generation+1,sync_next_attempt_at=?,sync_error=NULL
		WHERE device_id=? AND state!='revoked'`, now, now, deviceID)
	return err
}

func (s *Store) ClaimBrokerSyncOperation(ctx context.Context) (*BrokerSyncOperation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339Nano)
	var operation BrokerSyncOperation
	err = tx.QueryRowContext(ctx, `SELECT id,sync_generation,device_id,username,state
		FROM broker_credentials
		WHERE sync_generation>synced_generation
		  AND sync_next_attempt_at<=?
		  AND (sync_lease_until IS NULL OR sync_lease_until<=?)
		ORDER BY sync_next_attempt_at,id LIMIT 1`, nowText, nowText).
		Scan(&operation.CredentialID, &operation.Generation, &operation.DeviceID, &operation.Username, &operation.DesiredState)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	leaseUntil := now.Add(30 * time.Second).Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `UPDATE broker_credentials SET sync_lease_until=?
		WHERE id=? AND sync_generation=? AND (sync_lease_until IS NULL OR sync_lease_until<=?)`,
		leaseUntil, operation.CredentialID, operation.Generation, nowText)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != 1 {
		return nil, tx.Commit()
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if operation.DesiredState == "pending" {
		var escrow, nonce []byte
		if err := s.db.QueryRowContext(ctx, `SELECT escrow_ciphertext,escrow_nonce
			FROM enrollments WHERE credential_id=? AND state='credentials_pending'`,
			operation.CredentialID).Scan(&escrow, &nonce); err != nil {
			return &operation, fmt.Errorf("load broker credential escrow: %w", err)
		}
		plain, err := s.decryptEscrow(escrow, nonce)
		if err != nil {
			return &operation, fmt.Errorf("decrypt broker credential escrow: %w", err)
		}
		var delivery CredentialDelivery
		if err := json.Unmarshal(plain, &delivery); err != nil {
			return &operation, fmt.Errorf("decode broker credential escrow: %w", err)
		}
		if delivery.MQTT.Username != operation.Username || delivery.MQTT.Password == "" {
			return &operation, fmt.Errorf("broker credential escrow does not match the pending client")
		}
		operation.Password = delivery.MQTT.Password
	}
	return &operation, nil
}

func (s *Store) MarkBrokerSyncApplied(ctx context.Context, credentialID, generation int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE broker_credentials SET
		synced_generation=CASE WHEN synced_generation<? THEN ? ELSE synced_generation END,
		sync_attempts=0,sync_next_attempt_at='',sync_error=NULL,sync_lease_until=NULL
		WHERE id=?`, generation, generation, credentialID)
	return err
}

func (s *Store) MarkBrokerSyncFailed(ctx context.Context, credentialID int64, cause error) error {
	var attempts int
	if err := s.db.QueryRowContext(ctx, `SELECT sync_attempts FROM broker_credentials WHERE id=?`, credentialID).Scan(&attempts); err != nil {
		return err
	}
	delay := time.Second << min(attempts, 8)
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	message := "broker synchronization failed"
	if cause != nil {
		message = strings.TrimSpace(cause.Error())
	}
	if len(message) > 256 {
		message = message[:256]
	}
	next := time.Now().UTC().Add(delay).Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `UPDATE broker_credentials SET
		sync_attempts=sync_attempts+1,sync_next_attempt_at=?,sync_error=?,sync_lease_until=NULL
		WHERE id=?`, next, message, credentialID)
	return err
}

func (s *Store) EnrollmentBrokerSyncStatus(ctx context.Context, enrollmentID string) (string, string, bool, error) {
	var username, state string
	var generation, synced int64
	err := s.db.QueryRowContext(ctx, `SELECT c.username,c.state,c.sync_generation,c.synced_generation
		FROM enrollments e JOIN broker_credentials c ON c.id=e.credential_id
		WHERE e.id=?`, enrollmentID).Scan(&username, &state, &generation, &synced)
	if err != nil {
		return "", "", false, notFound(err)
	}
	return username, state, generation <= synced, nil
}

func (s *Store) DeviceBrokerRevocationsSynced(ctx context.Context, deviceID string) (bool, error) {
	var pending int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM broker_credentials
		WHERE device_id=? AND (state!='revoked' OR sync_generation>synced_generation)`, deviceID).Scan(&pending)
	return pending == 0, err
}

func (s *Store) RevokeBrokerCredentialsForDevice(ctx context.Context, deviceID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := revokeBrokerCredentialsForDevice(ctx, tx, deviceID, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReleaseBrokerRevocationsSynced(ctx context.Context, releaseID string) (bool, error) {
	var deviceID string
	if err := s.db.QueryRowContext(ctx, `SELECT device_id FROM device_releases WHERE id=?`, releaseID).Scan(&deviceID); err != nil {
		return false, notFound(err)
	}
	return s.DeviceBrokerRevocationsSynced(ctx, deviceID)
}

func (s *Store) HasUnconfirmedBrokerRevocations(ctx context.Context, tx *sql.Tx, deviceID string) (bool, error) {
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM broker_credentials
		WHERE device_id=? AND state='revoked' AND sync_generation>synced_generation)`, deviceID).Scan(&pending)
	return pending, err
}

func (s *Store) ExpirePendingEnrollments(ctx context.Context) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339Nano)
	rows, err := tx.QueryContext(ctx, `SELECT id,credential_id FROM enrollments
		WHERE state IN ('pending','claimed','credentials_pending') AND expires_at<=?`,
		nowText)
	if err != nil {
		return 0, err
	}
	type expiredEnrollment struct {
		id           string
		credentialID sql.NullInt64
	}
	var expired []expiredEnrollment
	for rows.Next() {
		var item expiredEnrollment
		if err := rows.Scan(&item.id, &item.credentialID); err != nil {
			rows.Close()
			return 0, err
		}
		expired = append(expired, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, item := range expired {
		if err := expireEnrollment(ctx, tx, item.id, item.credentialID, nowText); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int64(len(expired)), nil
}

func expireEnrollment(ctx context.Context, tx *sql.Tx, id string, credentialID sql.NullInt64, now string) error {
	if credentialID.Valid {
		if _, err := tx.ExecContext(ctx, `UPDATE device_credentials SET revoked_at=?
			WHERE id=? AND revoked_at IS NULL`, now, credentialID.Int64); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE broker_credentials SET state='revoked',revoked_at=?,
			sync_generation=sync_generation+1,sync_next_attempt_at=?,sync_error=NULL
			WHERE device_id=(SELECT stable_device_id FROM enrollments WHERE id=?) AND state='pending'`,
			now, now, id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE enrollments SET state='expired',
		escrow_ciphertext=NULL,escrow_nonce=NULL,ack_token_hash=NULL,updated_at=?
		WHERE id=? AND state IN ('pending','claimed','credentials_pending')`, now, id)
	return err
}

func (s *Store) CancelPendingEnrollment(ctx context.Context, deviceID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var id string
	var credentialID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT id,credential_id FROM enrollments
		WHERE stable_device_id=? AND state IN ('pending','claimed','credentials_pending')`, deviceID).
		Scan(&id, &credentialID)
	if err != nil {
		return notFound(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := expireEnrollment(ctx, tx, id, credentialID, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO enrollment_audit(actor_type,device_id,event,created_at)
		VALUES('admin',?,'cancelled',?)`, deviceID, now); err != nil {
		return err
	}
	return tx.Commit()
}
