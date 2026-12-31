package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/domain"
)

const launchSelect = `
	SELECT l.id, l.name, l.mission_name, ls.name, l.location, l.net, l.window_start, l.window_end,
       l.created_at, l.updated_at,
       r.id, COALESCE(l.vehicle_name, r.name), rt.id, rt.name, rt.priority, rt.characteristics, rt.trajectory, rt.events
FROM launches l
JOIN launch_statuses ls ON ls.id = l.status
LEFT JOIN rockets r ON r.id = l.rocket_id
LEFT JOIN rocket_types rt ON rt.id = r.rocket_type
`

func scanLaunch(s scanner, withType bool) (domain.Launch, error) {
	var (
		l          domain.Launch
		rocketID   sql.NullInt64
		rocketName sql.NullString
		rt         struct {
			id, name, priority sql.NullString
			ch, tr, ev         sql.NullString
		}
	)
	err := s.Scan(&l.ID, &l.Name, &l.MissionName, &l.Status, &l.Location, &l.Net, &l.WindowStart, &l.WindowEnd,
		&l.CreatedAt, &l.UpdatedAt,
		&rocketID, &rocketName, &rt.id, &rt.name, &rt.priority, &rt.ch, &rt.tr, &rt.ev)
	if err != nil {
		return l, err
	}
	if rocketID.Valid {
		l.Rocket = &domain.Rocket{ID: rocketID.Int64, Name: rocketName.String, RocketType: rt.id.String}
		if withType && rt.id.Valid {
			l.RocketType = &domain.RocketType{
				ID: rt.id.String, Name: rt.name.String, Priority: rt.priority.String,
				Characteristics: []byte(rt.ch.String), Trajectory: []byte(rt.tr.String), Events: []byte(rt.ev.String),
			}
		}
	}
	return l, nil
}

func (s *Store) ListLaunches(ctx context.Context, limit int) ([]domain.Launch, error) {
	rows, err := s.db.QueryContext(ctx, launchSelect+` ORDER BY l.net IS NULL, l.net, l.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	launches := []domain.Launch{}
	for rows.Next() {
		l, err := scanLaunch(rows, false)
		if err != nil {
			return nil, err
		}
		launches = append(launches, l)
	}
	return launches, rows.Err()
}

func (s *Store) GetLaunch(ctx context.Context, id string) (*domain.Launch, error) {
	l, err := scanLaunch(s.db.QueryRowContext(ctx, launchSelect+` WHERE l.id = ?`, id), true)
	if err != nil {
		return nil, notFound(err)
	}
	return &l, nil
}

// NextLaunch returns the earliest active launch whose NET is not in the past.
func (s *Store) NextLaunch(ctx context.Context, now time.Time) (*domain.Launch, error) {
	l, err := scanLaunch(s.db.QueryRowContext(ctx, launchSelect+`
		WHERE l.net IS NOT NULL AND julianday(l.net) >= julianday(?)
		AND ls.name NOT IN ('SUCCEED', 'ABORT', 'FAILURE')
		ORDER BY julianday(l.net), l.id LIMIT 1`, now.UTC().Format(time.RFC3339Nano)), true)
	if err == nil {
		s.testTimeMu.RLock()
		if s.testTime != nil {
			net := s.testTime.UTC().Format(time.RFC3339Nano)
			l.Net = &net
		}
		s.testTimeMu.RUnlock()
	}

	if err != nil {
		return nil, notFound(err)
	}
	return &l, nil
}

func (s *Store) TestLaunchTime(seconds int) error {
	s.testTimeMu.Lock()
	defer s.testTimeMu.Unlock()
	value := time.Now().UTC().Add(time.Duration(seconds) * time.Second)
	s.testTime = &value
	return nil
}
