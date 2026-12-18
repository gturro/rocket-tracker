package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	statusTopicPrefix = "launch/status/"
	maxTopicBytes     = 128
	maxPayloadBytes   = 512
)

type OutboxEvent struct {
	ID      int64
	Topic   string
	Payload string
}

func statusTopic(launchID string) (string, error) {
	topic := statusTopicPrefix + launchID
	if strings.TrimSpace(launchID) == "" || !utf8.ValidString(launchID) ||
		strings.ContainsAny(launchID, "/+#\x00") || len(topic) > maxTopicBytes {
		return "", errors.New("launch ID is not a valid MQTT topic level")
	}
	return topic, nil
}

func enqueueStatus(ctx context.Context, tx *sql.Tx, e StatusEvent) error {
	topic, err := statusTopic(e.LaunchID)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO outbox(topic, payload, created_at) VALUES (?, '', ?)`,
		topic, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("get outbox event ID: %w", err)
	}
	payload, err := json.Marshal(struct {
		EventID    int64     `json:"event_id"`
		LaunchID   string    `json:"launch_id"`
		Status     string    `json:"status"`
		OccurredAt time.Time `json:"occurred_at"`
	}{id, e.LaunchID, e.Status, e.Timestamp.UTC()})
	if err != nil {
		return fmt.Errorf("encode outbox event: %w", err)
	}
	if len(payload) > maxPayloadBytes {
		return errors.New("outbox payload exceeds MQTT device limit")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE outbox SET payload=? WHERE id=?`, string(payload), id); err != nil {
		return fmt.Errorf("save outbox payload: %w", err)
	}
	return nil
}

// NextOutboxEvent returns the oldest pending event, or sql.ErrNoRows if empty.
func (s *Store) NextOutboxEvent(ctx context.Context) (OutboxEvent, error) {
	var event OutboxEvent
	err := s.db.QueryRowContext(ctx, `SELECT id, topic, payload FROM outbox
		WHERE published_at IS NULL ORDER BY id LIMIT 1`).Scan(&event.ID, &event.Topic, &event.Payload)
	return event, err
}

func (s *Store) RecordOutboxAttempt(ctx context.Context, id int64) error {
	return s.updateOutbox(ctx, `UPDATE outbox SET attempts=attempts+1 WHERE id=? AND published_at IS NULL`, id)
}

func (s *Store) MarkOutboxPublished(ctx context.Context, id int64) error {
	return s.updateOutbox(ctx, `UPDATE outbox SET published_at=? WHERE id=? AND published_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339Nano), id)
}

func (s *Store) updateOutbox(ctx context.Context, query string, args ...any) error {
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("pending outbox event not found")
	}
	return nil
}
