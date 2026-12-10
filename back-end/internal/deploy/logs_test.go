package deploy

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type streamRecordingRunner struct {
	mu    sync.Mutex
	calls []string
	lines []string
}

func (r *streamRecordingRunner) Run(context.Context, string, string, ...string) ([]byte, error) {
	return nil, nil
}

func (r *streamRecordingRunner) RunStream(
	_ context.Context,
	_ string,
	name string,
	onLine func(string),
	args ...string,
) error {
	r.mu.Lock()
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	r.mu.Unlock()
	for _, line := range r.lines {
		onLine(line)
	}
	return nil
}

func (r *streamRecordingRunner) has(prefix string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, call := range r.calls {
		if strings.HasPrefix(call, prefix) {
			return true
		}
	}
	return false
}

func TestCleanLogLineStripsTerminalControl(t *testing.T) {
	got := cleanLogLine("\x1b[31merror\x1b[0m\r")
	if got != "error" {
		t.Fatalf("cleanLogLine = %q, want %q", got, "error")
	}
	long := strings.Repeat("a", 5000)
	if got := cleanLogLine(long); len(got) != 4000 {
		t.Fatalf("long line length = %d, want 4000", len(got))
	}
}

func TestParseDockerLogLine(t *testing.T) {
	line := "2024-01-02T03:04:05.123456789Z hello world"
	loggedAt, message := parseDockerLogLine(line)
	want, err := time.Parse(time.RFC3339Nano, "2024-01-02T03:04:05.123456789Z")
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	if !loggedAt.Equal(want) || message != "hello world" {
		t.Fatalf("got (%s, %q), want (%s, %q)", loggedAt, message, want, "hello world")
	}

	if _, message := parseDockerLogLine("no timestamp"); message != "no timestamp" {
		t.Fatalf("fallback message = %q", message)
	}
}

func TestStreamContainerLogsBuildsCursorArgs(t *testing.T) {
	runner := &streamRecordingRunner{lines: []string{
		"2024-01-02T03:04:05Z first",
		"2024-01-02T03:04:06Z \x1b[32msecond\x1b[0m",
	}}
	docker := &Docker{Runner: runner}
	since := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

	var messages []string
	err := docker.StreamContainerLogs(context.Background(), "abc123", &since, 200, func(_ time.Time, message string) {
		messages = append(messages, message)
	})
	if err != nil {
		t.Fatalf("stream logs: %v", err)
	}
	if !runner.has("docker logs --follow --timestamps --since 2024-01-02T03:04:05Z --tail 200 abc123") {
		t.Fatalf("unexpected calls: %v", runner.calls)
	}
	if len(messages) != 2 || messages[1] != "second" {
		t.Fatalf("messages = %v", messages)
	}
}

func TestComposeBuildStreamUsesPlainProgress(t *testing.T) {
	runner := &streamRecordingRunner{lines: []string{"#1 [internal] load build definition"}}
	docker := &Docker{Runner: runner}

	var lines []string
	err := docker.ComposeBuildStream(context.Background(), "/work", "compose.yml", ".env", "tc-shop", func(line string) {
		lines = append(lines, line)
	})
	if err != nil {
		t.Fatalf("compose build: %v", err)
	}
	if !runner.has("docker compose --project-name tc-shop --project-directory /work --env-file .env -f compose.yml build --progress plain") {
		t.Fatalf("unexpected calls: %v", runner.calls)
	}
	if len(lines) != 1 {
		t.Fatalf("lines = %v", lines)
	}
}

func TestStreamLineWriterHandlesChunks(t *testing.T) {
	var lines []string
	writer := &streamLineWriter{onLine: func(line string) { lines = append(lines, line) }}
	_, _ = writer.Write([]byte("one\ntw"))
	_, _ = writer.Write([]byte("o\r\nthree"))
	writer.Close()

	want := []string{"one", "two", "three"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
}
