package repository

import (
	"context"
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
		`SELECT id, display_name, last_heartbeat_received_at, created_at, updated_at FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []domain.Device{}
	for rows.Next() {
		var d domain.Device
		if err := rows.Scan(&d.ID, &d.DisplayName, &d.LastHeartbeatReceivedAt, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}
