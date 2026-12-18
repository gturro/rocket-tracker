package http

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/domain"
)

type compactLaunchResponse struct {
	ID         string            `json:"id"`
	Rocket     string            `json:"rocket"`
	Mission    string            `json:"mission"`
	Net        string            `json:"net"`
	Location   string            `json:"location"`
	Simulated  bool              `json:"simulated"`
	Events     []compactEvent    `json:"events"`
	Trajectory compactTrajectory `json:"trajectory"`
}

type compactEvent struct {
	Name     string   `json:"n"`
	Phase    string   `json:"p"`
	Offset   float64  `json:"t"`
	Duration *float64 `json:"d,omitempty"`
}

type compactTrajectory struct {
	Rocket     [][2]float64 `json:"rocket"`
	Stage      [][2]float64 `json:"stage"`
	Separation *[2]float64  `json:"separation,omitempty"`
}

type trajectoryPoint struct {
	Time     float64 `json:"time"`
	Altitude float64 `json:"altitude"`
}

type storedTrajectory struct {
	Rocket     []trajectoryPoint `json:"rocket"`
	Stage      []trajectoryPoint `json:"stage"`
	Separation *trajectoryPoint  `json:"separation"`
}

type storedEvent struct {
	Name            string   `json:"name"`
	Phase           string   `json:"phase"`
	OffsetSeconds   *float64 `json:"offset_seconds"`
	DurationSeconds *float64 `json:"duration_seconds"`
}

func (a *api) nextCompactLaunch(w http.ResponseWriter, r *http.Request) {
	launch, err := a.store.NextLaunch(r.Context(), time.Now())
	if err != nil {
		respond(w, nil, err)
		return
	}

	response, err := compactLaunch(launch)
	respond(w, response, err)
}

func compactLaunch(launch *domain.Launch) (compactLaunchResponse, error) {
	if launch == nil || launch.Rocket == nil || launch.RocketType == nil || launch.Net == nil {
		return compactLaunchResponse{}, fmt.Errorf("launch is missing device-required data")
	}

	var trajectory storedTrajectory
	if err := json.Unmarshal(launch.RocketType.Trajectory, &trajectory); err != nil {
		return compactLaunchResponse{}, fmt.Errorf("decode launch trajectory: %w", err)
	}
	if len(trajectory.Rocket) == 0 {
		return compactLaunchResponse{}, fmt.Errorf("launch trajectory has no rocket path")
	}

	var events []storedEvent
	if err := json.Unmarshal(launch.RocketType.Events, &events); err != nil {
		return compactLaunchResponse{}, fmt.Errorf("decode launch events: %w", err)
	}

	compactEvents := make([]compactEvent, 0, len(events))
	for _, event := range events {
		if event.OffsetSeconds == nil {
			continue
		}
		if event.DurationSeconds != nil &&
			(math.IsNaN(*event.DurationSeconds) || math.IsInf(*event.DurationSeconds, 0) || *event.DurationSeconds < 0) {
			return compactLaunchResponse{}, fmt.Errorf("invalid duration for event %q", event.Name)
		}
		compactEvents = append(compactEvents, compactEvent{
			Name: event.Name, Phase: event.Phase, Offset: *event.OffsetSeconds, Duration: event.DurationSeconds,
		})
	}
	if len(compactEvents) == 0 {
		return compactLaunchResponse{}, fmt.Errorf("launch has no timed events")
	}

	compactPath := func(points []trajectoryPoint) [][2]float64 {
		result := make([][2]float64, 0, len(points))
		for _, point := range points {
			result = append(result, [2]float64{point.Time, point.Altitude})
		}
		return result
	}

	mission := ""
	if launch.MissionName != nil {
		mission = *launch.MissionName
	}

	location := ""
	if launch.Location != nil {
		location = *launch.Location
	}

	trajectoryResponse := compactTrajectory{
		Rocket: compactPath(trajectory.Rocket),
		Stage:  compactPath(trajectory.Stage),
	}
	if trajectory.Separation != nil {
		separation := [2]float64{trajectory.Separation.Time, trajectory.Separation.Altitude}
		trajectoryResponse.Separation = &separation
	}

	return compactLaunchResponse{
		ID:         launch.ID,
		Rocket:     launch.Rocket.Name,
		Mission:    mission,
		Net:        *launch.Net,
		Location:   location,
		Events:     compactEvents,
		Trajectory: trajectoryResponse,
	}, nil
}
