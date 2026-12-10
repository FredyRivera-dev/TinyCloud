package api

import (
	"net/http/httptest"
	"testing"
)

func TestLogCursorPrefersQueryOverLastEventID(t *testing.T) {
	r := httptest.NewRequest("GET", "/logs?after=7", nil)
	r.Header.Set("Last-Event-ID", "5")
	if got := logCursor(r); got != 7 {
		t.Fatalf("cursor = %d, want 7", got)
	}

	r = httptest.NewRequest("GET", "/logs", nil)
	r.Header.Set("Last-Event-ID", "5")
	if got := logCursor(r); got != 5 {
		t.Fatalf("cursor from header = %d, want 5", got)
	}

	r = httptest.NewRequest("GET", "/logs?after=not-a-number", nil)
	if got := logCursor(r); got != 0 {
		t.Fatalf("invalid cursor = %d, want 0", got)
	}
}

func TestLogLimitIsBounded(t *testing.T) {
	cases := map[string]int{
		"":       200,
		"0":      200,
		"10":     10,
		"500":    500,
		"100000": 200,
	}
	for query, want := range cases {
		r := httptest.NewRequest("GET", "/logs?limit="+query, nil)
		if got := logLimit(r); got != want {
			t.Fatalf("limit %q = %d, want %d", query, got, want)
		}
	}
}
