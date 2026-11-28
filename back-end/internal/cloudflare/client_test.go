package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestZoneByName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("name"); got != "example.com" {
			t.Fatalf("name = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Fatalf("authorization = %q", got)
		}
		writeEnvelope(t, w, []Zone{{
			ID:     "zone-1",
			Name:   "example.com",
			Status: "active",
			Account: struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}{ID: "account-1", Name: "Example"},
		}})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	zone, err := client.ZoneByName(context.Background(), "test-token", "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if zone.ID != "zone-1" || zone.Account.ID != "account-1" {
		t.Fatalf("unexpected zone: %+v", zone)
	}
}

func TestEnsureTunnelCreatesMissingTunnel(t *testing.T) {
	var created bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/accounts/account-1/cfd_tunnel":
			writeEnvelope(t, w, []Tunnel{})
		case r.Method == http.MethodPost && r.URL.Path == "/accounts/account-1/cfd_tunnel":
			created = true
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["name"] != "tinycloud" || body["config_src"] != "cloudflare" {
				t.Fatalf("unexpected create body: %+v", body)
			}
			writeEnvelope(t, w, Tunnel{ID: "tunnel-1", Name: "tinycloud"})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	tunnel, err := client.EnsureTunnel(context.Background(), "test-token", "account-1", "tinycloud")
	if err != nil {
		t.Fatal(err)
	}
	if !created || tunnel.ID != "tunnel-1" {
		t.Fatalf("created=%v tunnel=%+v", created, tunnel)
	}
}

func TestPutIngressAddsCatchAll(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/accounts/account-1/cfd_tunnel/tunnel-1/configurations" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Config struct {
				Ingress []IngressRule `json:"ingress"`
			} `json:"config"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body.Config.Ingress) != 2 {
			t.Fatalf("ingress = %+v", body.Config.Ingress)
		}
		if body.Config.Ingress[0].Hostname != "cloud.example.com" {
			t.Fatalf("first rule = %+v", body.Config.Ingress[0])
		}
		if body.Config.Ingress[1].Service != "http_status:404" {
			t.Fatalf("last rule = %+v", body.Config.Ingress[1])
		}
		writeEnvelope(t, w, map[string]any{})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	err := client.PutIngress(context.Background(), "test-token", "account-1", "tunnel-1", []IngressRule{
		{Hostname: "cloud.example.com", Service: "http://web:3000"},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestZoneUsageParsesGroupsAndFiltersHostnames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Query, `clientRequestHTTPHost: "cloud.example.com"`) {
			t.Fatalf("query missing hostname filter: %s", body.Query)
		}
		response := graphQLResponse{}
		response.Data.Viewer.Zones = append(response.Data.Viewer.Zones, struct {
			Groups []struct {
				Count int64 `json:"count"`
				Sum   struct {
					Visits            int64 `json:"visits"`
					EdgeResponseBytes int64 `json:"edgeResponseBytes"`
				} `json:"sum"`
				Dimensions struct {
					DatetimeHour          string `json:"datetimeHour"`
					ClientRequestHTTPHost string `json:"clientRequestHTTPHost"`
				} `json:"dimensions"`
			} `json:"groups"`
		}{})
		response.Data.Viewer.Zones[0].Groups = append(response.Data.Viewer.Zones[0].Groups, struct {
			Count int64 `json:"count"`
			Sum   struct {
				Visits            int64 `json:"visits"`
				EdgeResponseBytes int64 `json:"edgeResponseBytes"`
			} `json:"sum"`
			Dimensions struct {
				DatetimeHour          string `json:"datetimeHour"`
				ClientRequestHTTPHost string `json:"clientRequestHTTPHost"`
			} `json:"dimensions"`
		}{
			Count: 12,
			Sum: struct {
				Visits            int64 `json:"visits"`
				EdgeResponseBytes int64 `json:"edgeResponseBytes"`
			}{Visits: 3, EdgeResponseBytes: 4096},
			Dimensions: struct {
				DatetimeHour          string `json:"datetimeHour"`
				ClientRequestHTTPHost string `json:"clientRequestHTTPHost"`
			}{DatetimeHour: "2026-11-27T10:00:00Z", ClientRequestHTTPHost: "cloud.example.com"},
		})
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	groups, err := client.ZoneUsage(
		context.Background(), "test-token", "zone-1", []string{"cloud.example.com"},
		time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Requests != 12 || groups[0].Bytes != 4096 || groups[0].Visits != 3 {
		t.Fatalf("unexpected groups: %+v", groups)
	}
}

func TestUnauthorizedMapsToSentinel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeEnvelope(t, w, nil)
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	_, err := client.ZoneByName(context.Background(), "bad-token", "example.com")
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestCloudflareAuthCodesMapToUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"errors":  []apiMessage{{Code: 6003, Message: "Invalid request headers"}},
			"result":  nil,
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	_, err := client.ZoneByName(context.Background(), "bad-token", "example.com")
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func writeEnvelope(t *testing.T, w http.ResponseWriter, result any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"errors":  []any{},
		"result":  result,
	})
}
