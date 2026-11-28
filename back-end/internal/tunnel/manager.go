// Package tunnel supervises one cloudflared child process per Cloudflare
// account. It deliberately avoids the Docker socket: the API owns the
// connector lifecycle, so a compromised frontend cannot ask for host access.
package tunnel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Status struct {
	Running   bool       `json:"running"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type Manager struct {
	path   string
	logger *slog.Logger

	mu        sync.Mutex
	processes map[string]*process
	closed    bool
}

type process struct {
	accountID string
	tunnelID  string
	tokenHash string

	cancel context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	running   bool
	startedAt time.Time
	lastError string
}

func NewManager(path string, logger *slog.Logger) *Manager {
	if strings.TrimSpace(path) == "" {
		path = "cloudflared"
	}
	return &Manager{
		path:      path,
		logger:    logger,
		processes: make(map[string]*process),
	}
}

// Ensure starts the connector for an account, or replaces it when the tunnel
// or token changed. It returns once the first process has started.
func (m *Manager) Ensure(accountID, tunnelID, token string) error {
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(tunnelID) == "" || strings.TrimSpace(token) == "" {
		return errors.New("connector requires an account, tunnel and token")
	}
	if _, err := exec.LookPath(m.path); err != nil {
		return fmt.Errorf("cloudflared is not available at %q: %w", m.path, err)
	}

	tokenHash := hashToken(token)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("tunnel manager is closed")
	}
	if current, ok := m.processes[accountID]; ok {
		if current.tunnelID == tunnelID && current.tokenHash == tokenHash {
			m.mu.Unlock()
			return nil
		}
	}
	m.mu.Unlock()

	// Stop outside the lock: Stop waits for the process to exit.
	m.Stop(accountID)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("tunnel manager is closed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &process{
		accountID: accountID,
		tunnelID:  tunnelID,
		tokenHash: tokenHash,
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	m.processes[accountID] = p
	m.mu.Unlock()

	cmd, err := m.startCommand(ctx, p, token)
	if err != nil {
		cancel()
		m.remove(accountID, p)
		return err
	}
	go m.supervise(ctx, p, token, cmd)
	return nil
}

func (m *Manager) Stop(accountID string) {
	m.mu.Lock()
	p, ok := m.processes[accountID]
	if ok {
		delete(m.processes, accountID)
	}
	m.mu.Unlock()
	if !ok {
		return
	}
	p.cancel()
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		m.logger.Warn("cloudflared did not stop in time", "account_id", accountID)
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	processes := make([]*process, 0, len(m.processes))
	for _, p := range m.processes {
		processes = append(processes, p)
	}
	m.processes = make(map[string]*process)
	m.mu.Unlock()

	for _, p := range processes {
		p.cancel()
	}
	deadline := time.After(10 * time.Second)
	for _, p := range processes {
		select {
		case <-p.done:
		case <-deadline:
			return
		}
	}
}

func (m *Manager) Status(accountID string) Status {
	m.mu.Lock()
	p, ok := m.processes[accountID]
	m.mu.Unlock()
	if !ok {
		return Status{}
	}
	return p.status()
}

func (m *Manager) supervise(ctx context.Context, p *process, token string, cmd *exec.Cmd) {
	defer close(p.done)
	for {
		err := cmd.Wait()
		if ctx.Err() != nil {
			return
		}
		p.markStopped(err)
		m.logger.Warn("cloudflared exited; restarting in 5s",
			"account_id", p.accountID, "error", err)
		if !waitContext(ctx, 5*time.Second) {
			return
		}

		for {
			next, startErr := m.startCommand(ctx, p, token)
			if startErr == nil {
				cmd = next
				break
			}
			p.markStopped(startErr)
			m.logger.Error("cloudflared restart failed", "account_id", p.accountID, "error", startErr)
			if !waitContext(ctx, 10*time.Second) {
				return
			}
		}
	}
}

func waitContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (m *Manager) startCommand(ctx context.Context, p *process, token string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, m.path, "tunnel", "--no-autoupdate", "run")
	cmd.Env = connectorEnv(token)
	lineLog := &lineLogger{logger: m.logger, accountID: p.accountID, token: token}
	cmd.Stdout = lineLog
	cmd.Stderr = lineLog
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start cloudflared: %w", err)
	}
	p.markRunning()
	return cmd, nil
}

func (m *Manager) remove(accountID string, p *process) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.processes[accountID]; ok && current == p {
		delete(m.processes, accountID)
	}
}

// connectorEnv gives cloudflared only what it needs to run. Passing the API's
// full environment would expose the database URL, JWT secret and token
// encryption key to the child process.
func connectorEnv(token string) []string {
	env := []string{"TUNNEL_TOKEN=" + token}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		env = append(env, "HOME="+home, "USERPROFILE="+home)
	}
	for _, key := range []string{
		"PATH", "TMPDIR", "TMP", "TEMP",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "no_proxy",
	} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func (p *process) markRunning() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = true
	p.startedAt = time.Now()
	p.lastError = ""
}

func (p *process) markStopped(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = false
	if err != nil && !errors.Is(err, context.Canceled) {
		p.lastError = err.Error()
	}
}

func (p *process) status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	status := Status{Running: p.running, Error: p.lastError}
	if !p.startedAt.IsZero() {
		started := p.startedAt
		status.StartedAt = &started
	}
	return status
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type lineLogger struct {
	logger    *slog.Logger
	accountID string
	token     string

	mu  sync.Mutex
	buf []byte
}

func (w *lineLogger) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		index := bytes.IndexByte(w.buf, '\n')
		if index < 0 {
			if len(w.buf) > 4096 {
				w.buf = w.buf[len(w.buf)-4096:]
			}
			break
		}
		line := strings.TrimSpace(string(w.buf[:index]))
		w.buf = w.buf[index+1:]
		if line == "" {
			continue
		}
		if w.token != "" {
			line = strings.ReplaceAll(line, w.token, "[redacted]")
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") || strings.Contains(lower, "failed") ||
			strings.Contains(lower, "registered tunnel connection") {
			w.logger.Info("cloudflared", "account_id", w.accountID, "line", line)
		} else {
			w.logger.Debug("cloudflared", "account_id", w.accountID, "line", line)
		}
	}
	return len(p), nil
}
