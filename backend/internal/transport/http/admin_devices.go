package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type deviceRequest struct {
	ID          string          `json:"id"`
	DisplayName json.RawMessage `json:"display_name"`
}

type displayNameRequest struct {
	DisplayName json.RawMessage `json:"display_name"`
}

type credentialResponse struct {
	ID        int64   `json:"id"`
	CreatedAt string  `json:"created_at"`
	RevokedAt *string `json:"revoked_at"`
}

type issuedCredentialResponse struct {
	ID    int64  `json:"id"`
	Token string `json:"token"`
}

func decodeAdminJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("invalid trailing JSON")
	}
	return nil
}

func requireEmptyBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil {
		return true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1))
	if err != nil || len(body) != 0 {
		writeError(w, http.StatusBadRequest, "request body must be empty")
		return false
	}
	return true
}

func parseDisplayName(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, errors.New("display_name is required")
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return nil, errors.New("display_name must be a string or null")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return nil, errors.New("display_name must contain 1 to 120 UTF-8 bytes")
	}
	for _, char := range name {
		if unicode.IsControl(char) {
			return nil, errors.New("display_name must not contain control characters")
		}
	}
	return &name, nil
}

func adminDeviceID(r *http.Request) (string, bool) {
	values := r.URL.Query()["device_id"]
	if len(values) != 1 || !repository.ValidDeviceID(values[0]) {
		return "", false
	}
	return values[0], true
}

func (a *api) adminListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := a.store.ListDevices(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "devices unavailable")
		return
	}
	writeJSON(w, http.StatusOK, devices)
}

func (a *api) adminCancelEnrollment(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	err := a.store.CancelPendingEnrollment(r.Context(), deviceID)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "pending enrollment not found")
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "enrollment cancellation unavailable")
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *api) adminCreateDevice(w http.ResponseWriter, r *http.Request) {
	var request deviceRequest
	if err := decodeAdminJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid device request")
		return
	}
	if !repository.ValidDeviceID(request.ID) {
		writeError(w, http.StatusBadRequest, "invalid device ID")
		return
	}
	displayName, err := parseDisplayName(request.DisplayName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if a.actions == nil {
		writeError(w, http.StatusServiceUnavailable, "device actions unavailable")
		return
	}
	if err := a.actions.CreateDevice(r.Context(), request.ID, displayName); err != nil {
		switch {
		case errors.Is(err, repository.ErrConflict):
			writeError(w, http.StatusConflict, "device already exists")
		default:
			writeError(w, http.StatusInternalServerError, "device could not be created")
		}
		return
	}
	device, err := a.store.GetDevice(r.Context(), request.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "device could not be loaded")
		return
	}
	writeJSON(w, http.StatusCreated, device)
}

func (a *api) adminUpdateDevice(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	var request displayNameRequest
	if err := decodeAdminJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid device request")
		return
	}
	displayName, err := parseDisplayName(request.DisplayName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	device, err := a.store.UpdateDeviceName(r.Context(), deviceID, displayName)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "device could not be updated")
		return
	}
	writeJSON(w, http.StatusOK, device)
}

func (a *api) adminDeleteDevice(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	if a.actions == nil {
		writeError(w, http.StatusServiceUnavailable, "device actions unavailable")
		return
	}
	if a.broker != nil {
		if err := a.broker.RevokeDevice(r.Context(), deviceID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "broker revocation is pending")
			return
		}
	}
	err := a.actions.DeleteDevice(r.Context(), deviceID)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "device could not be deleted")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) adminListCredentials(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	credentials, err := a.store.ListDeviceCredentials(r.Context(), deviceID)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "credentials unavailable")
		return
	}
	response := make([]credentialResponse, 0, len(credentials))
	for _, credential := range credentials {
		var revokedAt *string
		if credential.RevokedAt.Valid {
			value := credential.RevokedAt.String
			revokedAt = &value
		}
		response = append(response, credentialResponse{
			ID: credential.ID, CreatedAt: credential.CreatedAt, RevokedAt: revokedAt,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *api) adminIssueCredential(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	id, token, err := a.store.IssueDeviceToken(r.Context(), deviceID)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "credential could not be issued")
		return
	}
	writeJSON(w, http.StatusCreated, issuedCredentialResponse{ID: id, Token: token})
}

func (a *api) adminRevokeCredential(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	values := r.URL.Query()["credential_id"]
	if len(values) != 1 {
		writeError(w, http.StatusBadRequest, "a valid credential_id is required")
		return
	}
	credentialID, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || credentialID < 1 || strconv.FormatInt(credentialID, 10) != values[0] {
		writeError(w, http.StatusBadRequest, "a valid credential_id is required")
		return
	}
	err = a.store.RevokeDeviceCredential(r.Context(), deviceID, credentialID)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "active credential not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "credential could not be revoked")
		return
	}
	if a.broker != nil {
		if err := a.broker.WaitForDeviceRevocation(r.Context(), deviceID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "broker revocation is pending")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) adminRevokeAllCredentials(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	if _, err := a.store.RevokeAllDeviceCredentials(r.Context(), deviceID); errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "credentials could not be revoked")
		return
	}
	if a.broker != nil {
		if err := a.broker.WaitForDeviceRevocation(r.Context(), deviceID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "broker revocation is pending")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) adminSetDeviceBrightness(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	a.setDeviceBrightnessForID(w, r, deviceID)
}

func (a *api) adminSetDeviceResetNVS(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	a.setDeviceResetNVSForID(w, r, deviceID)
}
