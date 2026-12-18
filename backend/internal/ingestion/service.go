package ingestion

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

const retryInterval = 5 * time.Minute

var errEventPersistence = errors.New("event persistence failed")

type Service struct {
	store    *repository.Store
	provider repository.Provider
	client   *client
	recent   []repository.StatusEvent
}

func New(ctx context.Context, store *repository.Store, cookie, token, userAgent string) (*Service, error) {
	provider, err := store.IngestionProvider(ctx)
	if err != nil {
		return nil, fmt.Errorf("load provider: %w", err)
	}
	client, err := newClient(provider, cookie, token, userAgent)
	if err != nil {
		return nil, err
	}
	return &Service{store: store, provider: provider, client: client}, nil
}

func (s *Service) Run(ctx context.Context) error {
	due, err := s.store.ProviderSyncDue(ctx, s.provider.ID, time.Now())
	if err != nil {
		return fmt.Errorf("load sync state: %w", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.schedule(ctx, due)
	}()
	if s.client.events != "" {
		s.streamLoop(ctx)
	} else {
		<-ctx.Done()
	}
	<-done
	return nil
}

func nextMidnight(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
}

func (s *Service) schedule(ctx context.Context, immediate bool) {
	delay := time.Until(nextMidnight(time.Now()))
	if immediate {
		delay = 0
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			err := s.sync(ctx)
			if ctx.Err() != nil {
				return
			}
			delay = time.Until(nextMidnight(time.Now()))
			if err != nil {
				log.Printf("provider sync failed: %v", err)
				if recordErr := s.store.RecordProviderFailure(ctx, s.provider.ID, time.Now(), err.Error()); recordErr != nil {
					log.Printf("record provider sync failure: %v", recordErr)
				}
				if delay > retryInterval {
					delay = retryInterval
				}
			}
			timer.Reset(delay)
		}
	}
}

func (s *Service) sync(ctx context.Context) error {
	launches, err := s.client.fetch(ctx)
	if err != nil {
		return err
	}
	unmatched, err := s.store.SaveProviderLaunches(ctx, s.provider.ID, launches, time.Now())
	if err != nil {
		return fmt.Errorf("save provider snapshot: %w", err)
	}
	for _, vehicle := range unmatched {
		log.Printf("skipped launch: unmatched vehicle %q", vehicle)
	}
	log.Printf("provider sync completed: %d saved, %d unmatched", len(launches)-len(unmatched), len(unmatched))
	return nil
}

func (s *Service) streamLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.stream(ctx); err != nil && ctx.Err() == nil {
			log.Printf("provider event stream disconnected: %v; retrying in 5 seconds", err)
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Service) stream(ctx context.Context) error {
	resp, err := s.client.request(ctx, s.client.events, "text/event-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return errors.New("provider response is not an event stream")
	}
	return s.readStream(ctx, resp)
}

func (s *Service) readStream(ctx context.Context, resp *http.Response) error {
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var data []string
	eventType := ""
	size := 0
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(data) != 0 {
				if err := s.handleFrame(ctx, eventType, strings.Join(data, "\n")); err != nil {
					if errors.Is(err, errEventPersistence) {
						return err
					}
					log.Printf("provider event rejected: %v", err)
				}
			}
			data, eventType, size = nil, "", 0
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			value = ""
		} else {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			eventType = value
		case "data":
			size += len(value) + 1
			if size > 1<<20 {
				return errors.New("provider event exceeds size limit")
			}
			data = append(data, value)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read event stream: %w", err)
	}
	return errors.New("event stream closed by peer")
}

func (s *Service) handleFrame(ctx context.Context, eventType, raw string) error {
	if eventType == "connected" {
		var message struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(raw), &message); err != nil {
			return fmt.Errorf("invalid connected event: %w", err)
		}
		if message.Status != "ok" {
			return fmt.Errorf("unexpected connected event status %q", message.Status)
		}
		log.Printf("provider event stream connected")
		return nil
	}
	return s.handleEventType(ctx, eventType, raw)
}

func (s *Service) handleEvent(ctx context.Context, raw string) error {
	return s.handleEventType(ctx, "", raw)
}

func (s *Service) handleEventType(ctx context.Context, eventType, raw string) error {
	var message struct {
		Timestamp string          `json:"timestamp"`
		Event     string          `json:"event"`
		Data      json.RawMessage `json:"data"`
		ID        string          `json:"id"`
		Status    string          `json:"status"`
	}
	if err := json.Unmarshal([]byte(raw), &message); err != nil {
		return fmt.Errorf("invalid event JSON: %w", err)
	}
	if len(message.Data) != 0 && string(message.Data) != "null" {
		var payload struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal(message.Data, &payload); err != nil {
			return fmt.Errorf("invalid event data: %w", err)
		}
		message.ID, message.Status = payload.ID, payload.Status
	}
	if eventType == "" {
		eventType = message.Event
	}
	if eventType == "" && message.ID != "" && message.Status != "" {
		eventType = "status"
	}
	if eventType != "status" {
		return fmt.Errorf("unsupported event type %q", eventType)
	}
	status, ok := map[string]string{
		"Go for Launch":     "GO",
		"Hold":              "HOLD",
		"Abort":             "ABORT",
		"Launch Successful": "SUCCEED",
	}[message.Status]
	if !ok {
		return fmt.Errorf("unsupported event status %q", message.Status)
	}
	if strings.TrimSpace(message.ID) == "" {
		return errors.New("event has no launch ID")
	}
	receivedAt := time.Now().UTC()
	timestamp := receivedAt
	var sourceTimestamp *time.Time
	if message.Timestamp != "" {
		parsed, err := time.Parse(time.RFC3339Nano, message.Timestamp)
		if err != nil {
			return errors.New("event has invalid timestamp")
		}
		timestamp = parsed
		sourceTimestamp = &parsed
	}
	event := repository.StatusEvent{
		LaunchID: message.ID, Status: status, Timestamp: timestamp, SourceTimestamp: sourceTimestamp,
	}
	saved, err := s.store.SaveStatusEvent(ctx, s.provider.ID, event)
	if errors.Is(err, repository.ErrNotFound) {
		return fmt.Errorf("unknown launch %q", message.ID)
	}
	if err != nil {
		return fmt.Errorf("%w: %v", errEventPersistence, err)
	}
	if saved {
		if len(s.recent) == 10 {
			s.recent = s.recent[1:]
		}
		s.recent = append(s.recent, event)
	}
	return nil
}
