package publisher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

const (
	pollInterval = time.Second
	maxRetry     = 30 * time.Second
)

type store interface {
	NextOutboxEvent(context.Context) (repository.OutboxEvent, error)
	RecordOutboxAttempt(context.Context, int64) error
	MarkOutboxPublished(context.Context, int64) error
}

type Client interface {
	PublishContext(context.Context, string, byte, bool, interface{}) error
	Close()
}

type Service struct {
	store   store
	connect func() (Client, error)
	client  Client
}

func New(store store, connect func() (Client, error)) *Service {
	return &Service{store: store, connect: connect}
}

// Run delivers pending events in order. Only one publisher may use an outbox.
func (s *Service) Run(ctx context.Context) {
	defer s.close()
	delay := time.Second
	for ctx.Err() == nil {
		found, err := s.publishNext(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("outbox publisher: %v; retrying in %s", err, delay)
			if !wait(ctx, delay) {
				return
			}
			delay *= 2
			if delay > maxRetry {
				delay = maxRetry
			}
			continue
		}
		delay = time.Second
		if !found && !wait(ctx, pollInterval) {
			return
		}
	}
}

func (s *Service) publishNext(ctx context.Context) (bool, error) {
	event, err := s.store.NextOutboxEvent(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read pending event: %w", err)
	}
	if err := s.store.RecordOutboxAttempt(ctx, event.ID); err != nil {
		return true, fmt.Errorf("record attempt for event %d: %w", event.ID, err)
	}
	if s.client == nil {
		s.client, err = s.connect()
		if err != nil {
			return true, fmt.Errorf("connect MQTT: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	if err := s.client.PublishContext(ctx, event.Topic, 1, false, event.Payload); err != nil {
		s.close()
		return true, fmt.Errorf("publish event %d: %w", event.ID, err)
	}
	if err := s.store.MarkOutboxPublished(ctx, event.ID); err != nil {
		return true, fmt.Errorf("mark event %d published: %w", event.ID, err)
	}
	return true, nil
}

func (s *Service) close() {
	if s.client != nil {
		s.client.Close()
		s.client = nil
	}
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
