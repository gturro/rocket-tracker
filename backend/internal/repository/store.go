package repository

import (
	"database/sql"
	"errors"
	"sync"
	"time"
)

var ErrNotFound = errors.New("not found")

// Store gives access to all persisted entities; each entity lives in its own file.
type Store struct {
	db         *sql.DB
	testTimeMu sync.RWMutex
	testTime   *time.Time
}

func New(db *sql.DB) *Store { return &Store{db: db} }

type scanner interface{ Scan(...any) error }

// notFound maps sql.ErrNoRows to ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
