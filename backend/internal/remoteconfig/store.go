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
	"sync"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type Store struct {
	db      *sql.DB
	mu      sync.RWMutex
	pending map[string]json.RawMessage
	expires map[string]time.Time
	loadErr error
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db, pending: make(map[string]json.RawMessage), expires: make(map[string]time.Time)}
}

func (s *Store) Load(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT device_id, payload, expires_at
		FROM pending_device_actions`)
	if err != nil {
		s.mu.Lock()
		s.loadErr = err
		s.mu.Unlock()
		return err
	}
	defer rows.Close()

	loaded := make(map[string]json.RawMessage)
	loadedExpires := make(map[string]time.Time)
	deleteIDs := make([]string, 0)
	now := time.Now().UTC()
	for rows.Next() {
		var deviceID, payloadText string
		var expiresText sql.NullString
		if err := rows.Scan(&deviceID, &payloadText, &expiresText); err != nil {
			s.mu.Lock()
			s.loadErr = err
			s.mu.Unlock()
			return err
		}
		if isResetAction([]byte(payloadText)) {
			deleteIDs = append(deleteIDs, deviceID)
			continue
		}
		if !expiresText.Valid {
			deleteIDs = append(deleteIDs, deviceID)
			continue
		}
		expires, parseErr := time.Parse(time.RFC3339Nano, expiresText.String)
		if parseErr != nil || !expires.After(now) {
			deleteIDs = append(deleteIDs, deviceID)
			continue
		}
		payload, err := ParsePayload([]byte(payloadText))
		if err != nil {
			deleteIDs = append(deleteIDs, deviceID)
			continue
		}
		loaded[deviceID] = payload
		loadedExpires[deviceID] = expires
	}
	if err := rows.Err(); err != nil {
		s.mu.Lock()
		s.loadErr = err
		s.mu.Unlock()
		return err
	}
	if err := rows.Close(); err != nil {
		s.mu.Lock()
		s.loadErr = err
		s.mu.Unlock()
		return err
	}
	for _, deviceID := range deleteIDs {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
	}

	s.mu.Lock()
	s.pending = loaded
	s.expires = loadedExpires
	s.loadErr = nil
	s.mu.Unlock()
	return nil
}

var timezoneRules = map[string]string{
	"UTC":                 "UTC0",
	"Europe/Madrid":       "CET-1CEST,M3.5.0/2,M10.5.0/3",
	"Europe/London":       "GMT0BST,M3.5.0/1,M10.5.0/2",
	"Europe/Berlin":       "CET-1CEST,M3.5.0/2,M10.5.0/3",
	"Europe/Paris":        "CET-1CEST,M3.5.0/2,M10.5.0/3",
	"Europe/Rome":         "CET-1CEST,M3.5.0/2,M10.5.0/3",
	"America/New_York":    "EST5EDT,M3.2.0/2,M11.1.0/2",
	"America/Chicago":     "CST6CDT,M3.2.0/2,M11.1.0/2",
	"America/Denver":      "MST7MDT,M3.2.0/2,M11.1.0/2",
	"America/Los_Angeles": "PST8PDT,M3.2.0/2,M11.1.0/2",
	"America/Toronto":     "EST5EDT,M3.2.0/2,M11.1.0/2",
	"Asia/Tokyo":          "JST-9",
	"Asia/Singapore":      "SGT-8",
	"Australia/Sydney":    "AEST-10AEDT,M10.1.0/2,M4.1.0/3",
	"Australia/Melbourne": "AEST-10AEDT,M10.1.0/2,M4.1.0/3",
	"Pacific/Auckland":    "NZST-12NZDT,M9.5.0/2,M4.1.0/3",
}

func TimezoneNames() []string {
	names := make([]string, 0, len(timezoneRules))
	for name := range timezoneRules {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func POSIXRule(name string) (string, bool) {
	rule, ok := timezoneRules[name]
	return rule, ok
}

func desiredConfigPayload(normalized json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(normalized, &fields) != nil {
		return nil
	}
	if wifiRaw, exists := fields["wifi"]; exists {
		var wifi struct {
			SSID *string `json:"ssid"`
		}
		if json.Unmarshal(wifiRaw, &wifi) == nil && wifi.SSID != nil {
			safe, _ := json.Marshal(map[string]any{"wifi": map[string]string{"ssid": *wifi.SSID}})
			return safe
		}
		return nil
	}
	return normalized
}

func isASCIIBytes(value []byte, max int) bool {
	if len(value) == 0 || len(value) > max {
		return false
	}
	for _, b := range value {
		if b >= 0x80 {
			return false
		}
	}
	return true
}

func hasControlByte(value []byte) bool {
	for _, b := range value {
		if b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}

func parseBrightness(value json.RawMessage) (int, error) {
	raw := bytes.TrimSpace(value)
	if bytes.Equal(raw, []byte("null")) {
		return 0, errors.New("brightness must be an integer")
	}
	var brightness int
	if len(raw) == 0 || json.Unmarshal(raw, &brightness) != nil {
		return 0, errors.New("brightness must be an integer")
	}
	if bytes.Contains(raw, []byte(".")) {
		return 0, errors.New("brightness must be an integer")
	}
	if brightness < 0 || brightness > 255 {
		return 0, errors.New("brightness must be between 0 and 255")
	}
	return brightness, nil
}

func isResetAction(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 {
		return false
	}
	_, ok := fields["resetNvs"]
	return ok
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
			brightness, err := parseBrightness(value)
			if err != nil {
				return nil, err
			}
			return json.RawMessage(fmt.Sprintf(`{"brightness":%d}`, brightness)), nil
		case "timezone":
			var tz struct {
				Name  *string `json:"name"`
				POSIX *string `json:"posix"`
			}
			decoder := json.NewDecoder(bytes.NewReader(value))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&tz); err != nil || tz.Name == nil || tz.POSIX == nil ||
				!isASCIIBytes([]byte(*tz.Name), 64) || !isASCIIBytes([]byte(*tz.POSIX), 96) {
				return nil, errors.New("timezone name and POSIX rule must be valid ASCII strings")
			}
			rule, ok := POSIXRule(*tz.Name)
			if !ok {
				return nil, errors.New("unsupported IANA timezone")
			}
			if *tz.POSIX != rule {
				return nil, errors.New("POSIX rule does not match the IANA timezone")
			}
			return json.Marshal(map[string]any{"timezone": map[string]string{"name": *tz.Name, "posix": *tz.POSIX}})
		case "timeFormat":
			var format string
			if err := json.Unmarshal(value, &format); err != nil || (format != "12h" && format != "24h") {
				return nil, errors.New("timeFormat must be 12h or 24h")
			}
			return json.Marshal(map[string]string{"timeFormat": format})
		case "dateFormat":
			var format string
			if err := json.Unmarshal(value, &format); err != nil || (format != "DD/MM" && format != "MM/DD" && format != "YYYY-MM-DD") {
				return nil, errors.New("dateFormat must be DD/MM, MM/DD, or YYYY-MM-DD")
			}
			return json.Marshal(map[string]string{"dateFormat": format})
		case "nightMode":
			var night struct {
				Enabled    *bool   `json:"enabled"`
				Start      *string `json:"start"`
				End        *string `json:"end"`
				Brightness *int    `json:"brightness"`
			}
			rawMode := bytes.TrimSpace(value)
			if len(rawMode) == 0 {
				return nil, errors.New("nightMode must be an object")
			}
			decoder := json.NewDecoder(bytes.NewReader(rawMode))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&night); err != nil || night.Enabled == nil || night.Start == nil || night.End == nil || night.Brightness == nil {
				return nil, errors.New("nightMode must contain valid fields")
			}
			validTime := func(value string) bool {
				if len(value) != 5 || value[2] != ':' {
					return false
				}
				h1, m1 := value[0], value[1]
				h3, m3 := value[3], value[4]
				if h1 < '0' || h1 > '2' || h3 < '0' || h3 > '5' || m1 < '0' || m1 > '9' || m3 < '0' || m3 > '9' {
					return false
				}
				hour := int(h1-'0')*10 + int(m1-'0')
				minute := int(h3-'0')*10 + int(m3-'0')
				return hour <= 23 && minute <= 59
			}
			if !validTime(*night.Start) || !validTime(*night.End) {
				return nil, errors.New("nightMode times must use HH:MM")
			}
			if *night.Start == *night.End {
				return nil, errors.New("nightMode start and end must differ")
			}
			if *night.Brightness < 0 || *night.Brightness > 255 {
				return nil, errors.New("nightMode brightness must be between 0 and 255")
			}
			return json.Marshal(map[string]any{"nightMode": map[string]any{
				"enabled": *night.Enabled, "start": *night.Start, "end": *night.End, "brightness": *night.Brightness,
			}})
		case "wifi":
			var wifi struct {
				SSID     *string `json:"ssid"`
				Password *string `json:"password"`
			}
			decoder := json.NewDecoder(bytes.NewReader(value))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&wifi); err != nil || wifi.SSID == nil || wifi.Password == nil {
				return nil, errors.New("wifi must be an object")
			}
			if len(*wifi.SSID) < 1 || len(*wifi.SSID) > 32 || hasControlByte([]byte(*wifi.SSID)) {
				return nil, errors.New("Wi-Fi SSID must be 1-32 bytes without control bytes")
			}
			passwordBytes := []byte(*wifi.Password)
			validPassword := len(passwordBytes) == 0
			if len(passwordBytes) >= 8 && len(passwordBytes) <= 63 && !hasControlByte(passwordBytes) {
				validPassword = true
			}
			if len(passwordBytes) == 64 && !hasControlByte(passwordBytes) {
				validHex := true
				for _, b := range passwordBytes {
					if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
						validHex = false
						break
					}
				}
				validPassword = validPassword || validHex
			}
			if !validPassword {
				return nil, errors.New("Wi-Fi password must be empty, 8-63 bytes, or 64 hexadecimal characters")
			}
			return json.Marshal(map[string]any{"wifi": map[string]string{"ssid": *wifi.SSID, "password": *wifi.Password}})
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

func mergeDesiredConfig(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, deviceID string, desired json.RawMessage) error {
	if desired == nil {
		return nil
	}
	var existing string
	err := db.QueryRowContext(ctx, `SELECT payload FROM desired_device_config WHERE device_id = ?`, deviceID).Scan(&existing)
	merged := make(map[string]json.RawMessage)
	if err == nil {
		if json.Unmarshal([]byte(existing), &merged) != nil {
			merged = make(map[string]json.RawMessage)
		}
	}
	var incoming map[string]json.RawMessage
	if json.Unmarshal(desired, &incoming) != nil {
		return errors.New("invalid desired configuration")
	}
	for key, value := range incoming {
		merged[key] = value
	}
	normalized, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, `
		INSERT INTO desired_device_config(device_id,payload,updated_at)
		VALUES(?,?,?)
		ON CONFLICT(device_id) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`,
		deviceID, string(normalized), now)
	return err
}

func (s *Store) DesiredConfig(ctx context.Context, deviceID string) (json.RawMessage, bool, error) {
	var payload string
	err := s.db.QueryRowContext(ctx,
		`SELECT payload FROM desired_device_config WHERE device_id = ?`, deviceID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(payload), true, nil
}

func (s *Store) CreateDevice(ctx context.Context, deviceID string, displayName *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := repository.New(s.db).CreateDevice(ctx, deviceID, displayName); err != nil {
		return err
	}
	delete(s.pending, deviceID)
	delete(s.expires, deviceID)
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
	expires := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339Nano)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO pending_device_actions(device_id, payload, created_at, updated_at, expires_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			payload = excluded.payload,
			updated_at = excluded.updated_at,
			expires_at = excluded.expires_at`,
		deviceID, string(normalized), now, now, expires); err != nil {
		return err
	}
	if err := mergeDesiredConfig(ctx, s.db, deviceID, desiredConfigPayload(normalized)); err != nil {
		return err
	}
	s.pending[deviceID] = normalized
	s.expires[deviceID], _ = time.Parse(time.RFC3339Nano, expires)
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
	expires := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO pending_device_actions(device_id,payload,created_at,updated_at,expires_at)
		VALUES(?,?,?,?,?) ON CONFLICT(device_id) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at,expires_at=excluded.expires_at`,
		deviceID, string(normalized), now, now, expires); err != nil {
		return err
	}
	if err := mergeDesiredConfig(ctx, tx, deviceID, desiredConfigPayload(normalized)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.pending[deviceID] = normalized
	s.expires[deviceID], _ = time.Parse(time.RFC3339Nano, expires)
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
	delete(s.expires, deviceID)
	return nil
}

func (s *Store) Pending(deviceID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.loadErr != nil {
		return false
	}
	_, ok := s.pending[deviceID]
	if !ok {
		return false
	}
	expires, hasExpiry := s.expires[deviceID]
	return hasExpiry && expires.After(time.Now().UTC())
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
	if expires, ok := s.expires[deviceID]; !ok || !expires.After(time.Now().UTC()) {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
		delete(s.pending, deviceID)
		delete(s.expires, deviceID)
		return nil, false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var persisted string
	var expiresText sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT payload, expires_at FROM pending_device_actions WHERE device_id = ?`, deviceID).Scan(&persisted, &expiresText); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			delete(s.pending, deviceID)
			delete(s.expires, deviceID)
			return nil, false, nil
		}
		return nil, false, err
	}
	if isResetAction([]byte(persisted)) {
		_, _ = tx.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		delete(s.pending, deviceID)
		delete(s.expires, deviceID)
		return nil, false, nil
	}
	if !expiresText.Valid {
		_, _ = tx.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
		_ = tx.Commit()
		delete(s.pending, deviceID)
		delete(s.expires, deviceID)
		return nil, false, nil
	}
	persistedExpires, err := time.Parse(time.RFC3339Nano, expiresText.String)
	if err != nil || !persistedExpires.After(time.Now().UTC()) {
		_, _ = tx.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
		_ = tx.Commit()
		delete(s.pending, deviceID)
		delete(s.expires, deviceID)
		return nil, false, nil
	}
	current, err := ParsePayload([]byte(persisted))
	if err != nil {
		_, _ = tx.ExecContext(ctx, `DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID)
		_ = tx.Commit()
		delete(s.pending, deviceID)
		delete(s.expires, deviceID)
		return nil, false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM pending_device_actions WHERE device_id = ?`, deviceID); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	delete(s.pending, deviceID)
	delete(s.expires, deviceID)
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
	delete(s.expires, deviceID)
	return nil
}
