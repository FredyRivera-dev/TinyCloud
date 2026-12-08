package deployments_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"tinycloud/backend/internal/deployments"
)

func TestStatsUsageForInfraAndProjects(t *testing.T) {
	f := newFixture(t)
	project := f.project(slug("stats"))
	// A future timestamp keeps this test isolated from samples that an
	// interrupted run may have left behind.
	now := time.Now().UTC().Add(time.Minute)
	projectContainer := slug("ctr")
	infraContainer := slug("infra-ctr")
	projectVolume := slug("vol")
	infraVolume := slug("ivol")
	infraService := slug("svc")
	staleID := uuid.NewString()
	staleContainer := slug("stale-ctr")
	staleVolume := slug("stale-vol")
	const mib = int64(1 << 20)

	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx,
			`DELETE FROM container_samples WHERE container_id = ANY($1)`,
			[]string{projectContainer, infraContainer, staleContainer})
		_, _ = f.pool.Exec(f.ctx,
			`DELETE FROM volume_samples WHERE volume_name = ANY($1)`,
			[]string{projectVolume, infraVolume, staleVolume})
	})

	projectID := project.ID
	if err := f.store.InsertContainerSamples(f.ctx, []deployments.ContainerSample{
		{
			SampledAt:     now,
			ContainerID:   projectContainer,
			ProjectID:     &projectID,
			Service:       "api",
			ContainerName: "shop-api-1",
			CPUPercent:    12.5,
			MemUsedBytes:  256 * mib,
			Status:        "running",
			Health:        "healthy",
			Scope:         "project",
		},
		{
			SampledAt:     now,
			ContainerID:   infraContainer,
			Service:       infraService,
			ContainerName: "tinycloud-api",
			CPUPercent:    3.5,
			MemUsedBytes:  128 * mib,
			Status:        "running",
			Scope:         "infra",
		},
		{
			SampledAt:     now,
			ContainerID:   staleContainer,
			ProjectID:     &staleID,
			Service:       "api",
			ContainerName: "deleted-project-api",
			Status:        "exited",
			Scope:         "project",
		},
	}); err != nil {
		t.Fatalf("insert container samples: %v", err)
	}

	if err := f.store.InsertVolumeSamples(f.ctx, []deployments.VolumeSample{
		{
			SampledAt:  now,
			Scope:      "project",
			ProjectID:  &projectID,
			Owner:      project.Slug,
			VolumeName: projectVolume,
			Bytes:      1 << 30,
		},
		{
			SampledAt:  now,
			Scope:      "infra",
			Owner:      "tinycloud-dev",
			VolumeName: infraVolume,
			Bytes:      512 * mib,
		},
		{
			SampledAt:  now,
			Scope:      "project",
			ProjectID:  &staleID,
			Owner:      "deleted-project",
			VolumeName: staleVolume,
			Bytes:      123,
		},
	}); err != nil {
		t.Fatalf("insert volume samples: %v", err)
	}

	var staleCount int
	if err := f.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM container_samples WHERE container_id = $1`,
		staleContainer).Scan(&staleCount); err != nil {
		t.Fatalf("count stale container samples: %v", err)
	}
	if staleCount != 0 {
		t.Fatalf("stale container sample was stored")
	}
	if err := f.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM volume_samples WHERE volume_name = $1`,
		staleVolume).Scan(&staleCount); err != nil {
		t.Fatalf("count stale volume samples: %v", err)
	}
	if staleCount != 0 {
		t.Fatalf("stale volume sample was stored")
	}

	usage, err := f.store.LatestProjectUsage(f.ctx)
	if err != nil {
		t.Fatalf("latest project usage: %v", err)
	}
	var projectUsage *deployments.ProjectUsage
	for i := range usage {
		if usage[i].ProjectID == project.ID {
			projectUsage = &usage[i]
			break
		}
	}
	if projectUsage == nil {
		t.Fatalf("project %s missing from usage: %+v", project.ID, usage)
	}
	if projectUsage.Containers != 1 || projectUsage.Running != 1 {
		t.Fatalf("containers = %d/%d, want 1/1", projectUsage.Containers, projectUsage.Running)
	}
	if projectUsage.CPUPercent != 12.5 {
		t.Fatalf("cpu = %v, want 12.5", projectUsage.CPUPercent)
	}
	if projectUsage.MemUsedBytes != 256*mib {
		t.Fatalf("memory = %d, want %d", projectUsage.MemUsedBytes, 256*mib)
	}
	if projectUsage.VolumeBytes != 1<<30 {
		t.Fatalf("volume bytes = %d, want %d", projectUsage.VolumeBytes, int64(1<<30))
	}

	infra, err := f.store.LatestInfraContainers(f.ctx)
	if err != nil {
		t.Fatalf("latest infra containers: %v", err)
	}
	var infraRow *deployments.ContainerRow
	for i := range infra {
		if infra[i].ContainerID == infraContainer {
			infraRow = &infra[i]
			break
		}
	}
	if infraRow == nil {
		t.Fatalf("infra container %s missing: %+v", infraContainer, infra)
	}
	if infraRow.Scope != "infra" || infraRow.Service != infraService || infraRow.CPUPercent != 3.5 {
		t.Fatalf("unexpected infra row: %+v", infraRow)
	}

	infraVolumes, err := f.store.InfraVolumeUsage(f.ctx)
	if err != nil {
		t.Fatalf("infra volume usage: %v", err)
	}
	if infraVolumes.Bytes != 512*mib || infraVolumes.Volumes != 1 {
		t.Fatalf("infra volumes = %+v, want 512 MiB across 1 volume", infraVolumes)
	}

	projectVolumes, err := f.store.ProjectVolumeHistory(f.ctx, project.ID, 1)
	if err != nil {
		t.Fatalf("project volume history: %v", err)
	}
	if len(projectVolumes) != 1 {
		t.Fatalf("project volume points = %d, want 1", len(projectVolumes))
	}
	if projectVolumes[0].Bytes != 1<<30 || projectVolumes[0].Volumes != 1 {
		t.Fatalf("project volume point = %+v", projectVolumes[0])
	}

	infraDaily, err := f.store.InfraDailyUsage(f.ctx, 2, "UTC")
	if err != nil {
		t.Fatalf("infra daily usage: %v", err)
	}
	var infraDailyRow *deployments.DailyInfraUsage
	for i := range infraDaily {
		if infraDaily[i].Service == infraService {
			infraDailyRow = &infraDaily[i]
			break
		}
	}
	if infraDailyRow == nil {
		t.Fatalf("infra service %s missing from history: %+v", infraService, infraDaily)
	}
	if infraDailyRow.AvgCPUPct != 3.5 || infraDailyRow.MaxCPUPct != 3.5 {
		t.Fatalf("infra cpu = %v/%v, want 3.5/3.5", infraDailyRow.AvgCPUPct, infraDailyRow.MaxCPUPct)
	}
	if infraDailyRow.AvgMemUsedMB != 128 || infraDailyRow.MaxMemUsedMB != 128 {
		t.Fatalf("infra memory = %v/%v, want 128/128", infraDailyRow.AvgMemUsedMB, infraDailyRow.MaxMemUsedMB)
	}
	if infraDailyRow.Samples != 1 {
		t.Fatalf("infra samples = %d, want 1", infraDailyRow.Samples)
	}

	projectDaily, err := f.store.ProjectDailyUsage(f.ctx, 2, "UTC")
	if err != nil {
		t.Fatalf("project daily usage: %v", err)
	}
	var projectDailyRow *deployments.DailyProjectUsage
	for i := range projectDaily {
		if projectDaily[i].ProjectID == project.ID {
			projectDailyRow = &projectDaily[i]
			break
		}
	}
	if projectDailyRow == nil {
		t.Fatalf("project %s missing from history: %+v", project.ID, projectDaily)
	}
	if projectDailyRow.AvgCPUPct != 12.5 || projectDailyRow.MaxCPUPct != 12.5 {
		t.Fatalf("project cpu = %v/%v, want 12.5/12.5", projectDailyRow.AvgCPUPct, projectDailyRow.MaxCPUPct)
	}
	if projectDailyRow.AvgMemUsedMB != 256 || projectDailyRow.MaxMemUsedMB != 256 {
		t.Fatalf("project memory = %v/%v, want 256/256", projectDailyRow.AvgMemUsedMB, projectDailyRow.MaxMemUsedMB)
	}
	if projectDailyRow.AvgVolumeBytes != 1<<30 || projectDailyRow.MaxVolumeBytes != 1<<30 {
		t.Fatalf("project volume = %v/%v, want %d/%d", projectDailyRow.AvgVolumeBytes, projectDailyRow.MaxVolumeBytes, int64(1<<30), int64(1<<30))
	}
	if projectDailyRow.Samples != 1 {
		t.Fatalf("project samples = %d, want 1", projectDailyRow.Samples)
	}
}
