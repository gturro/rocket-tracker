package publisher

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
	appmqtt "github.com/gturro/rocket-tracker/backend/internal/transport/mqtt"
)

func TestBrokerDelivery(t *testing.T) {
	broker := os.Getenv("MQTT_TEST_BROKER")
	if broker == "" {
		t.Skip("MQTT_TEST_BROKER not set")
	}
	subscriber, err := appmqtt.NewClient(appmqtt.Options{Broker: broker, ClientID: "outbox-test-subscriber"})
	if err != nil {
		t.Fatal(err)
	}
	defer subscriber.Close()
	messages := make(chan []byte, 1)
	if err := subscriber.Subscribe("launch/status/launch-a", 1, func(_ appmqtt.Client, _ string, payload []byte) {
		select {
		case messages <- append([]byte(nil), payload...):
		default:
		}
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE launches SET id='launch-a'`); err != nil {
		cancel()
		t.Fatal(err)
	}
	store := repository.New(db)
	event := repository.StatusEvent{LaunchID: "launch-a", Status: "GO", Timestamp: time.Date(2026, 12, 13, 12, 33, 21, 0, time.UTC)}
	if _, err := store.SaveStatusEvent(ctx, 1, event); err != nil {
		cancel()
		t.Fatal(err)
	}
	firstAttempt := true
	s := New(store, func() (Client, error) {
		if firstAttempt {
			firstAttempt = false
			return nil, errors.New("simulated broker outage")
		}
		return appmqtt.NewPublisherClient(appmqtt.Options{Broker: broker, ClientID: "outbox-test-publisher"})
	})
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case data := <-messages:
		var got struct {
			EventID    int64     `json:"event_id"`
			LaunchID   string    `json:"launch_id"`
			Status     string    `json:"status"`
			OccurredAt time.Time `json:"occurred_at"`
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.EventID < 1 || got.LaunchID != event.LaunchID || got.Status != event.Status || !got.OccurredAt.Equal(event.Timestamp) {
			t.Fatalf("unexpected payload: %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("broker did not deliver event")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var published int
		if err := db.QueryRow(`SELECT count(*) FROM outbox WHERE published_at IS NOT NULL`).Scan(&published); err != nil {
			t.Fatal(err)
		}
		if published == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker acknowledgment not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
