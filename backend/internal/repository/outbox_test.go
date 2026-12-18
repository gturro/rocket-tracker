package repository_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestStatusEventRejectsInvalidTopicAndPayload(t *testing.T) {
	for _, id := range []string{"bad/id", "bad+id", "bad#id", strings.Repeat("x", 115), strings.Repeat("\x01", 114)} {
		t.Run(id, func(t *testing.T) {
			ctx := context.Background()
			db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`UPDATE launches SET id=?`, id); err != nil {
				t.Fatal(err)
			}
			_, err = repository.New(db).SaveStatusEvent(ctx, 1, repository.StatusEvent{LaunchID: id, Status: "GO", Timestamp: time.Now()})
			if err == nil {
				t.Fatal("invalid event accepted")
			}
			var count int
			if err := db.QueryRow(`SELECT count(*) FROM outcomes`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("partial event saved: count=%d err=%v", count, err)
			}
		})
	}
}
