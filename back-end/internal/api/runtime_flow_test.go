package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/auth"
	"tinycloud/backend/internal/cloudflare"
	"tinycloud/backend/internal/config"
	"tinycloud/backend/internal/database"
	"tinycloud/backend/internal/dbstudio"
	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/email"
	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/hoststats"
	"tinycloud/backend/internal/projects"
	"tinycloud/backend/internal/secrets"
	"tinycloud/backend/internal/users"
)

type flow struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	handler http.Handler
	store   *deployments.Store
	token   string
	userID  string
	project projects.Project
}

func newFlow(t *testing.T) *flow {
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
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cipher, err := secrets.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	authManager := auth.NewManager("test-secret-test-secret-test-secret", time.Hour)
	store := deployments.NewStore(pool)
	domainService := domains.NewService(domains.NewStore(pool), cloudflare.NewWithBaseURL("http://127.0.0.1:1", nil),
		cipher, "", "tunnel", "ingress", "platform", logger)
	emailService := email.NewService(email.NewStore(pool), cipher, domainService, "http://127.0.0.1:1", "", "", logger)
	srv := New(config.Config{DeployerToken: "deployer-token"}, pool, users.NewStore(pool), projects.NewStore(pool),
		hoststats.NewStore(pool), domainService, github.NewService(github.NewStore(pool), cipher, "", "", logger),
		store, dbstudio.NewStore(pool), cipher, authManager, emailService, nil, logger)

	f := &flow{t: t, ctx: ctx, pool: pool, handler: srv.Handler(), store: store, userID: uuid.NewString()}
	name := "f" + strings.ReplaceAll(f.userID, "-", "")[:12]
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, username, display_name, password_hash, role)
		VALUES ($1, $2, $3, $3, 'x', 'admin')`, f.userID, name+"@example.com", name,
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	f.token, err = authManager.Sign(f.userID, "admin")
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	slug := "flow-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	f.project, err = projects.NewStore(pool).Create(ctx, "name-"+slug, slug, "flow test", f.userID)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM projects WHERE created_by = $1`, f.userID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, f.userID)
		pool.Close()
	})
	return f
}

func (f *flow) call(method, path string, body any, headers ...string) (int, map[string]any) {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer "+f.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec.Code, out
}

func (f *flow) finishNextCommand() {
	f.t.Helper()
	command, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "test", TTL: time.Minute})
	if err != nil {
		f.t.Fatalf("lease command: %v", err)
	}
	if err := f.store.CompleteCommand(f.ctx, command.ID, "test"); err != nil {
		f.t.Fatalf("complete command: %v", err)
	}
}

func expect(t *testing.T, got, want int, what string, body map[string]any) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status %d, want %d (body %v)", what, got, want, body)
	}
}

func TestRuntimeFlowOverHTTP(t *testing.T) {
	f := newFlow(t)
	base := "/projects/" + f.project.ID

	status, body := f.call("POST", base+"/pause", nil)
	expect(t, status, http.StatusAccepted, "pause", body)
	if body["runtime_state"] != "paused" {
		t.Fatalf("pause response: %v", body)
	}

	status, body = f.call("POST", base+"/deployments", nil)
	expect(t, status, http.StatusConflict, "deploy while paused", body)
	if body["error"] != "project_paused" {
		t.Fatalf("deploy while paused must explain why: %v", body)
	}
	status, body = f.call("POST", base+"/pause", nil)
	expect(t, status, http.StatusConflict, "second pause", body)
	status, body = f.call("POST", base+"/restart", nil)
	expect(t, status, http.StatusConflict, "restart while paused", body)

	status, body = f.call("GET", base+"/overview", nil)
	expect(t, status, http.StatusOK, "paused overview", body)
	if body["status"] != "paused" {
		t.Fatalf("overview status: %v", body["status"])
	}
	if command, _ := body["command"].(map[string]any); command["action"] != "pause" || command["status"] != "queued" {
		t.Fatalf("overview must show the pending pause: %v", body["command"])
	}

	status, body = f.call("POST", base+"/resume", nil)
	expect(t, status, http.StatusConflict, "resume while pause is still queued", body)
	f.finishNextCommand()

	status, body = f.call("POST", base+"/resume", nil)
	expect(t, status, http.StatusAccepted, "resume", body)
	f.finishNextCommand()
	status, body = f.call("POST", base+"/restart", nil)
	expect(t, status, http.StatusAccepted, "restart", body)
	f.finishNextCommand()

	status, body = f.call("GET", base+"/overview", nil)
	expect(t, status, http.StatusOK, "running overview", body)
	if body["status"] != "no_deployments" {
		t.Fatalf("a project without deployments: %v", body["status"])
	}
	for _, key := range []string{"project", "services", "domains", "instances", "usage", "env", "deployer_online"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("overview is missing %q: %v", key, body)
		}
	}

	status, body = f.call("GET", base+"/domains", nil)
	expect(t, status, http.StatusOK, "domains", body)
}

