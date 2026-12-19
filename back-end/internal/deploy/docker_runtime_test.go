package deploy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"tinycloud/backend/internal/deployments"
)

type recordingRunner struct {
	mu      sync.Mutex
	calls   []string
	respond func(args []string) ([]byte, error)
	onCall  func(call string)
}

func (r *recordingRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
	if r.onCall != nil {
		r.onCall(call)
	}
	if r.respond != nil {
		return r.respond(args)
	}
	return nil, nil
}

func (r *recordingRunner) has(prefix string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, call := range r.calls {
		if strings.HasPrefix(call, prefix) {
			return true
		}
	}
	return false
}

func containersFor(ids string) func(args []string) ([]byte, error) {
	return func(args []string) ([]byte, error) {
		if len(args) > 1 && args[0] == "ps" && args[1] == "-a" {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "tinycloud.project-id=") {
				return []byte(ids), nil
			}
		}
		return nil, nil
	}
}

func TestStopProjectTargetsProjectIDLabel(t *testing.T) {
	runner := &recordingRunner{respond: containersFor("abc123\ndef456\n")}
	docker := &Docker{Runner: runner}

	count, err := docker.StopProject(context.Background(), "proj-1")
	if err != nil || count != 2 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if !runner.has("docker ps -a -q --filter label=tinycloud.managed=true --filter label=tinycloud.project-id=proj-1") {
		t.Fatalf("containers must be selected by managed label and project id: %v", runner.calls)
	}
	if !runner.has("docker stop -t 30 abc123 def456") {
		t.Fatalf("unexpected stop call: %v", runner.calls)
	}
}

func TestStartAndRestartProject(t *testing.T) {
	runner := &recordingRunner{respond: containersFor("abc123\n")}
	docker := &Docker{Runner: runner}
	if _, err := docker.StartProject(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := docker.RestartProject(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if !runner.has("docker start abc123") || !runner.has("docker restart -t 30 abc123") {
		t.Fatalf("unexpected calls: %v", runner.calls)
	}
}

func TestStopProjectWithoutContainersIsNoop(t *testing.T) {
	runner := &recordingRunner{}
	docker := &Docker{Runner: runner}
	count, err := docker.StopProject(context.Background(), "p")
	if err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if runner.has("docker stop") {
		t.Fatalf("nothing to stop, got %v", runner.calls)
	}
}

func TestRemoveProjectDeletesEverything(t *testing.T) {
	runner := &recordingRunner{respond: func(args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "tinycloud.project-id="):
			return []byte("c1\nc2\n"), nil
		case strings.HasPrefix(joined, "volume ls"):
			return []byte("shop_data\nshop_cache\n"), nil
		case strings.Contains(joined, "label=tinycloud.connector"):
			return []byte(""), nil
		}
		return nil, nil
	}}
	docker := &Docker{Runner: runner}
	if err := docker.RemoveProject(context.Background(), "proj-1", "shop"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	for _, want := range []string{
		"docker rm -f -v c1 c2",
		"docker volume ls -q --filter label=tinycloud.project=shop",
		"docker volume rm -f shop_data shop_cache",
		"docker network rm tc-shop-net",
	} {
		if !runner.has(want) {
			t.Fatalf("missing %q in %v", want, runner.calls)
		}
	}
}

func TestRemoveProjectIsIdempotent(t *testing.T) {
	runner := &recordingRunner{respond: func(args []string) ([]byte, error) {
		if len(args) > 1 && args[0] == "network" && args[1] == "rm" {
			return nil, errors.New("docker failed: Error response from daemon: network tc-shop-net not found")
		}
		return nil, nil
	}}
	docker := &Docker{Runner: runner}
	if err := docker.RemoveProject(context.Background(), "proj-1", "shop"); err != nil {
		t.Fatalf("a missing network must not fail the teardown: %v", err)
	}
}

func TestRemoveProjectReportsRealFailures(t *testing.T) {
	runner := &recordingRunner{respond: func(args []string) ([]byte, error) {
		if len(args) > 1 && args[0] == "network" && args[1] == "rm" {
			return nil, errors.New("docker failed: network has active endpoints")
		}
		return nil, nil
	}}
	docker := &Docker{Runner: runner}
	if err := docker.RemoveProject(context.Background(), "proj-1", "shop"); err == nil {
		t.Fatal("an active network must fail the teardown so it is retried")
	}
}

func newTestPipeline(runner CommandRunner, apiURL string) *Pipeline {
	return &Pipeline{
		cfg:    PipelineConfig{API: &InternalClient{BaseURL: apiURL, Token: "t"}},
		docker: &Docker{Runner: runner},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestTeardownRemovesRoutesBeforeContainers(t *testing.T) {
	var order []string
	var mu sync.Mutex
	record := func(entry string) {
		mu.Lock()
		order = append(order, entry)
		mu.Unlock()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("api " + r.Method + " " + r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	runner := &recordingRunner{
		respond: containersFor("c1\n"),
		onCall: func(call string) {
			if strings.HasPrefix(call, "docker rm") {
				record("docker rm")
			}
		},
	}
	p := newTestPipeline(runner, server.URL)
	err := p.applyCommand(context.Background(), deployments.Command{
		ProjectID: "11111111-1111-1111-1111-111111111111", ProjectSlug: "shop", Action: deployments.CommandTeardown,
	})
	if err != nil {
		t.Fatalf("teardown: %v", err)
	}
	want := []string{"api POST /internal/projects/11111111-1111-1111-1111-111111111111/teardown", "docker rm"}
	if strings.Join(order, "|") != strings.Join(want, "|") {
		t.Fatalf("order: got %v want %v", order, want)
	}
}

func TestTeardownKeepsContainersWhenRouteRemovalFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "cloudflare down", http.StatusBadGateway)
	}))
	defer server.Close()

	runner := &recordingRunner{respond: containersFor("c1\n")}
	p := newTestPipeline(runner, server.URL)
	err := p.applyCommand(context.Background(), deployments.Command{
		ProjectID: "11111111-1111-1111-1111-111111111111", ProjectSlug: "shop", Action: deployments.CommandTeardown,
	})
	if err == nil {
		t.Fatal("expected an error so the command is retried")
	}
	if runner.has("docker rm") {
		t.Fatalf("containers must stay until routes are gone: %v", runner.calls)
	}
}

