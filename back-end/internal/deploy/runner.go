package deploy

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// StreamCommandRunner is implemented by runners that can report command output
// line by line while it is produced. Build and container logs use it; commands
// that only need their final output keep using CommandRunner.Run.
type StreamCommandRunner interface {
	RunStream(ctx context.Context, dir, name string, onLine func(string), args ...string) error
}

// InputCommandRunner is implemented by runners that can feed stdin to the
// command. The database studio uses it to send SQL to psql inside a project
// container without writing temporary files.
type InputCommandRunner interface {
	RunInput(ctx context.Context, input []byte, dir, name string, args ...string) ([]byte, error)
}

// ExecRunner runs an external command. Env replaces the inherited environment
// when it is non-nil, which lets the deployer keep platform secrets out of
// Compose subprocesses.
type ExecRunner struct {
	Env []string
}

func (r ExecRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	r.configure(cmd, dir)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if len(message) > 4000 {
			message = message[:4000]
		}
		if message == "" {
			message = err.Error()
		}
		return stdout.Bytes(), fmt.Errorf("%s failed: %s", name, message)
	}
	return stdout.Bytes(), nil
}

func (r ExecRunner) RunInput(ctx context.Context, input []byte, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	r.configure(cmd, dir)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if len(message) > 4000 {
			message = message[:4000]
		}
		if message == "" {
			message = err.Error()
		}
		return stdout.Bytes(), fmt.Errorf("%s failed: %s", name, message)
	}
	return stdout.Bytes(), nil
}

func (r ExecRunner) RunStream(ctx context.Context, dir, name string, onLine func(string), args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	r.configure(cmd, dir)
	writer := &streamLineWriter{onLine: onLine, tailLimit: 80}
	cmd.Stdout = writer
	cmd.Stderr = writer
	err := cmd.Run()
	writer.Close()
	if err != nil {
		message := strings.TrimSpace(strings.Join(writer.Tail(), "\n"))
		if len(message) > 4000 {
			message = message[len(message)-4000:]
		}
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("%s failed: %s", name, message)
	}
	return nil
}

func (r ExecRunner) configure(cmd *exec.Cmd, dir string) {
	if dir != "" {
		cmd.Dir = dir
	}
	if r.Env != nil {
		cmd.Env = r.Env
	}
}

// streamLineWriter turns arbitrarily chunked stdout/stderr writes into
// complete lines. Docker may emit carriage-return progress updates; the
// caller receives whatever is between newlines and can sanitize it.
type streamLineWriter struct {
	mu        sync.Mutex
	buffer    string
	onLine    func(string)
	tail      []string
	tailLimit int
}

func (w *streamLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buffer += string(p)
	for {
		index := strings.IndexByte(w.buffer, '\n')
		if index < 0 {
			break
		}
		line := strings.TrimSuffix(w.buffer[:index], "\r")
		w.buffer = w.buffer[index+1:]
		w.emit(line)
	}
	// A process that writes megabytes without a newline must not be allowed to
	// grow this buffer without bound.
	if len(w.buffer) > 1<<20 {
		line := w.buffer
		w.buffer = ""
		w.emit(line)
	}
	return len(p), nil
}

func (w *streamLineWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buffer != "" {
		line := strings.TrimSuffix(w.buffer, "\r")
		w.buffer = ""
		w.emit(line)
	}
}

func (w *streamLineWriter) emit(line string) {
	if w.onLine != nil {
		w.onLine(line)
	}
	if w.tailLimit <= 0 {
		return
	}
	w.tail = append(w.tail, line)
	if len(w.tail) > w.tailLimit {
		w.tail = w.tail[len(w.tail)-w.tailLimit:]
	}
}

func (w *streamLineWriter) Tail() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.tail...)
}

// dockerEnv is the only environment inherited by Docker and Compose
// subprocesses. Project values are passed separately through --env-file; the
// deployer's DATABASE_URL, DEPLOYER_TOKEN and other platform secrets must never
// be visible to repository Compose interpolation.
func dockerEnv() []string {
	allowed := map[string]bool{
		"PATH":                    true,
		"HOME":                    true,
		"TMPDIR":                  true,
		"LANG":                    true,
		"TZ":                      true,
		"SSL_CERT_FILE":           true,
		"SSL_CERT_DIR":            true,
		"HTTP_PROXY":              true,
		"HTTPS_PROXY":             true,
		"NO_PROXY":                true,
		"ALL_PROXY":               true,
		"http_proxy":              true,
		"https_proxy":             true,
		"no_proxy":                true,
		"all_proxy":               true,
		"DOCKER_HOST":             true,
		"DOCKER_API_VERSION":      true,
		"DOCKER_CERT_PATH":        true,
		"DOCKER_TLS_VERIFY":       true,
		"DOCKER_CONFIG":           true,
		"DOCKER_CONTEXT":          true,
		"DOCKER_BUILDKIT":         true,
		"DOCKER_DEFAULT_PLATFORM": true,
	}
	out := []string{"COMPOSE_DISABLE_ENV_FILE=1"}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if allowed[key] || strings.HasPrefix(key, "LC_") {
			out = append(out, entry)
		}
	}
	return out
}
