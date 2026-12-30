package api

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/hoststats"
	"tinycloud/backend/internal/metrics"
)

func (s *Server) handleStatsOverview(w http.ResponseWriter, r *http.Request) {
	var (
		sample       hoststats.Sample
		counts       hoststats.Counts
		infra        []deployments.ContainerRow
		infraVolumes deployments.InfraVolumeUsage
		projects     []deployments.ProjectUsage
		online       bool
		sampleErr    error
		countsErr    error
		infraErr     error
		volumeErr    error
		projectsErr  error
		onlineErr    error
		wg           sync.WaitGroup
	)

	// Independent queries: run them concurrently so the dashboard latency is
	// the slowest query, not the sum of all of them.
	wg.Add(6)
	go func() {
		defer wg.Done()
		sample, sampleErr = s.stats.Latest(r.Context())
	}()
	go func() {
		defer wg.Done()
		counts, countsErr = s.stats.Counts(r.Context())
	}()
	go func() {
		defer wg.Done()
		infra, infraErr = s.deployments.LatestInfraContainers(r.Context())
	}()
	go func() {
		defer wg.Done()
		infraVolumes, volumeErr = s.deployments.InfraVolumeUsage(r.Context())
	}()
	go func() {
		defer wg.Done()
		projects, projectsErr = s.deployments.LatestProjectUsage(r.Context())
	}()
	go func() {
		defer wg.Done()
		online, onlineErr = s.deployments.DeployerOnline(r.Context(), deployerOnlineWindow)
	}()
	wg.Wait()

	if sampleErr != nil {
		if errors.Is(sampleErr, hoststats.ErrNoData) {
			writeError(w, http.StatusServiceUnavailable, "no_data", "No host samples yet")
			return
		}
		s.logger.Error("load latest host sample failed", "error", sampleErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if countsErr != nil {
		s.logger.Error("load stats counts failed", "error", countsErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if infraErr != nil {
		s.logger.Error("load infra samples failed", "error", infraErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if volumeErr != nil {
		s.logger.Error("load infra volume usage failed", "error", volumeErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if projectsErr != nil {
		s.logger.Error("load project usage failed", "error", projectsErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if onlineErr != nil {
		s.logger.Warn("could not read deployer heartbeat", "error", onlineErr)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":            sample,
		"counts":          counts,
		"infra":           infra,
		"infra_volumes":   infraVolumes,
		"projects":        projects,
		"deployer_online": online,
	})
}

func (s *Server) handleStatsMetrics(w http.ResponseWriter, r *http.Request) {
	snapshot, err := s.metrics.Snapshot(r.Context(), metrics.SnapshotOptions{
		DeployerURL: s.cfg.DeployerMetricsURL,
	})
	if err != nil {
		s.logger.Error("collect stats metrics failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) handleStatsHistory(w http.ResponseWriter, r *http.Request) {
	days, err := parseQueryInt(r, "days", 7, 1, 90)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tz := r.URL.Query().Get("tz")
	if tz == "" {
		tz = "UTC"
	}
	if len(tz) > 64 {
		writeError(w, http.StatusBadRequest, "bad_request", "tz is too long")
		return
	}
	if _, err := time.LoadLocation(tz); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("invalid timezone %q", tz))
		return
	}

	var (
		hostRows    []hoststats.DailySample
		infraRows   []deployments.DailyInfraUsage
		projectRows []deployments.DailyProjectUsage
		hostErr     error
		infraErr    error
		projectErr  error
		wg          sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		hostRows, hostErr = s.stats.History(r.Context(), days, tz)
	}()
	go func() {
		defer wg.Done()
		infraRows, infraErr = s.deployments.InfraDailyUsage(r.Context(), days, tz)
	}()
	go func() {
		defer wg.Done()
		projectRows, projectErr = s.deployments.ProjectDailyUsage(r.Context(), days, tz)
	}()
	wg.Wait()

	if hostErr != nil {
		s.logger.Error("load stats history failed", "error", hostErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if infraErr != nil {
		s.logger.Error("load infra stats history failed", "error", infraErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if projectErr != nil {
		s.logger.Error("load project stats history failed", "error", projectErr)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"days":     days,
		"tz":       tz,
		"host":     hostRows,
		"infra":    infraRows,
		"projects": projectRows,
	})
}
