package http

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

const maxOTAFirmwareSize = 1966080

type OTAStore struct {
	root      *os.Root
	origin    string
	perDevice bool
}

func OpenOTAStore(directory, origin, mode string) (*OTAStore, error) {
	if mode != "" && mode != "global" && mode != "per-device" {
		return nil, errors.New("OTA release mode must be global or per-device")
	}
	u, err := url.Parse(origin)
	if directory == "" || err != nil || u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" ||
		u.Fragment != "" || u.ForceQuery ||
		len(strings.TrimSuffix(origin, "/"))+len("/api/v1/ota/firmware/")+10 > 512 {
		return nil, errors.New("OTA requires a storage directory and an HTTPS origin without a path")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open OTA storage: %w", err)
	}
	return &OTAStore{root: root, origin: strings.TrimSuffix(origin, "/"), perDevice: mode == "per-device"}, nil
}

func (s *OTAStore) Close() error { return s.root.Close() }

func (s *OTAStore) deviceRoot(deviceID string) (*os.Root, error) {
	if !s.perDevice {
		return s.root.OpenRoot(".")
	}
	key := sha256.Sum256([]byte(deviceID))
	name := hex.EncodeToString(key[:])
	info, err := s.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("OTA device entry is not a directory")
	}
	return s.root.OpenRoot(name)
}

func otaVersion(value string) (uint64, error) {
	v, err := strconv.ParseUint(value, 10, 32)
	if err != nil || v == 0 || strconv.FormatUint(v, 10) != value {
		return 0, errors.New("invalid OTA version")
	}
	return v, nil
}

func openOTAImage(root *os.Root, version string) (*os.File, int64, error) {
	name := version + ".bin"
	info, err := root.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxOTAFirmwareSize {
		return nil, 0, errors.New("invalid OTA firmware file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, 0, err
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxOTAFirmwareSize {
		f.Close()
		return nil, 0, errors.New("invalid OTA firmware file")
	}
	return f, info.Size(), nil
}

func otaFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "OTA release not found")
		return
	}
	log.Printf("OTA storage error: %v", err)
	writeError(w, http.StatusInternalServerError, "OTA storage unavailable")
}

func (a *api) otaDeviceRoot(w http.ResponseWriter, r *http.Request) *os.Root {
	if a.ota == nil {
		writeError(w, http.StatusServiceUnavailable, "OTA not configured")
		return nil
	}
	deviceID, _ := r.Context().Value(deviceIDKey{}).(string)
	if deviceID == "" {
		forbidden(w, r)
		return nil
	}
	root, err := a.ota.deviceRoot(deviceID)
	if err != nil {
		otaFailure(w, err)
	}
	return root
}

func (a *api) otaManifest(w http.ResponseWriter, r *http.Request) {
	root := a.otaDeviceRoot(w, r)
	if root == nil {
		return
	}
	defer root.Close()
	info, err := root.Lstat("version.txt")
	if err != nil {
		otaFailure(w, err)
		return
	}
	if !info.Mode().IsRegular() {
		otaFailure(w, errors.New("invalid OTA version file"))
		return
	}
	f, err := root.Open("version.txt")
	if err != nil {
		otaFailure(w, err)
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, 33))
	f.Close()
	if err != nil {
		otaFailure(w, err)
		return
	}
	version, err := otaVersion(strings.TrimSpace(string(data)))
	if err != nil || len(data) > 32 {
		otaFailure(w, errors.New("invalid OTA version file"))
		return
	}
	versionText := strconv.FormatUint(version, 10)
	image, size, err := openOTAImage(root, versionText)
	if err != nil {
		otaFailure(w, err)
		return
	}
	defer image.Close()
	hash := sha256.New()
	if n, err := io.Copy(hash, io.LimitReader(image, size+1)); err != nil || n != size {
		if err == nil {
			err = errors.New("OTA firmware changed while hashing")
		}
		otaFailure(w, err)
		return
	}
	body, err := json.Marshal(struct {
		Version uint64 `json:"version"`
		URL     string `json:"url"`
		SHA256  string `json:"sha256"`
	}{version, a.ota.origin + "/api/v1/ota/firmware/" + versionText, hex.EncodeToString(hash.Sum(nil))})
	if err != nil {
		otaFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(body); err != nil {
		log.Printf("OTA manifest response failed: %v", err)
	}
}

func (a *api) otaFirmware(w http.ResponseWriter, r *http.Request) {
	version := chi.URLParam(r, "version")
	if _, err := otaVersion(version); err != nil {
		writeError(w, http.StatusBadRequest, "invalid OTA version")
		return
	}
	root := a.otaDeviceRoot(w, r)
	if root == nil {
		return
	}
	defer root.Close()
	image, size, err := openOTAImage(root, version)
	if err != nil {
		otaFailure(w, err)
		return
	}
	defer image.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.CopyN(w, image, size); err != nil {
		log.Printf("OTA firmware response failed: %v", err)
	}
}
