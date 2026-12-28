package remoteconfig

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type Store struct {
	db      *sql.DB
	mu      sync.RWMutex
	pending map[string]json.RawMessage
	loadErr error
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db, pending: make(map[string]json.RawMessage)}
}

func (s *Store) Load(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT device_id, payload
		FROM pending_device_actions`)
	if err != nil {
		s.mu.Lock()
		s.loadErr = err
		s.mu.Unlock()
		return err
	}
	defer rows.Close()

	loaded := make(map[string]json.RawMessage)
	for rows.Next() {
		var deviceID, payloadText string
		if err := rows.Scan(&deviceID, &payloadText); err != nil {
			s.mu.Lock()
			s.loadErr = err
			s.mu.Unlock()
			return err
		}
		payload, err := ParsePayload([]byte(payloadText))
		if err != nil {
			s.mu.Lock()
			s.loadErr = err
			s.mu.Unlock()
			return fmt.Errorf("invalid persisted action for device %q: %w", deviceID, err)
		}
		loaded[deviceID] = payload
	}
	if err := rows.Err(); err != nil {
		s.mu.Lock()
		s.loadErr = err
		s.mu.Unlock()
		return err
	}

	s.mu.Lock()
	s.pending = loaded
	s.loadErr = nil
	s.mu.Unlock()
	return nil
}

func ParsePayload(raw []byte) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&fields); err != nil {
		return nil, errors.New("invalid JSON")
	}
	if fields == nil {
		return nil, errors.New("payload must be a JSON object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("invalid trailing JSON")
	}
	if len(fields) != 1 {
		return nil, errors.New("payload must contain exactly one field")
	}
	for name, value := range fields {
		switch name {
		case "brightness":
			rawValue := bytes.TrimSpace(value)
			if bytes.Equal(rawValue, []byte("null")) {
				return nil, errors.New("brightness must be an integer")
			}
			var brightness int
			if err := json.Unmarshal(rawValue, &brightness); err != nil {
				return nil, errors.New("brightness must be an integer")
			}
			if brightness < 0 || brightness > 255 {
				return nil, errors.New("brightness must be between 0 and 255")
			}
			return json.RawMessage(fmt.Sprintf(`{"brightness":%d}`, brightness)), nil
		case "resetNvs":
			if !bytes.Equal(bytes.TrimSpace(value), []byte("true")) {
				return nil, errors.New("resetNvs must be true")
			}
			return json.RawMessage(`{"resetNvs":true}`), nil
		default:
			return nil, errors.New("unknown action field")
		}
	}
	return nil, errors.New("invalid action")
}

func (s *Store) SetBrightness(ctx context.Context, deviceID string, brightness int) error {
	payload := json.RawMessage(fmt.Sprintf(`{"brightness":%d}`, brightness))
	return s.Publish(ctx, deviceID, payload)
}

func (s *Store) SetResetNVS(ctx context.Context, deviceID string) error {
	return s.Publish(ctx, deviceID, json.RawMessage(`{"resetNvs":true}`))
}

func (s *Store) CreateDevice(ctx context.Context, deviceID string, displayName *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := repository.New(s.db).CreateDevice(ctx, deviceID, displayName); err != nil {
		return err
	}
	delete(s.pending, deviceID)
	return nil
}

func (s *Store) Publish(ctx context.Context, deviceID string, payload json.RawMessage) error {
	normalized, err := ParsePayload(payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM devices WHERE id = ?`, deviceID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ErrNotFound
		}
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO pending_device_actions(device_id, payload, created_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			payload = excluded.payload,
			updated_at = excluded.updated_at`,
		deviceID, string(normalized), now, now); err != nil {
		return err
	}
	s.pending[deviceID] = normalized
	return nil
}

func (s *Store) PublishOwned(ctx context.Context, userID, deviceID string, payload json.RawMessage) error {
	normalized, err := ParsePayload(payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM devices d
		JOIN device_ownership o ON o.device_id=d.id
		WHERE d.id=? AND o.owner_user_id=?`, deviceID, userID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ErrNotFound
		}
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO pending_device_actions(device_id,payload,created_at,updated_at)
		VALUES(?,?,?,?) ON CONFLICT(device_id) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`,
		deviceID, string(normalized), now, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.pending[deviceID] = normalized
	return nil
}

func (s *Store) DeleteDevice(ctx context.Context, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, deviceID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return repository.ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	delete(s.pending, deviceID)
	return nil
}

func (s *Store) Pending(deviceID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.loadErr != nil {
		return false
	}
	_, ok := s.pending[deviceID]
	return ok
}

func (s *Store) Consume(ctx context.Context, deviceID string) (json.RawMessage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return nil, false, s.loadErr
	}
	payload, ok := s.pending[deviceID]
	if !ok {
		return nil, false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var persisted string
	if err := tx.QueryRowContext(ctx,
		`SELECT payload FROM pending_device_actions WHERE device_id = ?`, deviceID).Scan(&persisted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			delete(s.pending, deviceID)
			return nil, false, nil
		}
		return nil, false, err
	}
	current, err := ParsePayload([]byte(persisted))
	if err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	delete(s.pending, deviceID)
	if !bytes.Equal(payload, current) {
		payload = current
	}
	return append(json.RawMessage(nil), payload...), true, nil
}

func (s *Store) Clear(ctx context.Context, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	delete(s.pending, deviceID)
	return nil
}
