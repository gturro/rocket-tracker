package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/remoteconfig"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type challengeRequest struct {
	FactoryID string `json:"factory_id"`
}

type startEnrollmentRequest struct {
	FactoryID   string `json:"factory_id"`
	ChallengeID string `json:"challenge_id"`
	Nonce       string `json:"nonce"`
	Verifier    string `json:"verifier"`
	Action      string `json:"action"`
	Protocol    string `json:"protocol"`
	Signature   string `json:"signature"`
}

type pollRequest struct {
	EnrollmentID string `json:"enrollment_id"`
	Verifier     string `json:"verifier"`
}

type ackRequest struct {
	EnrollmentID string `json:"enrollment_id"`
	Verifier     string `json:"verifier"`
	API          struct {
		Token string `json:"token"`
	} `json:"api"`
}

type claimRequest struct {
	Code      string `json:"code"`
	Confirmed bool   `json:"confirmed"`
}

func decodeBoundedEnrollmentJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid request")
		return false
	}
	return true
}

func (a *api) enrollmentChallenge(w http.ResponseWriter, r *http.Request) {
	var req challengeRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	id, nonce, err := a.store.CreateEnrollmentChallenge(r.Context(), strings.TrimSpace(req.FactoryID))
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "factory identity not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "challenge unavailable")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"challenge_id": id, "nonce": nonce, "expires_in_seconds": 300, "protocol": "2"})
}

func (a *api) requireEnrollmentEnabled(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.enrollmentEnabled {
			writeError(w, http.StatusServiceUnavailable, "device enrollment is not enabled")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) enrollmentStart(w http.ResponseWriter, r *http.Request) {
	var req startEnrollmentRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	signature, err := base64.RawURLEncoding.DecodeString(req.Signature)
	if err != nil || len(signature) != 64 {
		writeError(w, http.StatusUnauthorized, "invalid proof")
		return
	}
	status, err := a.store.StartEnrollment(r.Context(), req.FactoryID, req.ChallengeID, req.Nonce, req.Action, req.Protocol, req.Verifier, signature)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusUnauthorized, "invalid proof")
	case errors.Is(err, repository.ErrEnrollmentExpired):
		writeError(w, http.StatusGone, "enrollment expired")
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, "enrollment conflict")
	case errors.Is(err, repository.ErrBrokerSyncPending):
		writeError(w, http.StatusConflict, "broker synchronization pending")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid enrollment")
	default:
		expiresAt, err := time.Parse(time.RFC3339Nano, status.ExpiresAt)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "enrollment unavailable")
			return
		}
		remaining := int(time.Until(expiresAt).Seconds())
		if remaining < 1 {
			writeError(w, http.StatusGone, "enrollment expired")
			return
		}
		writeJSON(w, http.StatusCreated, struct {
			*repository.EnrollmentStatus
			ExpiresInSeconds int `json:"expires_in_seconds"`
		}{status, remaining})
	}
}

func (a *api) enrollmentPoll(w http.ResponseWriter, r *http.Request) {
	var req pollRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	status, delivery, err := a.store.PollEnrollment(r.Context(), strings.TrimSpace(req.EnrollmentID), req.Verifier)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "enrollment not found")
		return
	}
	if errors.Is(err, repository.ErrConflict) {
		writeError(w, http.StatusGone, "enrollment expired or invalid")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid poll request")
		return
	}
	w.Header().Set("Retry-After", "5")
	if delivery != nil {
		if err := a.broker.WaitForEnrollment(r.Context(), status.EnrollmentID, "pending"); err != nil {
			writeError(w, http.StatusServiceUnavailable, "broker credentials are not ready")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"state": status.State, "poll_interval_seconds": 5, "api": delivery.API, "mqtt": delivery.MQTT, "device_id": delivery.DeviceID})
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *api) enrollmentAck(w http.ResponseWriter, r *http.Request) {
	var req ackRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	status, err := a.store.AcknowledgeEnrollment(r.Context(), req.EnrollmentID, req.Verifier, req.API.Token)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusUnauthorized, "invalid acknowledgment")
	case errors.Is(err, repository.ErrEnrollmentExpired):
		writeError(w, http.StatusGone, "enrollment expired")
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, "acknowledgment conflict")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid acknowledgment")
	default:
		if err := a.broker.WaitForEnrollment(r.Context(), req.EnrollmentID, "active"); err != nil {
			writeError(w, http.StatusServiceUnavailable, "broker activation is pending")
			return
		}
		writeJSON(w, http.StatusOK, status)
	}
}

