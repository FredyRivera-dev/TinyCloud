package deploy

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ExecRunner runs an external command. Env replaces the inherited environment
// when it is non-nil, which lets the deployer keep platform secrets out of
// Compose subprocesses.
type ExecRunner struct {
	Env []string
}

func (r ExecRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if r.Env != nil {
		cmd.Env = r.Env
	}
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
