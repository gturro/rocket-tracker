package remoteconfig

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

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
		fields, err := parseQueuedActions([]byte(payloadText))
		if err != nil {
			s.mu.Lock()
			s.loadErr = err
			s.mu.Unlock()
			return fmt.Errorf("invalid persisted action for device %q: %w", deviceID, err)
		}
		payload, err := json.Marshal(fields)
		if err != nil {
			s.mu.Lock()
			s.loadErr = err
			s.mu.Unlock()
			return fmt.Errorf("encode persisted action for device %q: %w", deviceID, err)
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

func parseQueuedActions(raw []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&fields); err != nil || len(fields) == 0 {
		return nil, errors.New("invalid queued actions")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("invalid trailing JSON")
	}
	for name, value := range fields {
		action, err := json.Marshal(map[string]json.RawMessage{name: value})
		if err != nil {
			return nil, err
		}
		normalized, err := ParsePayload(action)
		if err != nil {
			return nil, err
		}
		var normalizedFields map[string]json.RawMessage
		if err := json.Unmarshal(normalized, &normalizedFields); err != nil {
			return nil, err
		}
		fields[name] = normalizedFields[name]
	}
	return fields, nil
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
		case "timezone":
			var action struct {
				Name      string `json:"name"`
				POSIXRule string `json:"posixRule"`
			}
			if err := decodeAction(value, &action); err != nil {
				return nil, errors.New("timezone must contain only name and posixRule")
			}
			if action.Name == "" || len(action.Name) > 255 || strings.TrimSpace(action.Name) != action.Name || action.Name == "Local" {
				return nil, errors.New("timezone name must be a valid IANA timezone")
			}
			if _, err := time.LoadLocation(action.Name); err != nil {
				return nil, errors.New("timezone name must be a valid IANA timezone")
			}
			if action.POSIXRule == "" || len(action.POSIXRule) > 128 || !isPOSIXRuleText(action.POSIXRule) {
				return nil, errors.New("timezone posixRule must be non-empty ASCII without whitespace")
			}
			return marshalAction(name, action)
		case "timeFormat":
			var action string
			if err := json.Unmarshal(value, &action); err != nil {
				return nil, errors.New("timeFormat must be 12-hour or 24-hour")
			}
			if action != "12-hour" && action != "24-hour" {
				return nil, errors.New("timeFormat must be 12-hour or 24-hour")
			}
			return marshalAction(name, action)
		case "dateFormat":
			var action string
			if err := json.Unmarshal(value, &action); err != nil {
				return nil, errors.New("dateFormat must be DD/MM, MM/DD, or YYYY-MM-DD")
			}
			switch action {
			case "DD/MM", "MM/DD", "YYYY-MM-DD":
				return marshalAction(name, action)
			default:
				return nil, errors.New("dateFormat must be DD/MM, MM/DD, or YYYY-MM-DD")
			}
		case "nightBrightness":
			var request struct {
				Enabled    *bool   `json:"enabled"`
				Start      *string `json:"start"`
				End        *string `json:"end"`
				Brightness *int    `json:"brightness"`
			}
			if err := decodeAction(value, &request); err != nil {
				return nil, errors.New("nightBrightness has invalid fields")
			}
			if request.Enabled == nil || request.Start == nil || request.End == nil || request.Brightness == nil {
				return nil, errors.New("nightBrightness requires enabled, start, end, and brightness")
			}
			if !validLocalTime(*request.Start) || !validLocalTime(*request.End) {
				return nil, errors.New("nightBrightness start and end must use HH:MM")
			}
			if *request.Start == *request.End {
				return nil, errors.New("nightBrightness start and end must differ")
			}
			if *request.Brightness < 0 || *request.Brightness > 255 {
				return nil, errors.New("nightBrightness brightness must be between 0 and 255")
			}
			action := struct {
				Enabled    bool   `json:"enabled"`
				Start      string `json:"start"`
				End        string `json:"end"`
				Brightness int    `json:"brightness"`
			}{*request.Enabled, *request.Start, *request.End, *request.Brightness}
			return marshalAction(name, action)
		case "wifi":
			var request struct {
				SSID     *string `json:"ssid"`
				Password *string `json:"password"`
			}
			if err := decodeAction(value, &request); err != nil {
				return nil, errors.New("wifi must contain only ssid and password")
			}
			if request.SSID == nil || request.Password == nil {
				return nil, errors.New("wifi requires ssid and password")
			}
			if len(*request.SSID) == 0 || len(*request.SSID) > 32 || strings.IndexByte(*request.SSID, 0) >= 0 {
				return nil, errors.New("wifi ssid must contain 1 to 32 bytes")
			}
			if len(*request.Password) > 64 || strings.IndexByte(*request.Password, 0) >= 0 {
				return nil, errors.New("wifi password must contain at most 64 bytes and no NUL")
			}
			return marshalAction(name, struct {
				SSID     string `json:"ssid"`
				Password string `json:"password"`
			}{*request.SSID, *request.Password})
		default:
			return nil, errors.New("unknown action field")
		}
	}
	return nil, errors.New("invalid action")
}

