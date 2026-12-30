package backup

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestService(t *testing.T, dir string) *Service {
	t.Helper()
	svc, err := NewService(config.BackupConfig{
		DatabaseURL:   "postgres://tinycloud:secret@db:5432/tinycloud?sslmode=disable",
		Dir:           dir,
		Interval:      24 * time.Hour,
		RetentionDays: 14,
	}, nil, discardLogger())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func envMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

func TestPGEnvironment(t *testing.T) {
	t.Setenv("PGHOST", "old-host")
	t.Setenv("PGPASSWORD", "old-password")
	t.Setenv("PGPORT", "9999")

	env, err := pgEnvironment("postgres://user:p%40ss@db.example:5433/app?sslmode=require&connect_timeout=7&sslrootcert=%2Fcerts%2Fca.pem")
	if err != nil {
		t.Fatalf("pgEnvironment: %v", err)
	}
	values := envMap(env)
	want := map[string]string{
		"PGHOST":            "db.example",
		"PGPORT":            "5433",
		"PGUSER":            "user",
		"PGPASSWORD":        "p@ss",
		"PGDATABASE":        "app",
		"PGSSLMODE":         "require",
		"PGCONNECT_TIMEOUT": "7",
		"PGSSLROOTCERT":     "/certs/ca.pem",
		"PGAPPNAME":         pgAppName,
	}
	for key, expected := range want {
		if values[key] != expected {
			t.Errorf("%s = %q, want %q", key, values[key], expected)
		}
	}
	count := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, "PGPASSWORD=") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("PGPASSWORD appears %d times in env, want 1", count)
	}

	if _, err := pgEnvironment("mysql://user:pass@db/app"); err == nil {
		t.Fatal("non-postgres URL must be rejected")
	}
}

