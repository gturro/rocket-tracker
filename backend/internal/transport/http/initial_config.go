package http

import (
	"errors"
	"net/http"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func (a *api) initialDeviceConfig(w http.ResponseWriter, r *http.Request) {
	deviceID, _ := r.Context().Value(deviceIDKey{}).(string)
	if deviceID == "" {
		forbidden(w, r)
		return
	}
	config, err := a.store.InitialDeviceConfiguration(r.Context(), deviceID)
	respondInitialDeviceConfig(w, config, err)
}

func (a *api) adminInitialDeviceConfig(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	config, err := a.store.InitialDeviceConfiguration(r.Context(), deviceID)
	respondInitialDeviceConfig(w, config, err)
}

func (a *api) customerInitialDeviceConfig(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	user, _ := customerUser(r)
	config, err := a.store.OwnedInitialDeviceConfiguration(r.Context(), user.ID, deviceID)
	respondInitialDeviceConfig(w, config, err)
}

func respondInitialDeviceConfig(w http.ResponseWriter, config *repository.InitialDeviceConfiguration, err error) {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "device not found")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "initial configuration unavailable")
	case config == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, config)
	}
}