func decodeAction(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("invalid trailing JSON")
	}
	return nil
}

func marshalAction(name string, value any) (json.RawMessage, error) {
	payload, err := json.Marshal(map[string]any{name: value})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

func isPOSIXRuleText(rule string) bool {
	for _, char := range rule {
		if char < '!' || char > '~' {
			return false
		}
	}
	return true
}

func validLocalTime(value string) bool {
	parsed, err := time.Parse("15:04", value)
	return err == nil && parsed.Format("15:04") == value
}

func (s *Store) SetBrightness(ctx context.Context, deviceID string, brightness int) error {
	payload := json.RawMessage(fmt.Sprintf(`{"brightness":%d}`, brightness))
	return s.Publish(ctx, deviceID, payload)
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
	return s.publish(ctx, deviceID, nil, payload)
}

func (s *Store) PublishOwned(ctx context.Context, userID, deviceID string, payload json.RawMessage) error {
	return s.publish(ctx, deviceID, &userID, payload)
}

func (s *Store) publish(ctx context.Context, deviceID string, userID *string, payload json.RawMessage) error {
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
	query := `SELECT 1 FROM devices d WHERE d.id=?`
	args := []any{deviceID}
	if userID != nil {
		query += ` AND EXISTS (SELECT 1 FROM device_ownership o WHERE o.device_id=d.id AND o.owner_user_id=?)`
		args = append(args, *userID)
	}
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ErrNotFound
		}
		return err
	}
	fields := make(map[string]json.RawMessage)
	var existing string
	if err := tx.QueryRowContext(ctx, `SELECT payload FROM pending_device_actions WHERE device_id=?`, deviceID).Scan(&existing); err == nil {
		fields, err = parseQueuedActions([]byte(existing))
		if err != nil {
			return fmt.Errorf("invalid persisted actions: %w", err)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var update map[string]json.RawMessage
	if err := json.Unmarshal(normalized, &update); err != nil {
		return err
	}
	for name, value := range update {
		fields[name] = value
	}
	merged, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO pending_device_actions(device_id,payload,created_at,updated_at)
		VALUES(?,?,?,?) ON CONFLICT(device_id) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`,
		deviceID, string(merged), now, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.pending[deviceID] = merged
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
	_, ok := s.pending[deviceID]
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
	fields, err := parseQueuedActions([]byte(persisted))
	if err != nil {
		return nil, false, err
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	name := names[0]
	payload, err := json.Marshal(map[string]json.RawMessage{name: fields[name]})
	if err != nil {
		return nil, false, err
	}
	delete(fields, name)
	var remaining []byte
	if len(fields) == 0 {
		_, err = tx.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
	} else {
		remaining, err = json.Marshal(fields)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE pending_device_actions SET payload = ? WHERE device_id = ?`, string(remaining), deviceID)
		}
	}
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	if len(fields) == 0 {
		delete(s.pending, deviceID)
	} else {
		s.pending[deviceID] = remaining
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
