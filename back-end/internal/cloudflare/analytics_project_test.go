package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func writeGraphQL(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func TestZoneAnalyticsParsesDailyGroupsAndBreakdowns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Query, `clientRequestHTTPHost: "app.example.com"`) {
			t.Fatalf("query missing hostname filter: %s", body.Query)
		}
		if !strings.Contains(body.Query, "dimensions { date clientRequestHTTPHost }") {
			t.Fatalf("query did not use daily dimension: %s", body.Query)
		}
		if !strings.Contains(body.Query, "dimensions { cacheStatus }") {
			t.Fatalf("query missing cache breakdown: %s", body.Query)
		}
		writeGraphQL(t, w, map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"zones": []any{map[string]any{
						"hourly": []any{map[string]any{
							"count": 12,
							"sum":   map[string]any{"visits": 3, "edgeResponseBytes": 4096},
							"dimensions": map[string]any{
								"date":                  "2026-12-08",
								"clientRequestHTTPHost": "app.example.com",
							},
						}},
						"paths": []any{map[string]any{
							"count": 12,
							"sum":   map[string]any{"visits": 3, "edgeResponseBytes": 4096},
							"dimensions": map[string]any{
								"clientRequestPath": "/api/health",
							},
						}},
						"statuses": []any{map[string]any{
							"count": 2,
							"sum":   map[string]any{"visits": 1, "edgeResponseBytes": 128},
							"dimensions": map[string]any{
								"edgeResponseStatus": 500,
							},
						}},
						"countries": []any{map[string]any{
							"count": 12,
							"sum":   map[string]any{"visits": 3, "edgeResponseBytes": 4096},
							"dimensions": map[string]any{
								"clientCountryName": "CR",
							},
						}},
						"devices": []any{map[string]any{
							"count": 10,
							"sum":   map[string]any{"visits": 2, "edgeResponseBytes": 2048},
							"dimensions": map[string]any{
								"clientDeviceType": "desktop",
							},
						}},
						"browsers": []any{map[string]any{
							"count": 8,
							"sum":   map[string]any{"visits": 2, "edgeResponseBytes": 1024},
							"dimensions": map[string]any{
								"userAgentBrowser": "Chrome",
							},
						}},
						"operatingSystems": []any{map[string]any{
							"count": 8,
							"sum":   map[string]any{"visits": 2, "edgeResponseBytes": 1024},
							"dimensions": map[string]any{
								"userAgentOS": "Linux",
							},
						}},
						"cache": []any{map[string]any{
							"count": 9,
							"sum":   map[string]any{"visits": 2, "edgeResponseBytes": 2048},
							"dimensions": map[string]any{
								"cacheStatus": "hit",
							},
						}},
					}},
				},
			},
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	analytics, err := client.ZoneAnalytics(
		context.Background(), "test-token", "zone-1", []string{"app.example.com"},
		time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(analytics.Hourly) != 1 {
		t.Fatalf("hourly groups = %d", len(analytics.Hourly))
	}
	group := analytics.Hourly[0]
	if group.Hostname != "app.example.com" || group.Requests != 12 || group.Bytes != 4096 || group.Visits != 3 {
		t.Fatalf("unexpected group: %+v", group)
	}
	if group.Hour.Format("2006-01-02") != "2026-12-08" {
		t.Fatalf("hour = %s", group.Hour)
	}
	if len(analytics.Paths) != 1 || analytics.Paths[0].Name != "/api/health" {
		t.Fatalf("paths = %+v", analytics.Paths)
	}
	if len(analytics.Statuses) != 1 || analytics.Statuses[0].Status != 500 {
		t.Fatalf("statuses = %+v", analytics.Statuses)
	}
	if len(analytics.Countries) != 1 || analytics.Countries[0].Name != "CR" {
		t.Fatalf("countries = %+v", analytics.Countries)
	}
	if len(analytics.Devices) != 1 || analytics.Devices[0].Name != "desktop" {
		t.Fatalf("devices = %+v", analytics.Devices)
	}
	if len(analytics.Browsers) != 1 || analytics.Browsers[0].Name != "Chrome" {
		t.Fatalf("browsers = %+v", analytics.Browsers)
	}
	if len(analytics.OperatingSystems) != 1 || analytics.OperatingSystems[0].Name != "Linux" {
		t.Fatalf("operating systems = %+v", analytics.OperatingSystems)
	}
	if len(analytics.Cache) != 1 || analytics.Cache[0].Name != "hit" || analytics.Cache[0].Requests != 9 {
		t.Fatalf("cache = %+v", analytics.Cache)
	}
}