func (a *api) deviceReleaseAck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FactoryID   string `json:"factory_id"`
		ReleaseID   string `json:"release_id"`
		ChallengeID string `json:"challenge_id"`
		Nonce       string `json:"nonce"`
		Signature   string `json:"signature"`
	}
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	signature, err := base64.RawURLEncoding.DecodeString(req.Signature)
	if err != nil || len(signature) != 64 {
		writeError(w, http.StatusUnauthorized, "invalid proof")
		return
	}
	err = a.store.AcknowledgeDeviceRelease(r.Context(), req.FactoryID, req.ReleaseID, req.ChallengeID, req.Nonce, signature)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusUnauthorized, "invalid proof")
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, "release conflict")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "release unavailable")
	default:
		if err := a.broker.WaitForReleaseRevocation(r.Context(), req.ReleaseID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "broker revocation is pending")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *api) customerRelease(w http.ResponseWriter, r *http.Request) {
	user, _ := customerUser(r)
	a.requestDeviceRelease(w, r, user.ID, false)
}

func (a *api) adminRelease(w http.ResponseWriter, r *http.Request) {
	a.requestDeviceRelease(w, r, "", true)
}

func (a *api) requestDeviceRelease(w http.ResponseWriter, r *http.Request, userID string, admin bool) {
	if !strings.EqualFold(os.Getenv("DEVICE_RELEASE_ENABLED"), "true") {
		writeError(w, http.StatusServiceUnavailable, "device release is not enabled")
		return
	}
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	var id string
	var err error
	if admin {
		id, err = a.store.RequestAdminDeviceRelease(r.Context(), deviceID)
	} else {
		id, err = a.store.RequestDeviceRelease(r.Context(), userID, deviceID)
	}
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
	} else if errors.Is(err, repository.ErrConflict) {
		writeError(w, http.StatusConflict, "device requires a factory identity and active credential")
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "release unavailable")
	} else {
		writeJSON(w, http.StatusAccepted, map[string]string{"release_id": id, "state": "pending"})
	}
}

type signInRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (a *api) customerSignIn(w http.ResponseWriter, r *http.Request) {
	if !trustedCustomerOrigin(w, r) {
		return
	}
	var req signInRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	session, user, err := a.store.SignInCustomer(r.Context(), req.Email, req.Password)
	if err != nil || user == nil || user.Role != "customer" {
		writeError(w, http.StatusUnauthorized, "sign-in failed")
		return
	}
	secure := strings.EqualFold(os.Getenv("APP_ENV"), "production")
	http.SetCookie(w, &http.Cookie{Name: "customer_session", Value: session.Token, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, Expires: time.Now().Add(12 * time.Hour)})
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "csrf_token": session.CSRFToken})
}

func (a *api) customerSession(w http.ResponseWriter, r *http.Request) {
	user, csrf, err := a.store.RefreshCustomerCSRF(r.Context(), customerSessionToken(r))
	if err != nil || user == nil || user.Role != "customer" {
		writeError(w, http.StatusUnauthorized, "sign-in required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "csrf_token": csrf})
}

func (a *api) customerSignOut(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("customer_session")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if err := a.store.SignOut(r.Context(), cookie.Value); errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "sign-out unavailable")
		return
	}
	secure := strings.EqualFold(os.Getenv("APP_ENV"), "production")
	http.SetCookie(w, &http.Cookie{Name: "customer_session", Value: "", Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	w.WriteHeader(http.StatusNoContent)
}

func customerSessionToken(r *http.Request) string {
	cookie, err := r.Cookie("customer_session")
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (a *api) requireCustomer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := customerSessionToken(r)
		user, _, err := a.store.AuthenticateCustomerSession(r.Context(), token)
		if err != nil || user == nil || user.Role != "customer" {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r.WithContext(contextWithCustomer(r, user)))
	})
}

type customerKey struct{}

func contextWithCustomer(r *http.Request, user *repository.User) context.Context {
	return context.WithValue(r.Context(), customerKey{}, user)
}

func (a *api) requireCustomerMutation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !trustedCustomerOrigin(w, r) {
			return
		}
		token := customerSessionToken(r)
		csrf := r.Header.Get("X-CSRF-Token")
		user, err := a.store.ValidateCustomerMutation(r.Context(), token, csrf)
		if err != nil || user == nil || user.Role != "customer" {
			writeError(w, http.StatusForbidden, "invalid session or csrf")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), customerKey{}, user)))
	})
}

