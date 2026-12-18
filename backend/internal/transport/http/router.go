package http

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type api struct {
	store *repository.Store
	ota   *OTAStore
}

func NewRouter(db *sql.DB) http.Handler {
	return NewRouterWithOTA(db, nil)
}

func NewRouterWithOTA(db *sql.DB, ota *OTAStore) http.Handler {
	a := &api{store: repository.New(db), ota: ota}

	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer)

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(a.authenticateDevice)
		r.Get("/launches/next/compact", a.nextCompactLaunch)
		r.Get("/ota/manifest", a.otaManifest)
		r.Get("/ota/firmware/{version}", a.otaFirmware)
		r.Post("/devices/{id}/heartbeat", a.heartbeat)
		r.Post("/testlaunch/time", a.testLaunchTime)
		r.NotFound(forbidden)
		r.MethodNotAllowed(forbidden)
	})

	return r
}

func (a *api) listLaunches(w http.ResponseWriter, r *http.Request) {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > 100 {
		limit = 50
	}
	launches, err := a.store.ListLaunches(r.Context(), limit)
	respond(w, launches, err)
}

func (a *api) nextLaunch(w http.ResponseWriter, r *http.Request) {
	launch, err := a.store.NextLaunch(r.Context(), time.Now())
	respond(w, launch, err)
}

func (a *api) getLaunch(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid launch id")
		return
	}
	launch, err := a.store.GetLaunch(r.Context(), id)
	respond(w, launch, err)
}

func (a *api) listRocketTypes(w http.ResponseWriter, r *http.Request) {
	types, err := a.store.ListRocketTypes(r.Context())
	respond(w, types, err)
}

func (a *api) getRocketType(w http.ResponseWriter, r *http.Request) {
	t, err := a.store.GetRocketType(r.Context(), chi.URLParam(r, "id"))
	respond(w, t, err)
}

func (a *api) listDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := a.store.ListDevices(r.Context())
	respond(w, devices, err)
}

func (a *api) heartbeat(w http.ResponseWriter, r *http.Request) {
	deviceID, _ := r.Context().Value(deviceIDKey{}).(string)
	if deviceID == "" || chi.URLParam(r, "id") != deviceID {
		forbidden(w, r)
		return
	}
	if err := a.store.RecordHeartbeat(r.Context(), deviceID, time.Now()); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type TestLaunchTimeRequest struct {
	Time int `json:"time"`
}

func (a *api) testLaunchTime(w http.ResponseWriter, r *http.Request) {
	var req TestLaunchTimeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.store.TestLaunchTime(req.Time); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func respond(w http.ResponseWriter, data any, err error) {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal error")
	default:
		writeJSON(w, http.StatusOK, data)
	}
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
