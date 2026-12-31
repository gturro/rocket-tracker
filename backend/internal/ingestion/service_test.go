package ingestion

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

const snapshot = `{"count":3,"results":[
	{"id":"launch-a","name":"Electron | A","vehicle":"Electron","mission":"A","status_id":2,
	 "net":"2030-01-01T00:00:00Z","location":"Rocket Lab Launch Complex 1, Mahia Peninsula, New Zealand"},
	{"id":"launch-b","name":"Falcon 9 | B","vehicle":"Falcon 9","mission":"B","status_id":1,
	 "net":"2030-01-02T00:00:00Z","location":"Wallops Flight Facility, Virginia, USA"},
	{"id":"launch-c","name":"Unknown | C","vehicle":"Missing Rocket","status_id":2,"location":"Unknown"}
]}`

func setupService(t *testing.T, handler http.HandlerFunc) (*Service, *sql.DB, *sql.DB) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "shared.db")
	db, err := database.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	other, err := database.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	if _, err := db.Exec(`UPDATE providers SET domain=?, launches_url=?, events_url=?`,
		server.URL, "/launches", "/events"); err != nil {
		t.Fatal(err)
	}
	service, err := New(context.Background(), repository.New(db), "test-cookie=example", "example-token", "")
	if err != nil {
		t.Fatal(err)
	}
	return service, db, other
}

func TestSnapshotAndEventsAcrossConnections(t *testing.T) {
	var body = snapshot
	s, _, other := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "test-cookie=example" || r.Header.Get("X-Or-Token") != "example-token" {
			t.Error("provider credentials were not sent")
		}
		switch r.URL.Path {
		case "/launches":
			fmt.Fprint(w, body)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fmt.Fprint(w, ": keepalive\n\n")
			for _, status := range []string{"Go for Launch", "Go for Launch", "Hold", "Go for Launch"} {
				fmt.Fprintf(w, "event: status\ndata: %s\n\n", eventJSON("launch-a", status))
			}
		}
	})
	ctx := context.Background()
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	var status, location, rocketType string
	if err := other.QueryRow(`SELECT ls.name, l.location, r.rocket_type FROM launches l
		JOIN launch_statuses ls ON ls.id=l.status JOIN rockets r ON r.id=l.rocket_id WHERE l.id='launch-a'`).
		Scan(&status, &location, &rocketType); err != nil {
		t.Fatal(err)
	}
	if status != "SCHEDULED" || location != "New Zealand" || rocketType != "RT-001" {
		t.Fatalf("snapshot: %s, %q, %s", status, location, rocketType)
	}
	if location != "New Zealand" {
		t.Fatalf("location exceeds 25 characters: %q", location)
	}
	if err := other.QueryRow(`SELECT location FROM launches WHERE id='launch-b'`).Scan(&location); err != nil || location != "Virginia, USA" {
		t.Fatalf("second location: %q, %v", location, err)
	}
	var count int
	if err := other.QueryRow(`SELECT count(*) FROM launches WHERE id='launch-c'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unmatched launch saved: %d, %v", count, err)
	}
	if err := s.stream(ctx); err == nil || err.Error() != "event stream closed by peer" {
		t.Fatalf("stream: %v", err)
	}
	assertEvents(t, other, "launch-a", 3, "GO")

	restarted, err := New(ctx, s.store, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.handleEvent(ctx, eventJSON("launch-a", "Go for Launch")); err != nil {
		t.Fatal(err)
	}
	assertEvents(t, other, "launch-a", 3, "GO")

	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := restarted.handleEvent(ctx, eventJSON("launch-a", "Go for Launch")); err != nil {
		t.Fatal(err)
	}
	assertEvents(t, other, "launch-a", 4, "GO")
	if err := restarted.handleEvent(ctx, eventJSON("missing", "Hold")); err == nil {
		t.Fatal("unknown launch was accepted")
	}

	for i := 0; i < 12; i++ {
		status := "Hold"
		if i%2 == 1 {
			status = "Go for Launch"
		}
		if err := restarted.handleEvent(ctx, eventJSON("launch-a", status)); err != nil {
			t.Fatal(err)
		}
	}
	if len(restarted.recent) != 10 {
		t.Fatalf("recent event count = %d, want 10", len(restarted.recent))
	}
	if err := restarted.handleEvent(ctx, eventJSON("launch-a", "Go for Launch")); err != nil {
		t.Fatal(err)
	}
	assertEvents(t, other, "launch-a", 16, "GO")

	body = `{"count":2,"results":[]}`
	if err := s.sync(ctx); err == nil {
		t.Fatal("incomplete snapshot accepted")
	}
	assertEvents(t, other, "launch-a", 16, "GO")
}

func TestSnapshotMatchesRocketAlias(t *testing.T) {
	s, _, db := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"count":1,"results":[
			{"id":"launch-alias","name":"Long March launch","vehicle":"Long March 4B","status_id":2}
		]}`)
	})
	if err := s.sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	var name, rocketType string
	err := db.QueryRow(`SELECT r.name, r.rocket_type
		FROM launches l JOIN rockets r ON r.id = l.rocket_id
		WHERE l.id = 'launch-alias'`).Scan(&name, &rocketType)
	if err != nil {
		t.Fatal(err)
	}
	if name != "Long March" || rocketType != "RT-001" {
		t.Fatalf("matched rocket = %q (%s), want Long March (RT-001)", name, rocketType)
	}
	launch, err := s.store.GetLaunch(context.Background(), "launch-alias")
	if err != nil {
		t.Fatal(err)
	}
	if launch.Rocket == nil || launch.Rocket.Name != "Long March 4B" {
		t.Fatalf("launch rocket = %+v, want provider vehicle Long March 4B", launch.Rocket)
	}

	var changZhengID, longMarchID int64
	if err := db.QueryRow(`SELECT rocket_id FROM rocket_aliases WHERE provider_id = ? AND alias = ?`,
		s.provider.ID, "Chang Zheng 4B").Scan(&changZhengID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT rocket_id FROM rocket_aliases WHERE provider_id = ? AND alias = ?`,
		s.provider.ID, "Long March 4B").Scan(&longMarchID); err != nil {
		t.Fatal(err)
	}
	if changZhengID != longMarchID {
		t.Fatalf("Chang Zheng and Long March aliases resolve to different rockets: %d != %d", changZhengID, longMarchID)
	}
}

func TestSnapshotImportsAdditionalVehicles(t *testing.T) {
	s, _, db := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"count":4,"results":[
			{"id":"long-march","name":"A","vehicle":"Long March 10A","status_id":2},
			{"id":"mir","name":"B","vehicle":"Mir","status_id":2},
			{"id":"kairos","name":"C","vehicle":"KAIROS","status_id":2},
			{"id":"firefly","name":"D","vehicle":"Firefly Alpha Block 2","status_id":2}
		]}`)
	})
	if err := s.sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, family, rocketType string
	}{
		{"long-march", "Long March", "RT-002"},
		{"mir", "Mir", "RT-008"},
		{"kairos", "Kairos", "RT-008"},
		{"firefly", "Firefly", "RT-001"},
	} {
		var family, rocketType string
		err := db.QueryRow(`SELECT r.name, r.rocket_type
			FROM launches l JOIN rockets r ON r.id = l.rocket_id WHERE l.id = ?`,
			tc.id).Scan(&family, &rocketType)
		if err != nil || family != tc.family || rocketType != tc.rocketType {
			t.Errorf("%s = %q (%s), want %q (%s): %v", tc.id, family, rocketType, tc.family, tc.rocketType, err)
		}
	}
	var unmatched int
	if err := db.QueryRow(`SELECT COUNT(*) FROM unmatched_vehicles`).Scan(&unmatched); err != nil || unmatched != 0 {
		t.Errorf("unmatched vehicles = %d, want 0: %v", unmatched, err)
	}
}