func trustedCustomerOrigin(w http.ResponseWriter, r *http.Request) bool {
	values := r.Header.Values("Origin")
	expected, err := url.Parse(os.Getenv("DASHBOARD_PUBLIC_ORIGIN"))
	if len(values) != 1 || err != nil || expected == nil || expected.Scheme == "" || expected.Host == "" ||
		expected.User != nil || expected.Path != "" || expected.RawQuery != "" || expected.Fragment != "" {
		writeError(w, http.StatusForbidden, "request origin is not allowed")
		return false
	}
	actual, err := url.Parse(values[0])
	if err != nil || actual.User != nil || actual.Path != "" || actual.RawQuery != "" || actual.Fragment != "" || actual.Opaque != "" ||
		!strings.EqualFold(actual.Scheme, expected.Scheme) || !strings.EqualFold(actual.Host, expected.Host) {
		writeError(w, http.StatusForbidden, "request origin is not allowed")
		return false
	}
	return true
}

func customerUser(r *http.Request) (*repository.User, bool) {
	user, ok := r.Context().Value(customerKey{}).(*repository.User)
	return user, ok
}

func (a *api) customerClaimStatus(w http.ResponseWriter, r *http.Request) {
	var req claimRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	status, err := a.store.LookupEnrollmentClaim(r.Context(), req.Code)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "code not found")
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusGone, "code expired or invalid")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "claim unavailable")
	default:
		writeJSON(w, http.StatusOK, status)
	}
}

func (a *api) customerClaim(w http.ResponseWriter, r *http.Request) {
	var req claimRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	user, _ := customerUser(r)
	status, err := a.store.ClaimEnrollment(r.Context(), req.Code, user.ID, req.Confirmed)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "code not found")
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, "claim conflict")
	case errors.Is(err, repository.ErrBrokerSyncPending):
		writeError(w, http.StatusConflict, "broker synchronization pending")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "claim unavailable")
	default:
		writeJSON(w, http.StatusOK, status)
	}
}

func (a *api) customerDevices(w http.ResponseWriter, r *http.Request) {
	user, _ := customerUser(r)
	devices, err := a.store.ListOwnedDevices(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "devices unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices, "poll_interval_seconds": 5})
}

func (a *api) customerFeatures(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"enrollment_enabled": a.enrollmentEnabled})
}

func (a *api) customerUpdateDevice(w http.ResponseWriter, r *http.Request) {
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
	user, _ := customerUser(r)
	device, err := a.store.UpdateOwnedDeviceName(r.Context(), user.ID, deviceID, displayName)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "device could not be updated")
		return
	}
	writeJSON(w, http.StatusOK, device)
}

func (a *api) customerSetBrightness(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	payload, ok := readActionBody(w, r)
	if !ok {
		return
	}
	normalized, err := remoteconfig.ParsePayload(payload)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(normalized, &fields) != nil || len(fields) != 1 || fields["brightness"] == nil {
		writeError(w, http.StatusBadRequest, "invalid brightness")
		return
	}
	user, _ := customerUser(r)
	if a.actions == nil {
		writeError(w, http.StatusServiceUnavailable, "device actions unavailable")
		return
	}
	if err := a.actions.PublishOwned(r.Context(), user.ID, deviceID, normalized); errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "brightness could not be queued")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) customerSetDeviceConfig(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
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
		writeError(w, http.StatusInternalServerError, "device configuration could not be validated")
		return
	}
	if _, isReset := fields["resetNvs"]; isReset {
		writeError(w, http.StatusBadRequest, "use the reset-nvs endpoint for factory reset")
		return
	}
	user, _ := customerUser(r)
	if a.actions == nil {
		writeError(w, http.StatusServiceUnavailable, "device actions unavailable")
		return
	}
	if err := a.actions.PublishOwned(r.Context(), user.ID, deviceID, normalized); errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "device configuration could not be queued")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) customerResetNVS(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	deviceID, ok := adminDeviceID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid device_id is required")
		return
	}
	user, _ := customerUser(r)
	if a.actions == nil {
		writeError(w, http.StatusServiceUnavailable, "device actions unavailable")
		return
	}
	if err := a.actions.PublishOwned(r.Context(), user.ID, deviceID, json.RawMessage(`{"resetNvs":true}`)); errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "device not found")
		return
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "reset could not be queued")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type factoryRequest struct {
	FactoryID string `json:"factory_id"`
	PublicKey string `json:"public_key"`
}

