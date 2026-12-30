package deploy

import (
	"io"
	"log/slog"
	"reflect"
	"sync"
	"testing"
)

func TestNewPipelineNormalizesWorkers(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	defaulted := NewPipeline(PipelineConfig{}, nil, logger)
	if defaulted.cfg.Workers != defaultDeployerWorkers {
		t.Fatalf("workers = %d, want %d", defaulted.cfg.Workers, defaultDeployerWorkers)
	}
	explicit := NewPipeline(PipelineConfig{Workers: 5}, nil, logger)
	if explicit.cfg.Workers != 5 {
		t.Fatalf("workers = %d, want 5", explicit.cfg.Workers)
	}
}

func TestPipelineTracksConcurrentDeploymentsAndCommands(t *testing.T) {
	p := NewPipeline(PipelineConfig{Workers: 3}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	const deploymentsCount = 6
	const commandsCount = 4
	var wg sync.WaitGroup
	for i := 0; i < deploymentsCount; i++ {
		id := string(rune('a' + i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.trackDeployment(id)
		}()
	}
	for i := 0; i < commandsCount; i++ {
		id := string(rune('0' + i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.trackCommand(id)
		}()
	}
	wg.Wait()

	meta := p.heartbeatMetadata()
	if meta["workers"] != 3 {
		t.Fatalf("workers = %v, want 3", meta["workers"])
	}
	if meta["active_deployments"] != deploymentsCount {
		t.Fatalf("active_deployments = %v, want %d", meta["active_deployments"], deploymentsCount)
	}
	if meta["active_commands"] != commandsCount {
		t.Fatalf("active_commands = %v, want %d", meta["active_commands"], commandsCount)
	}
	ids, ok := meta["deployment_ids"].([]string)
	if !ok || len(ids) != deploymentsCount {
		t.Fatalf("deployment_ids = %#v, want %d ids", meta["deployment_ids"], deploymentsCount)
	}
	wantIDs := []string{"a", "b", "c", "d", "e", "f"}
	if !reflect.DeepEqual(ids, wantIDs) {
		t.Fatalf("deployment_ids = %v, want sorted %v", ids, wantIDs)
	}
	if meta["deployment_id"] != "a" {
		t.Fatalf("deployment_id = %v, want first active id a", meta["deployment_id"])
	}

	p.untrackDeployment("a")
	p.untrackCommand("0")
	meta = p.heartbeatMetadata()
	if meta["active_deployments"] != deploymentsCount-1 || meta["active_commands"] != commandsCount-1 {
		t.Fatalf("metadata after untrack = %#v", meta)
	}
	if meta["deployment_id"] != "b" {
		t.Fatalf("deployment_id after untrack = %v, want b", meta["deployment_id"])
	}

	// The pipeline map must also work when constructed as a literal without
	// NewPipeline (tests and embedders build it directly).
	literal := &Pipeline{}
	literal.trackDeployment("z")
	if got := literal.activeDeploymentIDs(); len(got) != 1 || got[0] != "z" {
		t.Fatalf("literal pipeline active ids = %v, want [z]", got)
	}
}