func TestUnmatchedVehiclesPersistAndCanBeMapped(t *testing.T) {
	s, db, other := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"count":3,"results":[
			{"id":"unknown-a","name":"A","vehicle":"Unlisted Vehicle A","status_id":2},
			{"id":"unknown-b","name":"B","vehicle":"Unlisted Vehicle B","status_id":2},
			{"id":"known","name":"Known","vehicle":"Electron","status_id":2}
		]}`)
	})
	ctx := context.Background()
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}

	var count int
	if err := other.QueryRow(`SELECT COUNT(*) FROM unmatched_vehicles WHERE provider_id = ?`, s.provider.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("unmatched vehicle count = %d, want 2: %v", count, err)
	}
	if err := other.QueryRow(`SELECT COUNT(*) FROM launches WHERE id IN ('unknown-a', 'unknown-b')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unmatched launch count = %d, want 0: %v", count, err)
	}

	_, err := db.Exec(`INSERT INTO rocket_aliases(provider_id, alias, rocket_id)
		SELECT ?, 'Unlisted Vehicle B', rocket_id FROM rocket_aliases WHERE provider_id = ? AND alias = 'Electron'`, s.provider.ID, s.provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := other.QueryRow(`SELECT COUNT(*) FROM launches WHERE id = 'unknown-b'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("mapped launch count = %d, want 1: %v", count, err)
	}
	if err := other.QueryRow(`SELECT COUNT(*) FROM unmatched_vehicles u
		WHERE u.provider_id = ? AND NOT EXISTS (
			SELECT 1 FROM rocket_aliases a WHERE a.provider_id = u.provider_id AND a.alias = u.vehicle_name
		)`, s.provider.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unresolved vehicle count = %d, want 1: %v", count, err)
	}
}

func TestUnmatchedVehicleObservationsAreTransactional(t *testing.T) {
	s, db, other := setupService(t, func(w http.ResponseWriter, r *http.Request) {})
	ctx := context.Background()
	first := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	last := first.Add(time.Hour)
	launch := repository.ProviderLaunch{ID: "unknown", Name: "Unknown", Vehicle: "Unknown Vehicle", Status: "SCHEDULED"}
	for _, when := range []time.Time{first, last} {
		if _, err := s.store.SaveProviderLaunches(ctx, s.provider.ID, []repository.ProviderLaunch{launch, launch}, when); err != nil {
			t.Fatal(err)
		}
	}
	var firstSeen, lastSeen string
	if err := other.QueryRow(`SELECT first_seen_at, last_seen_at FROM unmatched_vehicles
		WHERE provider_id = ? AND vehicle_name = ?`, s.provider.ID, launch.Vehicle).Scan(&firstSeen, &lastSeen); err != nil {
		t.Fatal(err)
	}
	if firstSeen != first.Format(time.RFC3339Nano) || lastSeen != last.Format(time.RFC3339Nano) {
		t.Fatalf("observation times = %q, %q", firstSeen, lastSeen)
	}
	if _, err := db.Exec(`INSERT INTO providers(name) VALUES ('another')`); err != nil {
		t.Fatal(err)
	}
	var anotherID int64
	if err := db.QueryRow(`SELECT id FROM providers WHERE name = 'another'`).Scan(&anotherID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.SaveProviderLaunches(ctx, anotherID, []repository.ProviderLaunch{launch}, first); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := other.QueryRow(`SELECT COUNT(*) FROM unmatched_vehicles WHERE vehicle_name = ?`, launch.Vehicle).Scan(&count); err != nil || count != 2 {
		t.Fatalf("provider-scoped observations = %d, want 2: %v", count, err)
	}

	launch.Vehicle = "Rolled Back"
	bad := repository.ProviderLaunch{ID: "bad", Name: "Bad", Vehicle: "Electron", Status: "INVALID"}
	if _, err := s.store.SaveProviderLaunches(ctx, s.provider.ID, []repository.ProviderLaunch{launch, bad}, last); err == nil {
		t.Fatal("expected invalid status to fail")
	}
	if err := other.QueryRow(`SELECT COUNT(*) FROM unmatched_vehicles WHERE vehicle_name = 'Rolled Back'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled-back observations = %d, want 0: %v", count, err)
	}
}

