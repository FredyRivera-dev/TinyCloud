package updates

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func releaseServer(t *testing.T, version string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		if hits != nil {
			hits.Add(1)
		}
		if version == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(Release{
			Version:    version,
			Tag:        "v" + version,
			ReleaseURL: "https://github.com/FredyRivera-dev/tinycloud/releases/tag/v" + version,
			Update:     map[string]string{"full": "ignored"},
		})
	}))
}

func TestInfoReportsNewerRelease(t *testing.T) {
	server := releaseServer(t, "1.3.0", nil)
	defer server.Close()

	info, err := New("1.2.3", server.URL).Info(context.Background())
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !info.UpdateAvailable || info.Latest != "1.3.0" || info.Current != "1.2.3" {
		t.Fatalf("unexpected info: %+v", info)
	}
	want := "curl -fsSL " + server.URL + "/installer/full | bash"
	if info.UpdateCommand != want {
		t.Fatalf("update command = %q, want %q", info.UpdateCommand, want)
	}
	if info.ReleaseURL == "" || !info.Checked || info.CheckedAt == nil {
		t.Fatalf("missing release metadata: %+v", info)
	}
}

func TestInfoIgnoresSameOrOlderRelease(t *testing.T) {
	for _, latest := range []string{"1.2.3", "1.2.2", "1.1.9"} {
		server := releaseServer(t, latest, nil)
		info, err := New("1.2.3", server.URL).Info(context.Background())
		server.Close()
		if err != nil {
			t.Fatalf("latest %s: %v", latest, err)
		}
		if info.UpdateAvailable {
			t.Fatalf("latest %s must not be newer than 1.2.3", latest)
		}
	}
}

func TestInfoNeverUpdatesFromNonSemverCurrent(t *testing.T) {
	server := releaseServer(t, "1.3.0", nil)
	defer server.Close()

	for _, current := range []string{"dev", "main", ""} {
		info, err := New(current, server.URL).Info(context.Background())
		if err != nil {
			t.Fatalf("current %q: %v", current, err)
		}
		if info.UpdateAvailable {
			t.Fatalf("current %q must not report an update", current)
		}
	}
}

func TestInfoHandlesPrereleases(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"1.2.3-rc.1", "1.2.3", true},
		{"1.2.3", "1.2.3-rc.2", false},
		{"1.2.3-rc.1", "1.2.3-rc.2", true},
		{"1.2.3-rc.2", "1.2.3-rc.1", false},
	}
	for _, tc := range cases {
		if got := isNewer(tc.latest, tc.current); got != tc.want {
			t.Fatalf("isNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestInfoRejectsInvalidRelease(t *testing.T) {
	server := releaseServer(t, "not-a-version", nil)
	defer server.Close()

	info, err := New("1.2.3", server.URL).Info(context.Background())
	if err == nil {
		t.Fatal("expected an error for an invalid release version")
	}
	if info.Checked || info.UpdateAvailable {
		t.Fatalf("invalid release must not be trusted: %+v", info)
	}
}

func TestInfoSurvivesInstallerFailure(t *testing.T) {
	server := releaseServer(t, "", nil)
	defer server.Close()

	info, err := New("1.2.3", server.URL).Info(context.Background())
	if err == nil {
		t.Fatal("expected an error for a 503")
	}
	if info.Checked || info.UpdateAvailable || info.Current != "1.2.3" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestInfoCachesSuccessfulLookup(t *testing.T) {
	var hits atomic.Int32
	server := releaseServer(t, "1.3.0", &hits)
	defer server.Close()

	service := New("1.2.3", server.URL)
	now := time.Now()
	service.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if _, err := service.Info(context.Background()); err != nil {
			t.Fatalf("info %d: %v", i, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("installer hits = %d, want 1 while cached", hits.Load())
	}

	now = now.Add(successTTL + time.Minute)
	if _, err := service.Info(context.Background()); err != nil {
		t.Fatalf("info after expiry: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("installer hits = %d, want 2 after the cache expired", hits.Load())
	}
}

func TestInfoKeepsLastNoticeAfterFailure(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(Release{Version: "1.3.0"})
	}))
	defer server.Close()

	service := New("1.2.3", server.URL)
	now := time.Now()
	service.now = func() time.Time { return now }
	if info, err := service.Info(context.Background()); err != nil || !info.UpdateAvailable {
		t.Fatalf("first lookup: %+v %v", info, err)
	}

	fail.Store(true)
	now = now.Add(successTTL + time.Minute)
	info, err := service.Info(context.Background())
	if err == nil {
		t.Fatal("expected the refresh error")
	}
	if !info.UpdateAvailable || info.Latest != "1.3.0" {
		t.Fatalf("last notice must survive a failed refresh: %+v", info)
	}
}

func TestInfoDropsUnsafeReleaseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Release{Version: "1.3.0", ReleaseURL: "javascript:alert(1)"})
	}))
	defer server.Close()

	info, err := New("1.2.3", server.URL).Info(context.Background())
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if info.ReleaseURL != "" {
		t.Fatalf("unsafe release URL kept: %q", info.ReleaseURL)
	}
}

func TestInfoWithoutInstallerURLDoesNotFetch(t *testing.T) {
	info, err := New("1.2.3", "").Info(context.Background())
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if info.UpdateAvailable || info.UpdateCommand != "" || info.Checked {
		t.Fatalf("unexpected info: %+v", info)
	}
}