func TestEnvBulkRevealAndPending(t *testing.T) {
	f := newFlow(t)
	base := "/projects/" + f.project.ID + "/env"

	status, body := f.call("POST", base+"/bulk", map[string]any{"variables": []map[string]string{
		{"name": "DATABASE_URL", "value": "postgres://x"}, {"name": "API_KEY", "value": "secret"},
	}})
	expect(t, status, http.StatusOK, "bulk", body)

	status, body = f.call("POST", base+"/bulk", map[string]any{"variables": []map[string]string{
		{"name": "A", "value": "1"}, {"name": "A", "value": "2"},
	}})
	expect(t, status, http.StatusBadRequest, "duplicate names", body)
	status, body = f.call("POST", base+"/bulk", map[string]any{"variables": []map[string]string{
		{"name": "1BAD", "value": "1"},
	}})
	expect(t, status, http.StatusBadRequest, "invalid name", body)
	status, body = f.call("POST", base+"/bulk", map[string]any{"variables": []map[string]string{
		{"name": "MULTI", "value": "a\nb"},
	}})
	expect(t, status, http.StatusBadRequest, "newline value", body)

	status, body = f.call("GET", base+"/API_KEY", nil)
	expect(t, status, http.StatusOK, "reveal", body)
	if body["value"] != "secret" {
		t.Fatalf("reveal: %v", body)
	}
	status, body = f.call("GET", base+"/MISSING", nil)
	expect(t, status, http.StatusNotFound, "reveal missing", body)

	status, body = f.call("GET", base, nil)
	expect(t, status, http.StatusOK, "list", body)
	if vars, _ := body["variables"].([]any); len(vars) != 2 {
		t.Fatalf("list: %v", body)
	}
	if body["pending_redeploy"] != false {
		t.Fatalf("no deployment yet, nothing can be pending: %v", body)
	}

	deployment, err := f.store.Enqueue(f.ctx, deployments.EnqueueParams{
		ProjectID: f.project.ID, CommitSHA: "abc123abc123abc123abc123abc123abc123abcd", Trigger: "manual",
		RepoFullName: "acme/web", Branch: "main",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	_, revision, err := f.store.EncryptedEnv(f.ctx, f.project.ID)
	if err != nil {
		t.Fatalf("revision: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx,
		`UPDATE deployments SET status = 'succeeded', env_revision = $2 WHERE id = $1`,
		deployment.ID, revision); err != nil {
		t.Fatalf("mark succeeded: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx,
		`UPDATE projects SET current_deployment_id = $1 WHERE id = $2`,
		deployment.ID, f.project.ID); err != nil {
		t.Fatalf("mark current: %v", err)
	}
	status, body = f.call("GET", base, nil)
	expect(t, status, http.StatusOK, "list after deploy", body)
	if body["pending_redeploy"] != false {
		t.Fatalf("environment matches the live deployment: %v", body)
	}

	status, body = f.call("PUT", base+"/API_KEY", map[string]string{"value": "rotated"})
	expect(t, status, http.StatusOK, "update value", body)
	status, body = f.call("GET", base, nil)
	expect(t, status, http.StatusOK, "list after change", body)
	if body["pending_redeploy"] != true {
		t.Fatalf("a changed variable must flag a redeploy: %v", body)
	}
	status, body = f.call("GET", "/projects/"+f.project.ID+"/overview", nil)
	expect(t, status, http.StatusOK, "overview", body)
	if env, _ := body["env"].(map[string]any); env["pending_redeploy"] != true || env["count"] != float64(2) {
		t.Fatalf("overview env: %v", body["env"])
	}
	if body["status"] != "unknown" {
		t.Fatalf("deployed but no container samples yet: %v", body["status"])
	}
}

func TestHomeOverviewAndDeploymentLists(t *testing.T) {
	f := newFlow(t)
	deployment, err := f.store.Enqueue(f.ctx, deployments.EnqueueParams{
		ProjectID: f.project.ID, CommitSHA: "abc123abc123abc123abc123abc123abc123abcd", CommitMessage: "Add rate limiting",
		Trigger: "manual", RepoFullName: "acme/web", Branch: "main",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	status, body := f.call("GET", "/overview", nil)
	expect(t, status, http.StatusOK, "home overview", body)
	cards, _ := body["projects"].([]any)
	var card map[string]any
	for _, raw := range cards {
		if c, _ := raw.(map[string]any); c["id"] == f.project.ID {
			card = c
		}
	}
	if card == nil {
		t.Fatalf("project missing from home overview: %v", body)
	}
	if card["status"] != "deploying" || card["runtime_state"] != "running" {
		t.Fatalf("queued deployment means deploying: %v", card)
	}
	last, _ := card["last_deployment"].(map[string]any)
	if last["commit_message"] != "Add rate limiting" || last["id"] != deployment.ID {
		t.Fatalf("last deployment: %v", last)
	}
	counts, _ := body["counts"].(map[string]any)
	if counts["deploying"].(float64) < 1 {
		t.Fatalf("counts: %v", counts)
	}

	status, body = f.call("GET", "/deployments?limit=5&status=queued", nil)
	expect(t, status, http.StatusOK, "list deployments", body)
	if list, _ := body["deployments"].([]any); len(list) == 0 {
		t.Fatalf("expected the queued deployment: %v", body)
	}
	status, body = f.call("GET", "/deployments?status=bogus", nil)
	expect(t, status, http.StatusBadRequest, "bad status filter", body)
	status, body = f.call("GET", "/deployments/"+deployment.ID+"/instances", nil)
	expect(t, status, http.StatusOK, "instances", body)
}

func TestDeleteProjectTearsDownThroughInternalAPI(t *testing.T) {
	f := newFlow(t)
	base := "/projects/" + f.project.ID

	status, body := f.call("PUT", base+"/env/TOKEN", map[string]string{"value": "s3cret"})
	expect(t, status, http.StatusOK, "set env", body)

	internal := func() int {
		req := httptest.NewRequest("POST", "/internal/projects/"+f.project.ID+"/teardown", nil)
		req.Header.Set("Authorization", "Bearer deployer-token")
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := internal(); code != http.StatusConflict {
		t.Fatalf("teardown of a live project must be refused, got %d", code)
	}

	status, body = f.call("DELETE", base, nil)
	expect(t, status, http.StatusNoContent, "delete", body)
	status, body = f.call("GET", base, nil)
	expect(t, status, http.StatusNotFound, "deleted project is hidden", body)

	if code := internal(); code != http.StatusNoContent {
		t.Fatalf("teardown of a deleted project: got %d", code)
	}
	if code := internal(); code != http.StatusNoContent {
		t.Fatalf("teardown must be idempotent, got %d", code)
	}
	names, err := f.store.ListEnv(f.ctx, f.project.ID)
	if err != nil || len(names) != 0 {
		t.Fatalf("secrets must be purged: %v %v", names, err)
	}

	req := httptest.NewRequest("POST", "/internal/projects/"+f.project.ID+"/teardown", nil)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("internal teardown needs the deployer token, got %d", rec.Code)
	}
}

func TestRoutesRegisterWithoutConflicts(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("route registration panicked: %v", r)
		}
	}()
	(&Server{}).routes()
}