func eventJSON(id, status string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-13T12:33:21.749Z","event":"status","data":{"id":%q,"status":%q}}`, id, status)
}

func assertEvents(t *testing.T, db *sql.DB, launch string, want int, wantStatus string) {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM outcomes WHERE launch_id=?`, launch).Scan(&count); err != nil || count != want {
		t.Fatalf("events = %d, want %d: %v", count, want, err)
	}
	var status string
	if err := db.QueryRow(`SELECT ls.name FROM launches l JOIN launch_statuses ls ON ls.id=l.status WHERE l.id=?`, launch).Scan(&status); err != nil || status != wantStatus {
		t.Fatalf("status = %q, want %q: %v", status, wantStatus, err)
	}
}

func TestLocation(t *testing.T) {
	for input, want := range map[string]string{
		"Rocket Lab Launch Complex 1, Mahia Peninsula, New Zealand": "New Zealand",
		"Wallops Flight Facility, Virginia, USA":                    "Virginia, USA",
		"Pad, Texas, USA":                                           "Texas, USA",
		"Pad, City, Texas, USA":                                     "Texas, USA",
		"Unknown launch location":                                   "Unknown",
		"abcdefghijklmnopqrstuvwxyz":                                "abcdefghijklmnopqrstu",
		"場所, 日本":                                                    "場所, 日本",
	} {
		if got := shortLocation(input); got != want {
			t.Errorf("shortLocation(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestProviderValidationAndSchedule(t *testing.T) {
	p := repository.Provider{Domain: "example.com", LaunchesURL: "https://other.example/launches"}
	if _, err := newClient(p, "private", "private", ""); err == nil {
		t.Fatal("accepted a different credential destination")
	}
	got := nextMidnight(time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC))
	if want := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("next midnight = %v, want %v", got, want)
	}
}

func TestRunFirstStartAndRestart(t *testing.T) {
	calls := make(chan struct{}, 2)
	s, db, _ := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/launches" {
			calls <- struct{}{}
			fmt.Fprint(w, `{"count":0,"results":[]}`)
			return
		}
		http.Error(w, "not available", http.StatusServiceUnavailable)
	})
	s.client.events = ""
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("first start did not sync")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM provider_sync_state WHERE last_success_at IS NOT NULL`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sync did not persist")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	go func() { done <- s.Run(ctx) }()
	select {
	case <-calls:
		t.Error("restart ran an extra sync")
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEventValidation(t *testing.T) {
	s, _, _ := setupService(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, snapshot) })
	if err := s.sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	for _, raw := range []string{
		`not json`,
		strings.Replace(eventJSON("launch-a", "Hold"), `"status"`, `"other"`, 1),
		eventJSON("launch-a", "unexpected"),
	} {
		if err := s.handleEvent(context.Background(), raw); err == nil {
			t.Errorf("accepted invalid event %q", raw)
		}
	}

}