func TestBackupAtomicFileRetentionAndDue(t *testing.T) {
	dir := t.TempDir()
	svc := newTestService(t, dir)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	oldPath := filepath.Join(dir, "tinycloud-20261201T100000Z.dump")
	if err := os.WriteFile(oldPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(dir, "README.txt")
	if err := os.WriteFile(unrelated, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	var calls []string
	svc.run = func(ctx context.Context, name string, args []string, env []string, stdout io.Writer) error {
		calls = append(calls, name)
		if name != "pg_dump" {
			t.Fatalf("unexpected command %q", name)
		}
		if !strings.Contains(strings.Join(args, " "), "--format=custom") {
			t.Fatalf("pg_dump args missing custom format: %v", args)
		}
		values := envMap(env)
		if values["PGPASSWORD"] != "secret" || values["PGDATABASE"] != "tinycloud" {
			t.Fatalf("unexpected pg env: %v", values)
		}
		_, err := io.WriteString(stdout, "PGDMP-fake-dump")
		return err
	}

	result, err := svc.Backup(context.Background())
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if result.FileName != "tinycloud-20261229T100000Z.dump" {
		t.Fatalf("FileName = %q", result.FileName)
	}
	if result.SizeBytes != int64(len("PGDMP-fake-dump")) {
		t.Fatalf("SizeBytes = %d", result.SizeBytes)
	}
	if result.PrunedLocal != 1 {
		t.Fatalf("PrunedLocal = %d, want 1", result.PrunedLocal)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expired backup still exists: %v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated file was removed: %v", err)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "PGDMP-fake-dump" {
		t.Fatalf("backup content = %q", data)
	}
	info, err := os.Stat(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %o, want 600", info.Mode().Perm())
	}
	partials, err := filepath.Glob(filepath.Join(dir, ".tinycloud-backup-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(partials) != 0 {
		t.Fatalf("temporary backup files left behind: %v", partials)
	}

	_, ran, err := svc.BackupIfDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ran {
		t.Fatal("backup must not run again before the interval elapses")
	}

	now = now.Add(24*time.Hour + time.Second)
	svc.run = func(ctx context.Context, name string, args []string, env []string, stdout io.Writer) error {
		_, err := io.WriteString(stdout, "second-dump")
		return err
	}
	second, ran, err := svc.BackupIfDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !ran || second.FileName != "tinycloud-20261230T100001Z.dump" {
		t.Fatalf("second backup ran=%v result=%+v", ran, second)
	}
}

func TestBackupFailureRemovesPartialFileAndRecordsMetric(t *testing.T) {
	dir := t.TempDir()
	svc := newTestService(t, dir)
	fixed := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	svc.run = func(ctx context.Context, name string, args []string, env []string, stdout io.Writer) error {
		_, _ = io.WriteString(stdout, "partial")
		return errors.New("pg_dump failed")
	}
	if _, err := svc.Backup(context.Background()); err == nil {
		t.Fatal("expected backup failure")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed backup left files behind: %v", entries)
	}
}

type fakeRemote struct {
	mu       sync.Mutex
	files    map[string][]byte
	deleted  []string
	uploaded []string
}

func (f *fakeRemote) Upload(ctx context.Context, key, filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[key] = data
	f.uploaded = append(f.uploaded, key)
	return nil
}

func (f *fakeRemote) List(ctx context.Context, prefix string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var keys []string
	for key := range f.files {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

func (f *fakeRemote) Delete(ctx context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, key)
	f.deleted = append(f.deleted, key)
	return nil
}

func (f *fakeRemote) Download(ctx context.Context, key, destPath string) error {
	f.mu.Lock()
	data, ok := f.files[key]
	f.mu.Unlock()
	if !ok {
		return errors.New("not found")
	}
	return os.WriteFile(destPath, data, 0o600)
}

func TestBackupRemoteUploadRetentionAndRestoreRemote(t *testing.T) {
	dir := t.TempDir()
	svc := newTestService(t, dir)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	remote := &fakeRemote{files: map[string][]byte{
		"tinycloud/tinycloud-20200101T000000Z.dump": []byte("old"),
		"other/tinycloud-20200101T000000Z.dump":     []byte("ignored"),
	}}
	svc.remote = remote

	var restoreArgs []string
	svc.run = func(ctx context.Context, name string, args []string, env []string, stdout io.Writer) error {
		if name == "pg_dump" {
			_, err := io.WriteString(stdout, "PGDMP-remote")
			return err
		}
		if name != "pg_restore" {
			t.Fatalf("unexpected command %q", name)
		}
		restoreArgs = args
		last := args[len(args)-1]
		data, err := os.ReadFile(last)
		if err != nil {
			return err
		}
		if string(data) != "PGDMP-remote" {
			t.Fatalf("restore file content = %q", data)
		}
		return nil
	}

	result, err := svc.Backup(context.Background())
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if result.RemoteKey != "tinycloud/tinycloud-20261229T100000Z.dump" {
		t.Fatalf("RemoteKey = %q", result.RemoteKey)
	}
	if result.PrunedRemote != 1 {
		t.Fatalf("PrunedRemote = %d, want 1", result.PrunedRemote)
	}
	if len(remote.deleted) != 1 || remote.deleted[0] != "tinycloud/tinycloud-20200101T000000Z.dump" {
		t.Fatalf("deleted remote keys = %v", remote.deleted)
	}
	if _, kept := remote.files["other/tinycloud-20200101T000000Z.dump"]; !kept {
		t.Fatal("remote object outside prefix must not be deleted")
	}

	if err := svc.RestoreRemote(context.Background(), result.FileName); err != nil {
		t.Fatalf("RestoreRemote: %v", err)
	}
	joined := strings.Join(restoreArgs, " ")
	for _, flag := range []string{"--clean", "--if-exists", "--no-owner", "--no-privileges", "--single-transaction"} {
		if !strings.Contains(joined, flag) {
			t.Errorf("pg_restore args missing %s: %v", flag, restoreArgs)
		}
	}
	remotes, err := filepath.Glob(filepath.Join(dir, ".tinycloud-restore-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(remotes) != 0 {
		t.Fatalf("temporary restore files left behind: %v", remotes)
	}
}

func TestNewS3RemoteEndpointValidation(t *testing.T) {
	base := config.BackupConfig{
		S3Bucket:      "bucket",
		S3Region:      "us-east-1",
		S3AccessKeyID: "AK",
		S3SecretKey:   "SK",
	}
	remote, err := NewS3Remote(base, nil)
	if err != nil {
		t.Fatalf("NewS3Remote: %v", err)
	}
	if remote.endpoint.String() != "https://s3.us-east-1.amazonaws.com" {
		t.Fatalf("default endpoint = %q", remote.endpoint)
	}

	autoRegion := base
	autoRegion.S3Region = "auto"
	if _, err := NewS3Remote(autoRegion, nil); err == nil {
		t.Fatal("region auto without endpoint must fail")
	}
	noCreds := base
	noCreds.S3AccessKeyID = ""
	if _, err := NewS3Remote(noCreds, nil); err == nil {
		t.Fatal("missing credentials must fail")
	}
}

func TestS3RemoteOperations(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	var authHeaders []string
	var putPaths []string
	var listQueries []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") {
			http.Error(w, "missing auth", http.StatusForbidden)
			return
		}
		if r.Header.Get("X-Amz-Date") == "" || r.Header.Get("X-Amz-Content-Sha256") == "" {
			http.Error(w, "missing amz headers", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			objects[r.URL.Path] = data
			putPaths = append(putPaths, r.URL.Path)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			if r.URL.Query().Get("list-type") == "2" {
				listQueries = append(listQueries, r.URL.RawQuery)
				prefix := r.URL.Query().Get("prefix")
				var keys []string
				for path := range objects {
					key := strings.TrimPrefix(path, "/bkt/")
					if strings.HasPrefix(key, prefix) {
						keys = append(keys, key)
					}
				}
				sort.Strings(keys)
				type content struct {
					Key string `xml:"Key"`
				}
				result := struct {
					XMLName  xml.Name  `xml:"ListBucketResult"`
					Contents []content `xml:"Contents"`
				}{}
				for _, key := range keys {
					result.Contents = append(result.Contents, content{Key: key})
				}
				w.Header().Set("Content-Type", "application/xml")
				_ = xml.NewEncoder(w).Encode(result)
				return
			}
			data, ok := objects[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	cfg := config.BackupConfig{
		S3Endpoint:    server.URL,
		S3Bucket:      "bkt",
		S3Region:      "auto",
		S3Prefix:      "pre",
		S3AccessKeyID: "AK",
		S3SecretKey:   "SK",
	}
	remote, err := NewS3Remote(cfg, server.Client())
	if err != nil {
		t.Fatalf("NewS3Remote: %v", err)
	}
	ctx := context.Background()
	source := filepath.Join(t.TempDir(), "source.dump")
	if err := os.WriteFile(source, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := "pre/tinycloud-20261229T100000Z.dump"
	if err := remote.Upload(ctx, key, source); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	mu.Lock()
	gotPutPaths := append([]string(nil), putPaths...)
	mu.Unlock()
	if len(gotPutPaths) != 1 || gotPutPaths[0] != "/bkt/"+key {
		t.Fatalf("PUT paths = %v", gotPutPaths)
	}
	keys, err := remote.List(ctx, "pre/")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(keys) != 1 || keys[0] != key {
		t.Fatalf("List keys = %v", keys)
	}
	mu.Lock()
	gotListQueries := append([]string(nil), listQueries...)
	mu.Unlock()
	if len(gotListQueries) != 1 || gotListQueries[0] != "list-type=2&prefix=pre%2F" {
		t.Fatalf("list query = %v", gotListQueries)
	}
	dest := filepath.Join(t.TempDir(), "downloaded.dump")
	if err := remote.Download(ctx, key, dest); err != nil {
		t.Fatalf("Download: %v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "payload" {
		t.Fatalf("downloaded data = %q", data)
	}
	if err := remote.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := remote.Delete(ctx, key); err != nil {
		t.Fatalf("Delete missing key: %v", err)
	}
	keys, err = remote.List(ctx, "pre/")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Fatalf("keys after delete = %v", keys)
	}
	mu.Lock()
	requests := len(authHeaders)
	mu.Unlock()
	if requests < 5 {
		t.Fatalf("expected signed requests, got %d", requests)
	}
}

func TestBackupRestoreIntegration(t *testing.T) {
	baseURL := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if baseURL == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	for _, binary := range []string{"pg_dump", "pg_restore"} {
		if !binaryAvailable(binary) {
			t.Skipf("%s not available in PATH", binary)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Fatalf("connect admin database: %v", err)
	}
	defer adminPool.Close()

	dbName := "tc_backup_test_" + strings.ReplaceAll(time.Now().UTC().Format("150405.000000"), ".", "_") + "_" + strings.ReplaceAll(filepath.Base(t.TempDir()), "-", "_")
	_, err = adminPool.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize())
	if err != nil {
		t.Skipf("cannot create temporary database: %v", err)
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	parsed.Path = "/" + dbName
	tempURL := parsed.String()

	pool, err := pgxpool.New(ctx, tempURL)
	if err != nil {
		t.Fatalf("connect temporary database: %v", err)
	}
	defer func() {
		pool.Close()
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer dropCancel()
		if _, err := adminPool.Exec(dropCtx, "DROP DATABASE "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Logf("drop temporary database: %v", err)
		}
	}()

	if _, err := pool.Exec(ctx, `CREATE TABLE notes (id integer PRIMARY KEY, body text NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notes (id, body) VALUES (1, 'original')`); err != nil {
		t.Fatalf("insert original row: %v", err)
	}

	dir := t.TempDir()
	svc, err := NewService(config.BackupConfig{
		DatabaseURL:   tempURL,
		Dir:           dir,
		Interval:      24 * time.Hour,
		RetentionDays: 14,
	}, nil, discardLogger())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	result, err := svc.Backup(ctx)
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if info, err := os.Stat(result.Path); err != nil || info.Size() == 0 {
		t.Fatalf("backup file missing or empty: info=%v err=%v", info, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE notes SET body = 'changed' WHERE id = 1`); err != nil {
		t.Fatalf("update row: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notes (id, body) VALUES (2, 'added after backup')`); err != nil {
		t.Fatalf("insert after backup: %v", err)
	}

	if err := svc.Restore(ctx, result.FileName); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	var body string
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notes`).Scan(&count); err != nil {
		t.Fatalf("count rows after restore: %v", err)
	}
	if count != 1 {
		t.Fatalf("notes count after restore = %d, want 1", count)
	}
	if err := pool.QueryRow(ctx, `SELECT body FROM notes WHERE id = 1`).Scan(&body); err != nil {
		t.Fatalf("read restored row: %v", err)
	}
	if body != "original" {
		t.Fatalf("restored body = %q, want original", body)
	}
}
