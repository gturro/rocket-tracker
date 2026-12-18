package repository

import (
	"context"

	"github.com/gturro/rocket-tracker/backend/internal/domain"
)

const rocketTypeSelect = `SELECT id, name, priority, characteristics, trajectory, events FROM rocket_types`

func scanRocketType(s scanner) (domain.RocketType, error) {
	var t domain.RocketType
	var ch, tr, ev string
	err := s.Scan(&t.ID, &t.Name, &t.Priority, &ch, &tr, &ev)
	t.Characteristics, t.Trajectory, t.Events = []byte(ch), []byte(tr), []byte(ev)
	return t, err
}

func (s *Store) ListRocketTypes(ctx context.Context) ([]domain.RocketType, error) {
	rows, err := s.db.QueryContext(ctx, rocketTypeSelect+` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types := []domain.RocketType{}
	for rows.Next() {
		t, err := scanRocketType(rows)
		if err != nil {
			return nil, err
		}
		types = append(types, t)
	}
	return types, rows.Err()
}

func (s *Store) GetRocketType(ctx context.Context, id string) (*domain.RocketType, error) {
	t, err := scanRocketType(s.db.QueryRowContext(ctx, rocketTypeSelect+` WHERE id = ?`, id))
	if err != nil {
		return nil, notFound(err)
	}
	return &t, nil
}
