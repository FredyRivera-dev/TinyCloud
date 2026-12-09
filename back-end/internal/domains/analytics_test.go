package domains

import (
	"testing"
	"time"
)

func TestAnalyticsBucketsForOneDay(t *testing.T) {
	now := time.Date(2026, 12, 9, 14, 37, 0, 0, time.UTC)
	points := analyticsBuckets(now, 1)
	if len(points) != 24 {
		t.Fatalf("points = %d, want 24", len(points))
	}
	if got := points[0].Time; !got.Equal(time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("first point = %s", got)
	}
	if got := points[23].Time; !got.Equal(time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("last point = %s", got)
	}
	for i := 1; i < len(points); i++ {
		if points[i].Time.Sub(points[i-1].Time) != time.Hour {
			t.Fatalf("bucket %d is not one hour after the previous one", i)
		}
	}
}

func TestAnalyticsBucketsForSevenDays(t *testing.T) {
	now := time.Date(2026, 12, 9, 14, 37, 0, 0, time.UTC)
	points := analyticsBuckets(now, 7)
	if len(points) != 7 {
		t.Fatalf("points = %d, want 7", len(points))
	}
	if got := points[0].Time; !got.Equal(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("first point = %s", got)
	}
	if got := points[6].Time; !got.Equal(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("last point = %s", got)
	}
}

func TestAnalyticsSeriesKey(t *testing.T) {
	hour := time.Date(2026, 12, 9, 14, 37, 0, 0, time.UTC)
	if got := analyticsSeriesKey(hour, 1); got != "2026-12-09T14:00:00Z" {
		t.Fatalf("hour key = %q", got)
	}
	day := time.Date(2026, 12, 9, 14, 37, 0, 0, time.UTC)
	if got := analyticsSeriesKey(day, 7); got != "2026-12-09" {
		t.Fatalf("day key = %q", got)
	}
}

func TestValidStatusFilter(t *testing.T) {
	valid := []string{"2xx", "4xx", "5xx", "200", "404", "599"}
	for _, status := range valid {
		if !validStatusFilter(status) {
			t.Fatalf("validStatusFilter(%q) = false", status)
		}
	}
	invalid := []string{"", "0xx", "6xx", "xx", "42", "2000", "abc", "4XX"}
	for _, status := range invalid {
		if validStatusFilter(status) {
			t.Fatalf("validStatusFilter(%q) = true", status)
		}
	}
}

func TestValidHTTPMethod(t *testing.T) {
	for _, method := range []string{"GET", "POST", "PATCH", "DELETE", "OPTIONS"} {
		if !validHTTPMethod(method) {
			t.Fatalf("validHTTPMethod(%q) = false", method)
		}
	}
	for _, method := range []string{"", "get", "BREW", "GET "} {
		if validHTTPMethod(method) {
			t.Fatalf("validHTTPMethod(%q) = true", method)
		}
	}
}

func TestRequestsCacheKeyIncludesFilters(t *testing.T) {
	base := ProjectRequestParams{
		Days:  1,
		Limit: 100,
		Host:  "app.example.com",
		Path:  "/api",
	}
	other := base
	other.Status = "5xx"
	if requestsCacheKey("project-1", base) == requestsCacheKey("project-1", other) {
		t.Fatal("cache key should change when the status filter changes")
	}
	if requestsCacheKey("project-1", base) == requestsCacheKey("project-2", base) {
		t.Fatal("cache key should change when the project changes")
	}
	if requestsCacheKey("project-1", base) != requestsCacheKey("project-1", base) {
		t.Fatal("cache key should be deterministic")
	}
}
