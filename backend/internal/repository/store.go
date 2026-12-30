package repository

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"sync"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Store gives access to all persisted entities; each entity lives in its own file.
type Store struct {
	db            *sql.DB
	testTimeMu    sync.RWMutex
	testTime      *time.Time
	enrollmentKey []byte
}

func New(db *sql.DB) *Store {
	key := make([]byte, 32)
	if configured := os.Getenv("ENROLLMENT_ESCROW_KEY"); configured != "" {
		if decoded, err := base64.RawStdEncoding.DecodeString(configured); err == nil && len(decoded) == 32 {
			key = decoded
		} else if decoded, err := base64.RawURLEncoding.DecodeString(configured); err == nil && len(decoded) == 32 {
			key = decoded
		} else {
			sum := sha256.Sum256([]byte(configured))
			key = sum[:]
		}
	} else if _, err := rand.Read(key); err != nil {
		sum := sha256.Sum256([]byte("rocket-tracker-insecure-default-key"))
		key = sum[:]
	}
	return &Store{db: db, enrollmentKey: key}
}

type scanner interface{ Scan(...any) error }

// notFound maps sql.ErrNoRows to ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
