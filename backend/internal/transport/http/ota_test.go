package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gturro/rocket-tracker/backend/internal/database"
	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

func TestOTAEndpoints(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	tokens := make(map[string]string)
	credentialIDs := make(map[string]int64)
	for _, id := range []string{"device-a", "device-b", "missing"} {
		if err := store.RegisterDevice(ctx, id); err != nil {
			t.Fatal(err)
		}
		credentialIDs[id], tokens[id], err = store.IssueDeviceToken(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	deviceDir := func(id string) string {
		sum := sha256.Sum256([]byte(id))
		return filepath.Join(dir, hex.EncodeToString(sum[:]))
	}
	for _, id := range []string{"device-a", "device-b"} {
		path := deviceDir(id)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string]string{
			"version.txt": "2\n", "2.bin": "firmware-" + id, "1.bin": "older-" + id,
		} {
			if err := os.WriteFile(filepath.Join(path, name), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ota, err := OpenOTAStore(dir, "https://updates.example.com", "per-device")
	if err != nil {
		t.Fatal(err)
	}
	defer ota.Close()
	handler := NewRouterWithOTA(db, ota)
	disabledReq := httptest.NewRequest(http.MethodGet, "/api/v1/ota/manifest", nil)
	disabledReq.Header.Set("Authorization", "Bearer "+tokens["device-a"])
	disabledResponse := httptest.NewRecorder()
	NewRouter(db).ServeHTTP(disabledResponse, disabledReq)
	if disabledResponse.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled OTA: %d", disabledResponse.Code)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	for _, path := range []string{"/api/v1/ota/manifest", "/api/v1/ota/firmware/2"} {
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tokens["device-a"])
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 || len(resp.TransferEncoding) != 0 {
			t.Fatalf("%s: status=%d length=%d encoding=%v", path, resp.StatusCode, resp.ContentLength, resp.TransferEncoding)
		}
	}
	request := func(path, token string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "untrusted.example"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		path, token string
		want        int
	}{
		{"/api/v1/ota/manifest", "", http.StatusUnauthorized},
		{"/api/v1/ota/manifest", "invalid", http.StatusUnauthorized},
		{"/api/v1/ota/manifest", tokens["missing"], http.StatusNotFound},
		{"/api/v1/ota/firmware/0", tokens["device-a"], http.StatusBadRequest},
		{"/api/v1/ota/firmware/02", tokens["device-a"], http.StatusBadRequest},
		{"/api/v1/ota/firmware/4294967296", tokens["device-a"], http.StatusBadRequest},
		{"/api/v1/ota/firmware/3", tokens["device-a"], http.StatusNotFound},
	} {
		if w := request(tc.path, tc.token); w.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.path, w.Code, tc.want)
		}
	}
	for _, id := range []string{"device-a", "device-b"} {
		w := request("/api/v1/ota/manifest", tokens[id])
		var manifest struct {
			Version uint32 `json:"version"`
			URL     string `json:"url"`
			SHA256  string `json:"sha256"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &manifest) != nil {
			t.Fatalf("manifest: %d %s", w.Code, w.Body)
		}
		sum := sha256.Sum256([]byte("firmware-" + id))
		if manifest.Version != 2 || manifest.URL != "https://updates.example.com/api/v1/ota/firmware/2" ||
			manifest.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("unexpected manifest: %+v", manifest)
		}
		if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("incorrect manifest headers: %v", w.Header())
		}
		image := request("/api/v1/ota/firmware/2", tokens[id])
		if image.Code != http.StatusOK || image.Body.String() != "firmware-"+id ||
			image.Header().Get("Content-Length") != strconv.Itoa(image.Body.Len()) {
			t.Fatalf("firmware for %s: %d %s", id, image.Code, image.Body)
		}
		if old := request("/api/v1/ota/firmware/1", tokens[id]); old.Body.String() != "older-"+id {
			t.Fatalf("previous version for %s: %d %s", id, old.Code, old.Body)
		}
	}
	if err := os.Symlink(filepath.Join(deviceDir("device-b"), "2.bin"), filepath.Join(deviceDir("device-a"), "3.bin")); err != nil {
		t.Fatal(err)
	}
	if w := request("/api/v1/ota/firmware/3", tokens["device-a"]); w.Code == http.StatusOK {
		t.Fatal("served symlink to another device")
	}
	if err := os.WriteFile(filepath.Join(deviceDir("device-a"), "version.txt"), []byte("3"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request("/api/v1/ota/manifest", tokens["device-a"]); w.Code == http.StatusOK {
		t.Fatal("manifest accepted a symlinked image")
	}
	if err := os.WriteFile(filepath.Join(deviceDir("device-b"), "version.txt"), []byte(strings.Repeat("1", 33)), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request("/api/v1/ota/manifest", tokens["device-b"]); w.Code != http.StatusInternalServerError {
		t.Fatalf("oversized version file: %d", w.Code)
	}
	if err := store.RevokeDeviceCredential(ctx, "device-a", credentialIDs["device-a"]); err != nil {
		t.Fatal(err)
	}
	if w := request("/api/v1/ota/firmware/2", tokens["device-a"]); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked credential: %d", w.Code)
	}
}

func TestOTAGlobalRelease(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.New(db)
	var tokens []string
	for _, id := range []string{"device-a", "device-b"} {
		if err := store.RegisterDevice(ctx, id); err != nil {
			t.Fatal(err)
		}
		_, token, err := store.IssueDeviceToken(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, token)
	}
	dir := t.TempDir()
	for name, content := range map[string]string{"version.txt": "2\n", "2.bin": "shared firmware"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"", "global"} {
		t.Run("mode="+mode, func(t *testing.T) {
			ota, err := OpenOTAStore(dir, "https://updates.example.com", mode)
			if err != nil {
				t.Fatal(err)
			}
			defer ota.Close()
			handler := NewRouterWithOTA(db, ota)
			unauthenticated := httptest.NewRecorder()
			handler.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v1/ota/manifest", nil))
			if unauthenticated.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated manifest: %d", unauthenticated.Code)
			}
			for _, token := range tokens {
				request := func(path string) *httptest.ResponseRecorder {
					r := httptest.NewRequest(http.MethodGet, path, nil)
					r.Header.Set("Authorization", "Bearer "+token)
					w := httptest.NewRecorder()
					handler.ServeHTTP(w, r)
					return w
				}
				w := request("/api/v1/ota/manifest")
				var manifest struct {
					Version uint32 `json:"version"`
					URL     string `json:"url"`
					SHA256  string `json:"sha256"`
				}
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &manifest) != nil {
					t.Fatalf("manifest: %d %s", w.Code, w.Body)
				}
				sum := sha256.Sum256([]byte("shared firmware"))
				if manifest.Version != 2 || manifest.URL != "https://updates.example.com/api/v1/ota/firmware/2" ||
					manifest.SHA256 != hex.EncodeToString(sum[:]) {
					t.Fatalf("unexpected manifest: %+v", manifest)
				}
				image := request("/api/v1/ota/firmware/2")
				if image.Code != http.StatusOK || image.Body.String() != "shared firmware" {
					t.Fatalf("firmware: %d %s", image.Code, image.Body)
				}
				if missing := request("/api/v1/ota/firmware/3"); missing.Code != http.StatusNotFound {
					t.Fatalf("missing firmware: %d", missing.Code)
				}
			}
		})
	}
}

func TestOTAConfiguration(t *testing.T) {
	dir := t.TempDir()
	for _, origin := range []string{"", "http://example.com", "https://example.com/path",
		"https://user@example.com", "https://example.com?x=1", "https://example.com#fragment"} {
		t.Run(fmt.Sprintf("%q", origin), func(t *testing.T) {
			if ota, err := OpenOTAStore(dir, origin, "global"); err == nil {
				ota.Close()
				t.Fatal("invalid origin accepted")
			}
		})
	}
	if ota, err := OpenOTAStore("", "https://example.com", "global"); err == nil {
		ota.Close()
		t.Fatal("empty directory accepted")
	}
	if ota, err := OpenOTAStore(dir, "https://example.com", "invalid"); err == nil {
		ota.Close()
		t.Fatal("invalid release mode accepted")
	}
}
