package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type Provider struct {
	ID          int64
	Name        string
	Domain      string
	LaunchesURL string
	EventsURL   string
}

type ProviderLaunch struct {
	ID, Name, Mission, Vehicle, Status, Location string
	Net, WindowStart, WindowEnd                  *string
}

type StatusEvent struct {
	LaunchID, Status string
	Timestamp        time.Time
	SourceTimestamp  *time.Time
}

func (s *Store) IngestionProvider(ctx context.Context) (Provider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, COALESCE(domain, ''),
		COALESCE(launches_url, ''), COALESCE(events_url, '') FROM providers ORDER BY id`)
	if err != nil {
		return Provider{}, err
	}
	defer rows.Close()
	var p Provider
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return p, err
		}
		return p, errors.New("no ingestion provider configured")
	}
	if err := rows.Scan(&p.ID, &p.Name, &p.Domain, &p.LaunchesURL, &p.EventsURL); err != nil {
		return p, err
	}
	if rows.Next() {
		return p, errors.New("multiple ingestion providers configured")
	}
	return p, rows.Err()
}

func (s *Store) ProviderSyncDue(ctx context.Context, providerID int64, now time.Time) (bool, error) {
	var success, lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT last_success_at, last_error
		FROM provider_sync_state WHERE provider_id = ?`, providerID).Scan(&success, &lastError)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !success.Valid || lastError.Valid {
		return true, nil
	}
	last, err := time.Parse(time.RFC3339Nano, success.String)
	if err != nil {
		return false, fmt.Errorf("invalid last successful sync: %w", err)
	}
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return last.Before(midnight), nil
}

// SaveProviderLaunches applies a complete snapshot atomically and records unmatched vehicles.
func (s *Store) SaveProviderLaunches(ctx context.Context, providerID int64, launches []ProviderLaunch, now time.Time) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stamp := now.UTC().Format(time.RFC3339Nano)
	var unmatched []string
	for _, l := range launches {
		var rocketID int64
		err := tx.QueryRowContext(ctx, `SELECT rocket_id FROM rocket_aliases WHERE provider_id = ? AND alias = ?`,
			providerID, l.Vehicle).Scan(&rocketID)
		if errors.Is(err, sql.ErrNoRows) {
			_, err := tx.ExecContext(ctx, `INSERT INTO unmatched_vehicles(provider_id, vehicle_name, first_seen_at, last_seen_at)
				VALUES (?, ?, ?, ?) ON CONFLICT(provider_id, vehicle_name)
				DO UPDATE SET last_seen_at = excluded.last_seen_at`,
				providerID, l.Vehicle, stamp, stamp)
			if err != nil {
				return nil, fmt.Errorf("record unmatched vehicle %q: %w", l.Vehicle, err)
			}
			unmatched = append(unmatched, l.Vehicle)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("find rocket: %w", err)
		}
		result, err := tx.ExecContext(ctx, `
			INSERT INTO launches (id, name, mission_name, rocket_id, vehicle_name, status, location, net, window_start, window_end, updated_at)
			SELECT ?, ?, ?, ?, ?, id, ?, ?, ?, ?, ? FROM launch_statuses WHERE name = ?
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, mission_name=excluded.mission_name,
				rocket_id=excluded.rocket_id, vehicle_name=excluded.vehicle_name, status=excluded.status, location=excluded.location,
				net=excluded.net, window_start=excluded.window_start, window_end=excluded.window_end,
				updated_at=excluded.updated_at`,
			l.ID, l.Name, l.Mission, rocketID, l.Vehicle, l.Location, l.Net, l.WindowStart, l.WindowEnd,
			stamp, l.Status)
		if err != nil {
			return nil, fmt.Errorf("save launch %s: %w", l.ID, err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n != 1 {
			return nil, fmt.Errorf("unknown launch status %q", l.Status)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO provider_sync_state(provider_id, last_success_at, last_attempt_at, last_error)
		VALUES (?, ?, ?, NULL) ON CONFLICT(provider_id) DO UPDATE SET
		last_success_at=excluded.last_success_at, last_attempt_at=excluded.last_attempt_at, last_error=NULL`,
		providerID, stamp, stamp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return unmatched, nil
}

func (s *Store) RecordProviderFailure(ctx context.Context, providerID int64, now time.Time, message string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO provider_sync_state(provider_id, last_attempt_at, last_error)
		VALUES (?, ?, ?) ON CONFLICT(provider_id) DO UPDATE SET
		last_attempt_at=excluded.last_attempt_at, last_error=excluded.last_error`,
		providerID, now.UTC().Format(time.RFC3339Nano), message)
	return err
}

// SaveStatusEvent compares both the most recent event and the effective launch state.
func (s *Store) SaveStatusEvent(ctx context.Context, providerID int64, e StatusEvent) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var current string
	err = tx.QueryRowContext(ctx, `SELECT ls.name FROM launches l JOIN launch_statuses ls ON ls.id=l.status
		WHERE l.id=?`, e.LaunchID).Scan(&current)
	if err != nil {
		return false, notFound(err)
	}
	var last string
	err = tx.QueryRowContext(ctx, `SELECT result FROM outcomes WHERE launch_id=? AND provider_id=?
		ORDER BY id DESC LIMIT 1`, e.LaunchID, providerID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil && last == e.Status && current == e.Status {
		return false, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE launches SET status=(SELECT id FROM launch_statuses WHERE name=?),
		updated_at=? WHERE id=?`, e.Status, time.Now().UTC().Format(time.RFC3339Nano), e.LaunchID)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return false, fmt.Errorf("update launch status: rows=%d: %v", n, err)
	}
	var sourceTimestamp any
	if e.SourceTimestamp != nil {
		sourceTimestamp = e.SourceTimestamp.UTC().Format(time.RFC3339Nano)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO outcomes(launch_id, result, source_timestamp, provider_id)
		VALUES (?, ?, ?, ?)`, e.LaunchID, e.Status, sourceTimestamp, providerID); err != nil {
		return false, err
	}
	if err := enqueueStatus(ctx, tx, e); err != nil {
		return false, fmt.Errorf("enqueue status event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
