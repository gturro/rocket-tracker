package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

const maxResponseSize = 8 << 20

type client struct {
	http      *http.Client
	base      *url.URL
	cookie    string
	token     string
	userAgent string
	launches  string
	events    string
}

func newClient(p repository.Provider, cookie, token, userAgent string) (*client, error) {
	domain := strings.TrimSpace(p.Domain)
	if !strings.Contains(domain, "://") {
		domain = "https://" + domain
	}
	base, err := url.Parse(domain)
	if err != nil || base.Hostname() == "" || base.User != nil ||
		(base.Scheme != "https" && base.Scheme != "http") {
		return nil, errors.New("invalid provider domain")
	}
	if base.Scheme == "http" {
		ip := net.ParseIP(base.Hostname())
		if base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, errors.New("provider domain must use HTTPS")
		}
	}
	if userAgent == "" {
		userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"
	}
	c := &client{
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				ResponseHeaderTimeout: 30 * time.Second,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		base: base, cookie: cookie, token: token, userAgent: userAgent, launches: p.LaunchesURL, events: p.EventsURL,
	}
	if _, err := c.endpoint(p.LaunchesURL); err != nil {
		return nil, fmt.Errorf("launches URL: %w", err)
	}
	if p.EventsURL != "" {
		if _, err := c.endpoint(p.EventsURL); err != nil {
			return nil, fmt.Errorf("events URL: %w", err)
		}
	}
	return c, nil
}

func (c *client) endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || raw == "" {
		return nil, errors.New("invalid or empty URL")
	}
	u = c.base.ResolveReference(u)
	if u.User != nil || u.Host != c.base.Host || u.Scheme != c.base.Scheme {
		return nil, errors.New("URL must have the provider origin")
	}
	return u, nil
}

func (c *client) request(ctx context.Context, endpoint, accept string) (*http.Response, error) {
	u, err := c.endpoint(endpoint)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Referer", c.base.ResolveReference(&url.URL{Path: "/launch-schedule"}).String())
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	if c.token != "" {
		req.Header.Set("X-Or-Token", c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// Avoid logging request URLs or credentials from transport errors.
		return nil, fmt.Errorf("provider request failed: %T", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

type providerLaunch struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Vehicle     string  `json:"vehicle"`
	Mission     string  `json:"mission"`
	StatusID    int     `json:"status_id"`
	Location    string  `json:"location"`
	Net         *string `json:"net"`
	WindowStart *string `json:"window_start"`
	WindowEnd   *string `json:"window_end"`
}

func (c *client) fetch(ctx context.Context) ([]repository.ProviderLaunch, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.request(ctx, c.launches, "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read provider response: %w", err)
	}
	if len(body) > maxResponseSize {
		return nil, errors.New("provider response exceeds size limit")
	}
	var envelope struct {
		Results json.RawMessage `json:"results"`
		Count   *int            `json:"count"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode provider response: %w", err)
	}
	if len(envelope.Results) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Results), []byte("null")) {
		return nil, errors.New("provider response has no results array")
	}
	var incoming []providerLaunch
	if err := json.Unmarshal(envelope.Results, &incoming); err != nil {
		return nil, fmt.Errorf("decode launches: %w", err)
	}
	if envelope.Count != nil && *envelope.Count != len(incoming) {
		return nil, fmt.Errorf("incomplete provider response: count=%d, results=%d", *envelope.Count, len(incoming))
	}
	launches := make([]repository.ProviderLaunch, 0, len(incoming))
	seen := make(map[string]bool, len(incoming))
	for _, l := range incoming {
		if strings.TrimSpace(l.ID) == "" || strings.TrimSpace(l.Name) == "" || strings.TrimSpace(l.Vehicle) == "" || seen[l.ID] {
			return nil, errors.New("provider response has missing or duplicate launch identity")
		}
		seen[l.ID] = true
		status, ok := map[int]string{1: "GO", 2: "SCHEDULED", 3: "SUCCEED", 4: "FAILURE", 8: "TBC", 0: "UNKNOWN"}[l.StatusID]
		if !ok {
			status = "UNKNOWN"
		}
		for _, value := range []*string{l.Net, l.WindowStart, l.WindowEnd} {
			if value != nil && *value != "" {
				t, err := time.Parse(time.RFC3339Nano, *value)
				if err != nil {
					return nil, fmt.Errorf("invalid timestamp for launch %s", l.ID)
				}
				*value = t.UTC().Format(time.RFC3339Nano)
			} else if value != nil {
				*value = ""
			}
		}
		launches = append(launches, repository.ProviderLaunch{
			ID: l.ID, Name: l.Name, Mission: l.Mission, Vehicle: l.Vehicle, Status: status,
			Location: shortLocation(l.Location), Net: nonempty(l.Net),
			WindowStart: nonempty(l.WindowStart), WindowEnd: nonempty(l.WindowEnd),
		})
	}
	return launches, nil
}

func nonempty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

func shortLocation(location string) string {
	location = strings.TrimSpace(location)
	if location == "" || strings.HasPrefix(strings.ToLower(location), "unknown") {
		return "Unknown"
	}
	parts := strings.Split(location, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	for utf8.RuneCountInString(strings.Join(parts, ", ")) > 21 {
		if len(parts) > 1 {
			parts = parts[1:]
			continue
		}
		result := []rune(parts[0])
		parts[0] = string(result[:21])
	}
	return strings.Join(parts, ", ")
}