func TestZoneAnalyticsUsesHourlyDimensionForOneDay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Query, "dimensions { datetimeHour clientRequestHTTPHost }") {
			t.Fatalf("query did not use hourly dimension: %s", body.Query)
		}
		writeGraphQL(t, w, map[string]any{
			"data": map[string]any{"viewer": map[string]any{"zones": []any{}}},
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	_, err := client.ZoneAnalytics(
		context.Background(), "test-token", "zone-1", []string{"app.example.com"},
		time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestZoneRequestsParsesEntriesAndFilters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`clientRequestHTTPMethodName: "GET"`,
			"edgeResponseStatus_geq: 400",
			"edgeResponseStatus_lt: 500",
			`clientRequestPath_like: "%/api/%"`,
			"originResponseDurationMs",
			"$limit: Int!",
		} {
			if !strings.Contains(body.Query, want) {
				t.Fatalf("query missing %q: %s", want, body.Query)
			}
		}
		writeGraphQL(t, w, map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"zones": []any{map[string]any{
						"requests": []any{map[string]any{
							"datetime":                    "2026-12-08T10:00:00Z",
							"clientRequestHTTPHost":       "app.example.com",
							"clientRequestHTTPMethodName": "GET",
							"clientRequestPath":           "/api/users",
							"clientRequestQuery":          "page=2",
							"edgeResponseStatus":          404,
							"clientIP":                    "203.0.113.10",
							"clientCountryName":           "CR",
							"userAgent":                   "Mozilla/5.0",
							"userAgentBrowser":            "Firefox",
							"userAgentOS":                 "Linux",
							"clientDeviceType":            "desktop",
							"cacheStatus":                 "dynamic",
							"originResponseDurationMs":    42,
						}},
					}},
				},
			},
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	entries, err := client.ZoneRequests(
		context.Background(), "test-token", "zone-1", []string{"app.example.com"},
		time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		RequestFilter{
			Method: "GET",
			Status: "4xx",
			Path:   "/api/",
			Limit:  100,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	entry := entries[0]
	if entry.Host != "app.example.com" || entry.Method != "GET" || entry.Status != 404 {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	if entry.Path != "/api/users" || entry.Query != "page=2" || entry.DurationMS != 42 {
		t.Fatalf("unexpected request details: %+v", entry)
	}
	if entry.IP != "203.0.113.10" || entry.Country != "CR" || entry.Browser != "Firefox" {
		t.Fatalf("unexpected client data: %+v", entry)
	}
}

func TestZoneRequestsRetriesWithoutOptionalFields(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			if !strings.Contains(body.Query, "originResponseDurationMs") {
				t.Fatalf("first query should include optional fields")
			}
			writeGraphQL(t, w, map[string]any{
				"errors": []any{map[string]any{"message": "unknown field originResponseDurationMs"}},
			})
			return
		}
		if strings.Contains(body.Query, "originResponseDurationMs") || strings.Contains(body.Query, "edgeResponseBytes") {
			t.Fatalf("second query should omit optional fields: %s", body.Query)
		}
		writeGraphQL(t, w, map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"zones": []any{map[string]any{
						"requests": []any{map[string]any{
							"datetime":                    "2026-12-08T10:00:00Z",
							"clientRequestHTTPHost":       "app.example.com",
							"clientRequestHTTPMethodName": "GET",
							"clientRequestPath":           "/",
							"edgeResponseStatus":          200,
							"clientIP":                    "203.0.113.10",
						}},
					}},
				},
			},
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	entries, err := client.ZoneRequests(
		context.Background(), "test-token", "zone-1", []string{"app.example.com"},
		time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		RequestFilter{Limit: 10},
	)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if len(entries) != 1 || entries[0].Status != 200 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestZoneRequestsRetriesOnGraphQLValidationStatus(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errors": []any{map[string]any{"message": "unknown field originResponseDurationMs"}},
			})
			return
		}
		if strings.Contains(body.Query, "originResponseDurationMs") {
			t.Fatalf("retry should omit the optional field: %s", body.Query)
		}
		writeGraphQL(t, w, map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"zones": []any{map[string]any{
						"requests": []any{map[string]any{
							"datetime":                    "2026-12-08T10:00:00Z",
							"clientRequestHTTPHost":       "app.example.com",
							"clientRequestHTTPMethodName": "GET",
							"clientRequestPath":           "/",
							"edgeResponseStatus":          200,
						}},
					}},
				},
			},
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	entries, err := client.ZoneRequests(
		context.Background(), "test-token", "zone-1", []string{"app.example.com"},
		time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		RequestFilter{Limit: 10},
	)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if len(entries) != 1 || entries[0].Status != 200 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestZoneRequestsDoesNotRetryUnauthorized(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"errors": []any{map[string]any{"message": "not authorized for this zone"}},
		})
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	_, err := client.ZoneRequests(
		context.Background(), "test-token", "zone-1", []string{"app.example.com"},
		time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		RequestFilter{Limit: 10},
	)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !IsAnalyticsUnauthorized(err) {
		t.Fatalf("error = %v, want unauthorized", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}
