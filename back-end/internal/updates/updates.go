// Package updates resolves the latest published TinyCloud release through the
// public installer Worker and turns it into an update notice for the web UI.
// It never updates anything: it only reports that a newer release exists and
// the commands an operator can run.
package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	successTTL      = 5 * time.Minute
	failureTTL      = time.Minute
	requestTimeout  = 5 * time.Second
	maxResponseSize = 1 << 20
)

var versionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

// Release mirrors the JSON published by the installer Worker.
type Release struct {
	Version    string            `json:"version"`
	Tag        string            `json:"tag"`
	ReleaseURL string            `json:"release_url"`
	Installers map[string]string `json:"installers"`
	Update     map[string]string `json:"update"`
}

// Info is the update notice returned to the frontend.
type Info struct {
	Current         string     `json:"current"`
	Latest          string     `json:"latest,omitempty"`
	UpdateAvailable bool       `json:"update_available"`
	UpdateCommand   string     `json:"update_command,omitempty"`
	CLICommand      string     `json:"cli_command,omitempty"`
	ReleaseURL      string     `json:"release_url,omitempty"`
	Checked         bool       `json:"checked"`
	CheckedAt       *time.Time `json:"checked_at,omitempty"`
}

type Service struct {
	current string
	baseURL string
	client  *http.Client
	now     func() time.Time

	mu      sync.Mutex
	cached  Info
	expires time.Time
}

func New(current, installerURL string) *Service {
	return &Service{
		current: strings.TrimSpace(current),
		baseURL: strings.TrimRight(strings.TrimSpace(installerURL), "/"),
		client:  &http.Client{Timeout: requestTimeout},
		now:     time.Now,
		cached:  Info{Current: strings.TrimSpace(current)},
	}
}

// Info returns the cached update notice, refreshing it when the cache expires.
// A failed refresh keeps the last successful notice and returns the error so
// the caller can log it, but it never fails the UI.
func (s *Service) Info(ctx context.Context) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if now.Before(s.expires) {
		return s.cached, nil
	}
	info, err := s.lookup(ctx)
	if err != nil {
		s.expires = now.Add(failureTTL)
		return s.cached, err
	}
	s.cached = info
	s.expires = now.Add(successTTL)
	return info, nil
}

func (s *Service) lookup(ctx context.Context) (Info, error) {
	info := Info{Current: s.current}
	if s.baseURL == "" {
		return info, nil
	}
	requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, s.baseURL+"/releases/latest", nil)
	if err != nil {
		return info, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "TinyCloud-API")
	response, err := s.client.Do(request)
	if err != nil {
		return info, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return info, fmt.Errorf("installer returned %d", response.StatusCode)
	}
	var release Release
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponseSize)).Decode(&release); err != nil {
		return info, fmt.Errorf("decode installer release: %w", err)
	}
	latest := normalizeVersion(release.Version)
	if _, ok := parseVersion(latest); !ok {
		return info, fmt.Errorf("installer returned an invalid version %q", release.Version)
	}

	checkedAt := s.now().UTC()
	info.Latest = latest
	info.Checked = true
	info.CheckedAt = &checkedAt
	info.UpdateAvailable = isNewer(latest, s.current)
	if safeReleaseURL(release.ReleaseURL) {
		info.ReleaseURL = release.ReleaseURL
	}
	if s.baseURL != "" {
		info.UpdateCommand = "curl -fsSL " + s.baseURL + "/installer/full | bash"
		info.CLICommand = "curl -fsSL " + s.baseURL + "/installer/cli | bash"
	}
	return info, nil
}

func normalizeVersion(raw string) string {
	value := strings.TrimSpace(raw)
	return strings.TrimPrefix(value, "v")
}

type parsedVersion struct {
	major, minor, patch int
	pre                 string
}

func parseVersion(raw string) (parsedVersion, bool) {
	match := versionPattern.FindStringSubmatch(normalizeVersion(raw))
	if match == nil {
		return parsedVersion{}, false
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	return parsedVersion{major: major, minor: minor, patch: patch, pre: match[4]}, true
}

// isNewer reports whether candidate is a later release than current. A current
// version that is not semver (for example "dev" or "main") never reports an
// update.
func isNewer(candidate, current string) bool {
	next, ok := parseVersion(candidate)
	if !ok {
		return false
	}
	running, ok := parseVersion(current)
	if !ok {
		return false
	}
	switch {
	case next.major != running.major:
		return next.major > running.major
	case next.minor != running.minor:
		return next.minor > running.minor
	case next.patch != running.patch:
		return next.patch > running.patch
	}
	if next.pre == running.pre {
		return false
	}
	if running.pre == "" {
		return false
	}
	if next.pre == "" {
		return true
	}
	return next.pre > running.pre
}

func safeReleaseURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && parsed.Scheme == "https" && parsed.Host == "github.com"
}
