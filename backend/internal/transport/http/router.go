package http

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/gturro/rocket-tracker/backend/internal/brokerprovisioning"
	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type brokerLifecycle interface {
	WaitForEnrollment(context.Context, string, string) error
	WaitForDeviceRevocation(context.Context, string) error
	WaitForReleaseRevocation(context.Context, string) error
	RevokeDevice(context.Context, string) error
}

type api struct {
	store             *repository.Store
	ota               *OTAStore
	actions           *remoteconfig.Store
	broker            brokerLifecycle
	adminToken        string
	invitationMailer  invitationMailer
	enrollmentEnabled bool
}

func NewRouter(db *sql.DB) http.Handler {
	return NewRouterWithOTA(db, nil)
}

func NewRouterWithOTA(db *sql.DB, ota *OTAStore) http.Handler {
	actions := remoteconfig.NewStore(db)
	if err := actions.Load(context.Background()); err != nil {
		// The cache remains usable and will surface storage failures on config requests.
		// Heartbeat timestamp recording is independent of action delivery.
	}
	return NewRouterWithActions(db, ota, actions, os.Getenv("ADMIN_API_TOKEN"))
}

func NewRouterWithActions(db *sql.DB, ota *OTAStore, actions *remoteconfig.Store, adminToken ...string) http.Handler {
	token := ""
	if len(adminToken) > 0 {
		token = adminToken[0]
	}
	return newRouterWithDependencies(db, ota, actions, token, newResendInvitationMailer(), enrollmentRuntimeReady(), nil)
}

func NewRouterWithBroker(db *sql.DB, ota *OTAStore, actions *remoteconfig.Store, token string, broker *brokerprovisioning.Service) http.Handler {
	return newRouterWithDependencies(db, ota, actions, token, newResendInvitationMailer(), enrollmentRuntimeReady(), broker)
}

func enrollmentRuntimeReady() bool {
	if os.Getenv("ENROLLMENT_ENABLED") != "true" || os.Getenv("BROKER_PROVISIONING_READY") != "true" {
		return false
	}
	key := os.Getenv("ENROLLMENT_ESCROW_KEY")
	decoded, err := base64.RawStdEncoding.DecodeString(key)
	if err != nil || len(decoded) != 32 {
		decoded, err = base64.RawURLEncoding.DecodeString(key)
	}
	return err == nil && len(decoded) == 32
}

