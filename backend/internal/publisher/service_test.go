package publisher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type fakeClient struct {
	fail   bool
	closed bool
	calls  []repository.OutboxEvent
}

func (c *fakeClient) PublishContext(_ context.Context, topic string, qos byte, retained bool, payload interface{}) error {
	if qos != 1 || retained {
		return errors.New("unexpected MQTT delivery options")
	}
	c.calls = append(c.calls, repository.OutboxEvent{Topic: topic, Payload: payload.(string)})
	if c.fail {
		return errors.New("broker unavailable")
	}
	return nil
}

func (c *fakeClient) Close() { c.closed = true }

type failMarkStore struct {
	*repository.Store
	fail bool
}

func (s *failMarkStore) MarkOutboxPublished(ctx context.Context, id int64) error {
	if s.fail {
		s.fail = false
		return errors.New("database unavailable")
	}
	return s.Store.MarkOutboxPublished(ctx, id)
}

func TestRunStopsDuringRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{})
	s := New(&errorStore{called: called}, nil)
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	<-called
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publisher did not stop")
	}
}

type errorStore struct{ called chan struct{} }

func (s *errorStore) NextOutboxEvent(context.Context) (repository.OutboxEvent, error) {
	close(s.called)
	return repository.OutboxEvent{}, errors.New("database unavailable")
}
func (*errorStore) RecordOutboxAttempt(context.Context, int64) error { return nil }
func (*errorStore) MarkOutboxPublished(context.Context, int64) error { return nil }
