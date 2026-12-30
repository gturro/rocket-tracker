package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

type InitialDeviceConfiguration struct {
	Configuration json.RawMessage `json:"configuration"`
	Status        string          `json:"status"`
}

func (s *Store) InitialDeviceConfiguration(ctx context.Context, deviceID string) (*InitialDeviceConfiguration, error) {
	return s.initialDeviceConfiguration(ctx, deviceID, nil)
}

func (s *Store) OwnedInitialDeviceConfiguration(ctx context.Context, userID, deviceID string) (*InitialDeviceConfiguration, error) {
	return s.initialDeviceConfiguration(ctx, deviceID, &userID)
}

func (s *Store) initialDeviceConfiguration(ctx context.Context, deviceID string, userID *string) (*InitialDeviceConfiguration, error) {
	var configuration sql.NullString
	query := `SELECT c.configuration FROM devices d
		LEFT JOIN device_initial_configurations c ON c.device_id=d.id WHERE d.id=?`
	args := []any{deviceID}
	if userID != nil {
		query += ` AND EXISTS (SELECT 1 FROM device_ownership o WHERE o.device_id=d.id AND o.owner_user_id=?)`
		args = append(args, *userID)
	}
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&configuration); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !configuration.Valid {
		return nil, nil
	}
	if !json.Valid([]byte(configuration.String)) {
		return nil, fmt.Errorf("invalid stored initial device configuration")
	}
	return &InitialDeviceConfiguration{
		Configuration: json.RawMessage(configuration.String),
		Status:        "assumed",
	}, nil
}