func (a *api) adminRegisterFactory(w http.ResponseWriter, r *http.Request) {
	var req factoryRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	publicKey, err := base64.RawURLEncoding.DecodeString(req.PublicKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid public key")
		return
	}
	deviceID, err := a.store.RegisterFactoryDevice(r.Context(), strings.TrimSpace(req.FactoryID), publicKey)
	switch {
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, "factory identity already exists")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid factory identity")
	default:
		writeJSON(w, http.StatusCreated, map[string]string{"factory_id": strings.TrimSpace(req.FactoryID), "device_id": deviceID})
	}
}

type invitationRequest struct {
	Email string `json:"email"`
}

func (a *api) adminCreateInvitation(w http.ResponseWriter, r *http.Request) {
	if a.invitationMailer == nil {
		writeError(w, http.StatusServiceUnavailable, "invitation email is not configured")
		return
	}
	var req invitationRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	// Administrator bearer identity is intentionally represented as a stable audit ID.
	id, secret, err := a.store.CreateInvitation(r.Context(), "admin", req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invitation could not be created")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := a.invitationMailer.SendInvitation(ctx, strings.TrimSpace(req.Email), a.invitationMailer.InvitationLink(id, secret)); err != nil {
		_ = a.store.SetInvitationDelivery(r.Context(), id, "failed")
		writeError(w, http.StatusBadGateway, "invitation email could not be sent")
		return
	}
	if err := a.store.SetInvitationDelivery(r.Context(), id, "sent"); err != nil {
		writeError(w, http.StatusBadGateway, "invitation was sent but its status could not be recorded")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invitation_id": id, "state": "pending",
		"expires_at": time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339Nano),
	})
}

func (a *api) adminListInvitations(w http.ResponseWriter, r *http.Request) {
	invitations, err := a.store.ListInvitations(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "invitations unavailable")
		return
	}
	writeJSON(w, http.StatusOK, invitations)
}

func invitationID(r *http.Request) (string, bool) {
	values := r.URL.Query()["invitation_id"]
	if len(values) != 1 || values[0] == "" || len(values[0]) > 64 {
		return "", false
	}
	return values[0], true
}

func (a *api) adminResendInvitation(w http.ResponseWriter, r *http.Request) {
	if a.invitationMailer == nil {
		writeError(w, http.StatusServiceUnavailable, "invitation email is not configured")
		return
	}
	if !requireEmptyBody(w, r) {
		return
	}
	id, ok := invitationID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid invitation_id is required")
		return
	}
	email, secret, err := a.store.ResendInvitation(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "invitation not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "invitation could not be resent")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := a.invitationMailer.SendInvitation(ctx, email, a.invitationMailer.InvitationLink(id, secret)); err != nil {
		_ = a.store.SetInvitationDelivery(r.Context(), id, "failed")
		writeError(w, http.StatusBadGateway, "invitation email could not be sent")
		return
	}
	if err := a.store.SetInvitationDelivery(r.Context(), id, "sent"); err != nil {
		writeError(w, http.StatusBadGateway, "invitation was sent but its status could not be recorded")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"invitation_id": id, "state": "pending"})
}

func (a *api) adminRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	if !requireEmptyBody(w, r) {
		return
	}
	id, ok := invitationID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid invitation_id is required")
		return
	}
	if err := a.store.RevokeInvitation(r.Context(), id); errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "active invitation not found")
		return
	} else if err != nil {
		writeError(w, http.StatusServiceUnavailable, "invitation could not be revoked")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type acceptInvitationRequest struct {
	InvitationID string `json:"invitation_id"`
	Secret       string `json:"secret"`
	Email        string `json:"email"`
	Password     string `json:"password"`
}

func (a *api) publicAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if !trustedCustomerOrigin(w, r) {
		return
	}
	var req acceptInvitationRequest
	if !decodeBoundedEnrollmentJSON(w, r, &req) {
		return
	}
	user, err := a.store.AcceptInvitation(r.Context(), req.InvitationID, req.Secret, req.Email, req.Password)
	switch {
	case errors.Is(err, repository.ErrConflict):
		writeError(w, http.StatusConflict, "invitation expired, revoked, or used")
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "invitation not found")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid invitation")
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"user": user})
	}
}
