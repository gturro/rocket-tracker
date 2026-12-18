package http

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

type deviceIDKey struct{}

func (a *api) authenticateDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) != 1 || len(values[0]) > 128 {
			unauthorized(w)
			return
		}
		parts := strings.Fields(values[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			unauthorized(w)
			return
		}
		deviceID, err := a.store.AuthenticateDeviceToken(r.Context(), parts[1])
		if errors.Is(err, repository.ErrNotFound) {
			unauthorized(w)
			return
		}
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "authentication unavailable")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceIDKey{}, deviceID)))
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="devices"`)
	writeError(w, http.StatusUnauthorized, "unauthorized")
}

func forbidden(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusForbidden, "forbidden")
}