func TestFlatStatusEventWithoutSourceTimestamp(t *testing.T) {
	s, _, db := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, snapshot)
	})
	if err := s.sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	raw := `{"id":"launch-a","status":"Launch Successful","webcast_live":false,"net":"2026-12-16T03:21:00Z","vehicle":"Kinetica 1"}`
	if err := s.handleEventType(context.Background(), "status", raw); err != nil {
		t.Fatal(err)
	}
	assertEvents(t, db, "launch-a", 1, "SUCCEED")

	var sourceTimestamp sql.NullString
	if err := db.QueryRow(`SELECT source_timestamp FROM outcomes WHERE launch_id='launch-a'`).Scan(&sourceTimestamp); err != nil {
		t.Fatal(err)
	}
	if sourceTimestamp.Valid {
		t.Fatalf("missing source timestamp was stored as %q", sourceTimestamp.String)
	}

	if err := s.handleEventType(context.Background(), "status", raw); err != nil {
		t.Fatal(err)
	}
	assertEvents(t, db, "launch-a", 1, "SUCCEED")
}

func TestConnectedEventIsLogged(t *testing.T) {
	s, _, _ := setupService(t, func(w http.ResponseWriter, r *http.Request) {})
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)

	resp := &http.Response{Body: io.NopCloser(strings.NewReader(
		": keepalive\n\nevent: connected\ndata: {\"status\":\"ok\"}\n\n:keepalive\n\n",
	))}
	if err := s.readStream(context.Background(), resp); err == nil || err.Error() != "event stream closed by peer" {
		t.Fatalf("readStream: %v", err)
	}
	if !strings.Contains(output.String(), "provider event stream connected") {
		t.Fatalf("connected event was not logged: %q", output.String())
	}
}

type cancelLogWriter struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelLogWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.cancel()
	return n, err
}

func TestStreamLoopLogsPeerClosure(t *testing.T) {
	s, _, _ := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := &cancelLogWriter{cancel: cancel}
	previous := log.Writer()
	log.SetOutput(output)
	defer log.SetOutput(previous)

	s.streamLoop(ctx)

	want := "provider event stream disconnected: event stream closed by peer; retrying in 5 seconds"
	if !strings.Contains(output.String(), want) {
		t.Fatalf("disconnect was not logged: %q", output.String())
	}
}

func TestSnapshotStatusMappingAndFailure(t *testing.T) {
	body := `{"count":2,"results":[
			{"id":"success","name":"Success","vehicle":"Electron","status_id":3},
			{"id":"failure","name":"Failure","vehicle":"Falcon 9","status_id":4}
		]}`
	code := http.StatusOK
	s, _, other := setupService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	})
	if err := s.sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"success": "SUCCEED", "failure": "FAILURE"} {
		var got string
		if err := other.QueryRow(`SELECT ls.name FROM launches l JOIN launch_statuses ls ON ls.id=l.status WHERE l.id=?`, id).Scan(&got); err != nil || got != want {
			t.Fatalf("%s status = %q, want %q: %v", id, got, want, err)
		}
	}
	code = http.StatusUnauthorized
	if err := s.sync(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error, got %v", err)
	}
	var count int
	if err := other.QueryRow(`SELECT count(*) FROM launches WHERE id IN ('success','failure')`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("failed fetch changed launches: count=%d, error=%v", count, err)
	}
}

func TestDuplicateAfterCacheEviction(t *testing.T) {
	s, db, _ := setupService(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, snapshot) })
	if err := s.sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.handleEvent(context.Background(), eventJSON("launch-a", "Go for Launch")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 11; i++ {
		status := "Hold"
		if i%2 == 1 {
			status = "Go for Launch"
		}
		if err := s.handleEvent(context.Background(), eventJSON("launch-b", status)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.handleEvent(context.Background(), eventJSON("launch-a", "Go for Launch")); err != nil {
		t.Fatal(err)
	}
	assertEvents(t, db, "launch-a", 1, "GO")
}
