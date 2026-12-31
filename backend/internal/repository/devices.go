package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/domain"
)

// RecordHeartbeat stamps the last heartbeat of an already registered device.
func (s *Store) RecordHeartbeat(ctx context.Context, id string, now time.Time) error {
	ts := now.UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `
		UPDATE devices SET last_heartbeat_received_at = ?, updated_at = ? WHERE id = ?`, ts, ts, id)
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
	return nil
}

func (s *Store) ListDevices(ctx context.Context) ([]domain.Device, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT d.id, d.display_name, d.last_heartbeat_received_at, d.created_at, d.updated_at, c.configuration
		 FROM devices d LEFT JOIN device_saved_configurations c ON c.device_id=d.id ORDER BY d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []domain.Device{}
	for rows.Next() {
		var d domain.Device
		var displayName, heartbeat, configuration sql.NullString
		if err := rows.Scan(&d.ID, &displayName, &heartbeat, &d.CreatedAt, &d.UpdatedAt, &configuration); err != nil {
			return nil, err
		}
		if configuration.Valid {
			d.Configuration = json.RawMessage(configuration.String)
			status := "assumed"
			d.ConfigurationStatus = &status
		}
		if displayName.Valid {
			d.DisplayName = &displayName.String
		}
		if heartbeat.Valid {
			value := normalizeDeviceTimestamp(heartbeat.String)
			d.LastHeartbeatReceivedAt = &value
		}
		d.CreatedAt = normalizeDeviceTimestamp(d.CreatedAt)
		d.UpdatedAt = normalizeDeviceTimestamp(d.UpdatedAt)
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

func (s *Store) UpdateDeviceName(ctx context.Context, id string, displayName *string) (domain.Device, error) {
	if !ValidDeviceID(id) {
		return domain.Device{}, fmt.Errorf("invalid device ID")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx,
		`UPDATE devices SET display_name = ?, updated_at = ? WHERE id = ?`,
		displayName, now, id)
	if err != nil {
		return domain.Device{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Device{}, err
	}
	if affected == 0 {
		return domain.Device{}, ErrNotFound
	}
	return s.GetDevice(ctx, id)
}

func (s *Store) GetDevice(ctx context.Context, id string) (domain.Device, error) {
	var device domain.Device
	var displayName, heartbeat, configuration sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT d.id, d.display_name, d.last_heartbeat_received_at, d.created_at, d.updated_at, c.configuration
		FROM devices d LEFT JOIN device_saved_configurations c ON c.device_id=d.id WHERE d.id = ?`, id).
		Scan(&device.ID, &displayName, &heartbeat, &device.CreatedAt, &device.UpdatedAt, &configuration)
	if err != nil {
		return domain.Device{}, notFound(err)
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
	return device, nil
}

func normalizeDeviceTimestamp(value string) string {
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05",
		"2006-01-02 15:04:05.999999999",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC().Format(time.RFC3339Nano)
		}
	}
	return value
}