func newRouterWithDependencies(db *sql.DB, ota *OTAStore, actions *remoteconfig.Store, token string, mailer invitationMailer, enrollmentEnabled bool, broker brokerLifecycle) http.Handler {
	a := &api{
		store: repository.New(db), ota: ota, actions: actions, broker: broker, adminToken: token,
		invitationMailer: mailer, enrollmentEnabled: enrollmentEnabled && broker != nil,
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer, middleware.Logger)

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Use(noStore)
		r.Use(a.authenticateAdmin)
		r.Get("/devices", a.adminListDevices)
		r.Post("/devices", a.adminCreateDevice)
		r.Post("/factory-devices", a.adminRegisterFactory)
		r.Post("/invitations", a.adminCreateInvitation)
		r.Get("/invitations", a.adminListInvitations)
		r.Post("/invitations/resend", a.adminResendInvitation)
		r.Delete("/invitations", a.adminRevokeInvitation)
		r.Patch("/devices", a.adminUpdateDevice)
		r.Delete("/devices", a.adminDeleteDevice)
		r.Get("/credentials", a.adminListCredentials)
		r.Post("/credentials", a.adminIssueCredential)
		r.Delete("/credentials", a.adminRevokeCredential)
		r.Post("/credentials/revoke-all", a.adminRevokeAllCredentials)
		r.Put("/devices/brightness", a.adminSetDeviceBrightness)
		r.Post("/devices/reset-nvs", a.adminSetDeviceResetNVS)
		r.Post("/devices/enrollment/cancel", a.adminCancelEnrollment)
		r.With(a.requireEnrollmentEnabled).Post("/devices/release", a.adminRelease)
		r.Put("/devices/{id}/config", a.setDeviceConfig)
		r.Put("/devices/{id}/config/brightness", a.setDeviceBrightness)
		r.Post("/devices/{id}/config/reset-nvs", a.setDeviceResetNVS)
		r.Put("/devices/{id}/brightness", a.setDeviceBrightness)
		r.Post("/devices/{id}/reset-nvs", a.setDeviceResetNVS)
	})

	r.Route("/api/v1/enrollment", func(r chi.Router) {
		r.Use(noStore)
		r.Use(a.requireEnrollmentEnabled)
		r.Post("/challenge", a.enrollmentChallenge)
		r.Post("/start", a.enrollmentStart)
		r.Post("/poll", a.enrollmentPoll)
		r.Post("/ack", a.enrollmentAck)
		r.Post("/release/ack", a.deviceReleaseAck)
	})

	r.Route("/api/v1/invitations", func(r chi.Router) {
		r.Use(noStore)
		r.Post("/accept", a.publicAcceptInvitation)
	})

	r.Route("/api/v1/customer", func(r chi.Router) {
		r.Use(noStore)
		r.Post("/auth/sign-in", a.customerSignIn)
		r.Post("/auth/login", a.customerSignIn)
		r.Route("/", func(r chi.Router) {
			r.With(a.requireCustomer).Get("/auth/session", a.customerSession)
			r.With(a.requireCustomer).Get("/devices", a.customerDevices)
			r.With(a.requireCustomer).Get("/features", a.customerFeatures)
			r.With(a.requireCustomerMutation).Post("/auth/sign-out", a.customerSignOut)
			r.With(a.requireCustomerMutation, a.requireEnrollmentEnabled).Post("/claims/status", a.customerClaimStatus)
			r.With(a.requireCustomerMutation, a.requireEnrollmentEnabled).Post("/claims", a.customerClaim)
			r.With(a.requireCustomerMutation).Patch("/devices", a.customerUpdateDevice)
			r.With(a.requireCustomerMutation).Put("/devices/config", a.customerSetDeviceConfig)
			r.With(a.requireCustomerMutation).Put("/devices/brightness", a.customerSetBrightness)
			r.With(a.requireCustomerMutation, a.requireEnrollmentEnabled).Post("/devices/reset-nvs", a.customerResetNVS)
			r.With(a.requireCustomerMutation, a.requireEnrollmentEnabled).Post("/devices/release", a.customerRelease)
		})
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(a.authenticateDevice)
		r.Get("/launches/next/compact", a.nextCompactLaunch)
		r.Get("/ota/manifest", a.otaManifest)
		r.Get("/ota/firmware/{version}", a.otaFirmware)
		r.Post("/devices/heartbeat", a.heartbeatCanonical)
		r.With(noStore).Get("/devices/config", a.deviceConfig)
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
	a.recordHeartbeatAndRespond(w, r, deviceID)
}

func (a *api) heartbeatCanonical(w http.ResponseWriter, r *http.Request) {
	deviceID, _ := r.Context().Value(deviceIDKey{}).(string)
	if deviceID == "" {
		forbidden(w, r)
		return
	}
	a.recordHeartbeatAndRespond(w, r, deviceID)
}

func (a *api) recordHeartbeatAndRespond(w http.ResponseWriter, r *http.Request, deviceID string) {
	if err := a.store.RecordHeartbeat(r.Context(), deviceID, time.Now()); err != nil {
		respond(w, nil, err)
		return
	}
	releaseID, err := a.store.PendingDeviceRelease(r.Context(), deviceID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "device release unavailable")
		return
	}
	if releaseID != "" {
		writeJSON(w, http.StatusOK, map[string]bool{"config": true})
		return
	}
	if a.actions.Pending(deviceID) {
		writeJSON(w, http.StatusOK, map[string]bool{"config": true})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) deviceConfig(w http.ResponseWriter, r *http.Request) {
	deviceID, _ := r.Context().Value(deviceIDKey{}).(string)
	if deviceID == "" {
		forbidden(w, r)
		return
	}
	releaseID, err := a.store.PendingDeviceRelease(r.Context(), deviceID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "device release unavailable")
		return
	}
	if releaseID != "" {
		writeJSON(w, http.StatusOK, map[string]string{"releaseCredentials": releaseID})
		return
	}
	payload, ok, err := a.actions.Consume(r.Context(), deviceID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "configuration unavailable")
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(payload)
}

func readActionBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid action payload")
		return nil, false
	}
	if len(raw) == 0 || len(raw) > 4096 {
		writeError(w, http.StatusBadRequest, "invalid action payload")
		return nil, false
	}
	return json.RawMessage(raw), true
}

func (a *api) setDeviceConfig(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(chi.URLParam(r, "id"))
	if deviceID == "" {
		writeError(w, http.StatusBadRequest, "invalid device id")
		return
	}
	payload, ok := readActionBody(w, r)
	if !ok {
		return
	}
	if err := a.actions.Publish(r.Context(), deviceID, payload); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "device not found")
			return
		}
		if _, validationErr := remoteconfig.ParsePayload(payload); validationErr != nil {
			writeError(w, http.StatusBadRequest, validationErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "configuration unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) setDeviceBrightness(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(chi.URLParam(r, "id"))
	if deviceID == "" {
		writeError(w, http.StatusBadRequest, "invalid device id")
		return
	}
	a.setDeviceBrightnessForID(w, r, deviceID)
}

func (a *api) setDeviceBrightnessForID(w http.ResponseWriter, r *http.Request, deviceID string) {
	payload, ok := readActionBody(w, r)
	if !ok {
		return
	}
	normalized, err := remoteconfig.ParsePayload(payload)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(normalized, &fields); err != nil {
		writeError(w, http.StatusBadRequest, "invalid action payload")
		return
	}
	if _, exists := fields["brightness"]; !exists {
		writeError(w, http.StatusBadRequest, "brightness is required")
		return
	}
	if err := a.actions.Publish(r.Context(), deviceID, normalized); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "device not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "configuration unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) setDeviceResetNVS(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(chi.URLParam(r, "id"))
	if deviceID == "" {
		writeError(w, http.StatusBadRequest, "invalid device id")
		return
	}
	a.setDeviceResetNVSForID(w, r, deviceID)
}

func (a *api) setDeviceResetNVSForID(w http.ResponseWriter, r *http.Request, deviceID string) {
	if err := a.actions.SetResetNVS(r.Context(), deviceID); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "device not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "configuration unavailable")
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

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
