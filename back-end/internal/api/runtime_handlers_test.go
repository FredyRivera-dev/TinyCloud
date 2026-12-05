package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"tinycloud/backend/internal/deployments"
)

func TestRuntimeErrorsMapToConflict(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{deployments.ErrProjectPaused, http.StatusConflict, "project_paused"},
		{deployments.ErrAlreadyPaused, http.StatusConflict, "conflict"},
		{deployments.ErrNotPaused, http.StatusConflict, "conflict"},
		{deployments.ErrCommandInProgress, http.StatusConflict, "conflict"},
		{deployments.ErrDeploymentRunning, http.StatusConflict, "conflict"},
		{deployments.ErrProjectNotFound, http.StatusNotFound, "not_found"},
		{errors.New("boom"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		s.writeDeploymentError(rec, tc.err)
		if rec.Code != tc.status {
			t.Fatalf("%v: status %d, want %d", tc.err, rec.Code, tc.status)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%v: invalid body: %v", tc.err, err)
		}
		if body["error"] != tc.code {
			t.Fatalf("%v: code %q, want %q", tc.err, body["error"], tc.code)
		}
	}
}
