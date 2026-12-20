package email

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/database"
	"tinycloud/backend/internal/secrets"
)

type outboxFixture struct {
	t          *testing.T
	ctx        context.Context
	pool       *pgxpool.Pool
	store      *Store
	owner      string
	asker      string
	project    string
	deployment string
}

func newOutboxFixture(t *testing.T) *outboxFixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := database.Connect(ctx, url, database.PoolOptions{
		MaxConns: 4, MinConns: 1, ConnectTimeout: 5 * time.Second,
		HealthCheckPeriod: 30 * time.Second, MaxConnLifetime: 10 * time.Minute, MaxConnIdleTime: time.Minute,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := &outboxFixture{
		t: t, ctx: ctx, pool: pool, store: NewStore(pool),
		owner: uuid.NewString(), asker: uuid.NewString(),
		project: uuid.NewString(), deployment: uuid.NewString(),
	}
	for _, user := range []struct{ id, name string }{{f.owner, "owner"}, {f.asker, "asker"}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO users (id, email, username, display_name, password_hash, role)
			VALUES ($1, $2, $3, $3, 'x', 'admin')`,
			user.id, user.name+"-"+user.id[:8]+"@example.com", "u"+strings.ReplaceAll(user.id, "-", "")[:12],
		); err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	slug := "mail-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	if _, err := pool.Exec(ctx, `
		INSERT INTO projects (id, name, slug, created_by) VALUES ($1, $2, $3, $4)`,
		f.project, "Mail "+slug, slug, f.owner,
	); err != nil {
		t.Fatalf("insert project: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'owner')`,
		f.project, f.owner,
	); err != nil {
		t.Fatalf("insert member: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO deployments (id, project_id, commit_sha, trigger, status, phase, error, requested_by, finished_at)
		VALUES ($1, $2, 'abcdef1234567890', 'manual', 'failed', 'apply', 'build failed', $3, now())`,
		f.deployment, f.project, f.asker,
	); err != nil {
		t.Fatalf("insert deployment: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM email_outbox WHERE deployment_id = $1`, f.deployment)
		_, _ = pool.Exec(ctx, `DELETE FROM deployments WHERE id = $1`, f.deployment)
		_, _ = pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, f.project)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id IN ($1, $2)`, f.owner, f.asker)
		_, _ = pool.Exec(ctx, `
			UPDATE email_settings SET enabled = false, resend_api_key_enc = NULL,
			from_address = '', from_name = '', domain_id = NULL, resend_domain_id = '',
			resend_domain_name = '', domain_status = '', records_json = '[]'::jsonb,
			last_error = '', notify_since = now() WHERE id = 1`)
		pool.Close()
	})
	return f
}

func TestNotificationPipeline(t *testing.T) {
	f := newOutboxFixture(t)
	cipher, err := secrets.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	apiKey := "re_test_key"
	keyEnc, err := cipher.Encrypt(apiKey)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	var mu sync.Mutex
	var sent []struct {
		Key     string
		Message OutgoingEmail
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" {
			http.NotFound(w, r)
			return
		}
		var message OutgoingEmail
		_ = json.NewDecoder(r.Body).Decode(&message)
		mu.Lock()
		sent = append(sent, struct {
			Key     string
			Message OutgoingEmail
		}{Key: r.Header.Get("Idempotency-Key"), Message: message})
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"id": uuid.NewString()})
	}))
	defer server.Close()

	service := NewService(f.store, cipher, nil, server.URL, "https://tinycloud.example.com", "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	service.owner = "test-owner"

	if err := f.store.SaveSettings(f.ctx, SettingsUpdate{
		Enabled: true, APIKeyEnc: keyEnc, FromAddress: "alerts@example.com",
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE email_settings SET notify_since = $1 WHERE id = 1`,
		time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("reset watermark: %v", err)
	}

	service.notifyOnce(f.ctx)
	service.notifyOnce(f.ctx)

	rows, err := f.pool.Query(f.ctx, `
		SELECT recipient, subject, idempotency_key FROM email_outbox
		WHERE deployment_id = $1 ORDER BY recipient`, f.deployment)
	if err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	recipients := make([]string, 0)
	for rows.Next() {
		var recipient, subject, key string
		if err := rows.Scan(&recipient, &subject, &key); err != nil {
			rows.Close()
			t.Fatalf("scan outbox: %v", err)
		}
		recipients = append(recipients, recipient)
		if !strings.Contains(subject, "Mail mail-") || !strings.HasPrefix(key, "deployment_failed:"+f.deployment+":") {
			t.Fatalf("unexpected outbox row: %s %s %s", recipient, subject, key)
		}
	}
	rows.Close()
	if len(recipients) != 2 {
		t.Fatalf("recipients = %v, want the owner and the requester exactly once", recipients)
	}

	service.sendOnce(f.ctx)
	mu.Lock()
	sentCount := len(sent)
	hasLogo := false
	for _, item := range sent {
		for _, attachment := range item.Message.Attachments {
			if attachment.ContentID == logoContentID && attachment.Content != "" {
				hasLogo = true
			}
		}
	}
	mu.Unlock()
	if sentCount < 2 {
		t.Fatalf("sent %d emails, want at least our 2", sentCount)
	}
	if !hasLogo {
		t.Fatal("emails must carry the inline logo attachment")
	}

	var pending int
	if err := f.pool.QueryRow(f.ctx, `
		SELECT count(*) FROM email_outbox WHERE deployment_id = $1 AND status <> 'sent'`,
		f.deployment).Scan(&pending); err != nil {
		t.Fatalf("count pending: %v", err)
	}
	if pending != 0 {
		t.Fatalf("%d notification emails were not marked sent", pending)
	}
}

func TestConfigureKeepsStoredKeyAndSender(t *testing.T) {
	f := newOutboxFixture(t)
	cipher, err := secrets.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	service := NewService(f.store, cipher, nil, "http://127.0.0.1:1", "", "", slog.New(slog.NewTextHandler(io.Discard, nil)))

	view, err := service.Configure(f.ctx, f.owner, ConfigureParams{
		Enabled: true, APIKey: "re_first", FromAddress: "alerts@example.com", FromName: "TinyCloud",
	})
	if err != nil {
		t.Fatalf("configure: %v", err)
	}
	if !view.Enabled || !view.APIKeySet || view.FromAddress != "alerts@example.com" {
		t.Fatalf("unexpected view: %+v", view)
	}

	view, err = service.Configure(f.ctx, f.owner, ConfigureParams{Enabled: true, FromName: "Alerts"})
	if err != nil {
		t.Fatalf("configure again: %v", err)
	}
	if !view.APIKeySet || view.FromAddress != "alerts@example.com" {
		t.Fatalf("stored key or sender was lost: %+v", view)
	}
	settings, err := f.store.GetSettings(f.ctx)
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if got, _ := cipher.Decrypt(settings.APIKeyEnc); got != "re_first" {
		t.Fatalf("stored key = %q", got)
	}
}
