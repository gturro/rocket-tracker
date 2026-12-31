package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/domain"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func TestLaunchShowsCanonicalFamilyAndType(t *testing.T) {
	db, err := database.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO launches (id, name, status, rocket_id)
		SELECT 'family-test', 'Test', s.id, a.rocket_id
		FROM rocket_aliases a JOIN launch_statuses s ON s.name = 'SCHEDULED'
		WHERE a.alias = 'Long March 4B'`)
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Get("/api/v1/launches/{id}", (&api{store: repository.New(db)}).getLaunch)
	w := get(t, r, "GET", "/api/v1/launches/family-test")
	if w.Code != http.StatusOK {
		t.Fatalf("get launch: %d (%s)", w.Code, w.Body)
	}
	var launch struct {
		Rocket struct {
			Name string `json:"name"`
		} `json:"rocket"`
		RocketType struct {
			ID string `json:"id"`
		} `json:"rocket_type"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &launch); err != nil {
		t.Fatal(err)
	}
	if launch.Rocket.Name != "Long March" || launch.RocketType.ID != "RT-001" {
		t.Fatalf("launch rocket = %q (%s), want Long March (RT-001)", launch.Rocket.Name, launch.RocketType.ID)
	}
}

func TestLaunchShowsProviderVehicleName(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	provider, err := store.IngestionProvider(ctx)
	if err != nil {
		t.Fatal(err)
	}
	net := "2099-01-01T00:00:00Z"
	launches := []repository.ProviderLaunch{
		{ID: "one", Name: "First", Vehicle: "Falcon 9", Status: "SCHEDULED", Net: &net},
		{ID: "two", Name: "Second", Vehicle: "Falcon 9 FT5", Status: "SCHEDULED", Net: &net},
	}
	if unmatched, err := store.SaveProviderLaunches(ctx, provider.ID, launches, time.Now()); err != nil || len(unmatched) != 0 {
		t.Fatalf("save launches: unmatched %v, error %v", unmatched, err)
	}
	list, err := store.ListLaunches(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Rocket.Name != "Falcon 9" || list[1].Rocket.Name != "Falcon 9 FT5" ||
		list[0].Rocket.ID != list[1].Rocket.ID {
		t.Fatalf("launches did not retain distinct vehicle names for the same rocket: %+v", list)
	}

	launches[0].Vehicle = "Falcon Heavy reusable"
	if _, err := store.SaveProviderLaunches(ctx, provider.ID, launches, time.Now()); err != nil {
		t.Fatal(err)
	}
	a := &api{store: store}
	r := chi.NewRouter()
	r.Get("/api/v1/launches/next/compact", a.nextCompactLaunch)
	r.Get("/api/v1/launches/{id}", a.getLaunch)
	w := get(t, r, "GET", "/api/v1/launches/one")
	var full struct {
		Rocket struct {
			Name       string `json:"name"`
			RocketType string `json:"rocket_type"`
		} `json:"rocket"`
	}
	if w.Code != http.StatusOK {
		t.Fatalf("get launch: %d (%s)", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if full.Rocket.Name != "Falcon Heavy reusable" || full.Rocket.RocketType != "RT-010" {
		t.Fatalf("updated rocket = %+v", full.Rocket)
	}
	w = get(t, r, "GET", "/api/v1/launches/next/compact")
	var compact compactLaunchResponse
	if w.Code != http.StatusOK {
		t.Fatalf("get compact launch: %d (%s)", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &compact); err != nil {
		t.Fatal(err)
	}
	if compact.Rocket != "Falcon Heavy reusable" {
		t.Fatalf("compact rocket = %q", compact.Rocket)
	}
}

func TestCompactLaunchOmitsEventsWithoutTimes(t *testing.T) {
	mission, net := "Mission", "2026-12-15T12:00:00Z"
	launch := &domain.Launch{
		ID:          "1",
		MissionName: &mission,
		Net:         &net,
		Rocket:      &domain.Rocket{Name: "Test Rocket"},
		RocketType: &domain.RocketType{
			Trajectory: json.RawMessage(`{"rocket":[{"time":0,"altitude":0}],"stage":[],"separation":{"time":153,"altitude":5800}}`),
			Events: json.RawMessage(`[
				{"name":"Liftoff","phase":"launch","offset_seconds":0},
				{"name":"Unknown time","phase":"countdown","offset_seconds":null}
			]`),
		},
	}

	response, err := compactLaunch(launch)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Events) != 1 || response.Events[0].Name != "Liftoff" {
		t.Errorf("unexpected compact events: %+v", response.Events)
	}
	if response.Trajectory.Stage == nil || len(response.Trajectory.Stage) != 0 {
		t.Errorf("empty stage path should be encoded as an empty array: %+v", response.Trajectory.Stage)
	}
	if response.Trajectory.Separation == nil || *response.Trajectory.Separation != [2]float64{153, 5800} {
		t.Errorf("unexpected compact separation point: %+v", response.Trajectory.Separation)
	}
}

func TestCompactLaunchEventDurations(t *testing.T) {
	net := "2026-12-15T12:00:00Z"
	launch := &domain.Launch{
		ID: "1", Net: &net, Rocket: &domain.Rocket{Name: "Test Rocket"},
		RocketType: &domain.RocketType{
			Trajectory: json.RawMessage(`{"rocket":[{"time":0,"altitude":0}],"stage":[]}`),
			Events: json.RawMessage(`[
				{"name":"Default","phase":"flight","offset_seconds":0},
				{"name":"Custom","phase":"flight","offset_seconds":5,"duration_seconds":12.5},
				{"name":"Zero","phase":"flight","offset_seconds":10,"duration_seconds":0}
			]`),
		},
	}
	response, err := compactLaunch(launch)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(response.Events)
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]json.RawMessage
	if err := json.Unmarshal(body, &events); err != nil {
		t.Fatal(err)
	}
	if _, ok := events[0]["d"]; ok || string(events[1]["d"]) != "12.5" || string(events[2]["d"]) != "0" {
		t.Fatalf("unexpected event durations: %s", body)
	}

	launch.RocketType.Events = json.RawMessage(`[{"name":"Invalid","phase":"flight","offset_seconds":0,"duration_seconds":-1}]`)
	if _, err := compactLaunch(launch); err == nil {
		t.Fatal("negative duration accepted")
	}
}
