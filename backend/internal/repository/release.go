package repository

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"math/big"
	"time"

	"github.com/google/uuid"
)

func (s *Store) RequestDeviceRelease(ctx context.Context, userID, deviceID string) (string, error) {
	return s.requestDeviceRelease(ctx, userID, deviceID, false)
}

func (s *Store) RequestAdminDeviceRelease(ctx context.Context, deviceID string) (string, error) {
	return s.requestDeviceRelease(ctx, "", deviceID, true)
}

func (s *Store) requestDeviceRelease(ctx context.Context, userID, deviceID string, admin bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var ownerID sql.NullString
	var hasFactoryIdentity, hasCredential bool
	err = tx.QueryRowContext(ctx, `SELECT o.owner_user_id,
		EXISTS(SELECT 1 FROM factory_devices f WHERE f.stable_device_id=d.id AND f.revoked_at IS NULL),
		EXISTS(SELECT 1 FROM device_credentials c WHERE c.device_id=d.id AND c.revoked_at IS NULL
			AND NOT EXISTS(SELECT 1 FROM enrollments e WHERE e.credential_id=c.id AND e.state!='active'))
		FROM devices d LEFT JOIN device_ownership o ON o.device_id=d.id
		WHERE d.id=? AND (? OR o.owner_user_id=?)`,
		deviceID, admin, userID).Scan(&ownerID, &hasFactoryIdentity, &hasCredential)
	if err != nil {
		return "", notFound(err)
	}
	var existing string
	err = tx.QueryRowContext(ctx, `SELECT id FROM device_releases
		WHERE device_id=? AND owner_user_id IS ? AND completed_at IS NULL`, deviceID, ownerID).Scan(&existing)
	if err == nil {
		return existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if !hasFactoryIdentity || !hasCredential {
		return "", ErrConflict
	}
	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO device_releases(id,device_id,owner_user_id,created_at)
		VALUES(?,?,?,?)`, id, deviceID, ownerID, now); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func pendingDeviceReleaseTx(ctx context.Context, tx *sql.Tx, deviceID string) (bool, error) {
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM device_releases WHERE device_id=? AND completed_at IS NULL)`, deviceID).Scan(&pending)
	return pending, err
}

func (s *Store) PendingDeviceRelease(ctx context.Context, deviceID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM device_releases WHERE device_id=? AND completed_at IS NULL`, deviceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Store) AcknowledgeDeviceRelease(ctx context.Context, factoryID, releaseID, challengeID, nonce string, signature []byte) error {
	raw, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil || len(raw) != 32 {
		return ErrNotFound
	}
	nonceHash := hashBytes(raw)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var publicKey []byte
	var deviceID, expires string
	var consumed, revoked, completed, releaseOwner sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT f.public_key,f.stable_device_id,f.revoked_at,c.expires_at,c.consumed_at,r.completed_at,r.owner_user_id
		FROM factory_devices f JOIN enrollment_challenges c ON c.factory_id=f.factory_id
		JOIN device_releases r ON r.device_id=f.stable_device_id
		WHERE f.factory_id=? AND c.id=? AND c.nonce_hash=? AND r.id=?`,
		factoryID, challengeID, nonceHash[:], releaseID).Scan(&publicKey, &deviceID, &revoked, &expires, &consumed, &completed, &releaseOwner)
	if err != nil {
		return notFound(err)
	}
	expiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return err
	}
	if revoked.Valid || !expiry.After(time.Now()) {
		return ErrConflict
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), publicKey)
	digest := sha256.Sum256([]byte("release-v1\n" + factoryID + "\n" + releaseID + "\n" + challengeID + "\n" + nonce))
	if x == nil || len(signature) != 64 || !ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, digest[:],
		new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return ErrNotFound
	}
	if consumed.Valid {
		if completed.Valid {
			return tx.Commit()
		}
		return ErrConflict
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `UPDATE enrollment_challenges SET consumed_at=? WHERE id=? AND consumed_at IS NULL`, now, challengeID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	if !completed.Valid {
		result, err = tx.ExecContext(ctx, `DELETE FROM device_ownership WHERE device_id=? AND owner_user_id=(SELECT owner_user_id FROM device_releases WHERE id=?)`, deviceID, releaseID)
		if err != nil {
			return err
		}
		n, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if releaseOwner.Valid && n != 1 {
			return ErrConflict
		}
		if !releaseOwner.Valid {
			var owned bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_ownership WHERE device_id=?)`, deviceID).Scan(&owned); err != nil {
				return err
			}
			if owned {
				return ErrConflict
			}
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id=?`, deviceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_saved_configurations SET configuration=json_remove(configuration,'$.wifi')
			WHERE device_id=?`, deviceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_releases SET completed_at=? WHERE id=?`, now, releaseID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO enrollment_audit(actor_type,device_id,event,created_at) VALUES('device',?,'released',?)`, deviceID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