func TestPruneReclaimsOnlyOldDanglingImagesAndBuildCache(t *testing.T) {
	runner := &recordingRunner{}
	docker := &Docker{Runner: runner}
	if err := docker.PruneDanglingImages(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := docker.PruneBuildCache(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"docker image prune -f --filter until=168h",
		"docker builder prune -f --filter until=168h",
	} {
		if !runner.has(want) {
			t.Fatalf("missing %q in %v", want, runner.calls)
		}
	}
	for _, call := range runner.calls {
		if strings.Contains(call, "image prune") && strings.Contains(call, "--all") {
			t.Fatalf("image prune must never use --all: %v", runner.calls)
		}
		if strings.Contains(call, "volume prune") {
			t.Fatalf("volumes must never be pruned: %v", runner.calls)
		}
	}
}

func TestPipelinePruneDockerLogsFailuresWithoutStopping(t *testing.T) {
	runner := &recordingRunner{respond: func(args []string) ([]byte, error) {
		if len(args) > 0 && args[0] == "builder" {
			return nil, errors.New("builder prune failed")
		}
		return nil, nil
	}}
	p := newTestPipeline(runner, "http://unused")
	p.pruneDocker(context.Background())
	if !runner.has("docker image prune -f --filter until=168h") || !runner.has("docker builder prune -f --filter until=168h") {
		t.Fatalf("both prune commands must run: %v", runner.calls)
	}
}

func TestApplyCommandRejectsUnknownAction(t *testing.T) {
	p := newTestPipeline(&recordingRunner{}, "http://unused")
	if err := p.applyCommand(context.Background(), deployments.Command{Action: "explode"}); err == nil {
		t.Fatal("unknown actions must fail")
	}
}
