package github

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"action":"opened"}`)
	mac := hmac.New(sha256.New, []byte("webhook-secret"))
	mac.Write(body)
	valid := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !verifySignature("webhook-secret", body, valid) {
		t.Fatal("expected a valid signature to pass")
	}
	if verifySignature("other-secret", body, valid) {
		t.Fatal("expected a signature with a different secret to fail")
	}
	if verifySignature("webhook-secret", body, "sha256=deadbeef") {
		t.Fatal("expected a malformed signature to fail")
	}
	if verifySignature("", body, valid) {
		t.Fatal("expected an empty secret to fail")
	}
}

func TestSplitRepo(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		owner  string
		repo   string
		wantOK bool
	}{
		{name: "valid", input: "acme/demo", owner: "acme", repo: "demo", wantOK: true},
		{name: "trimmed", input: "  acme/demo  ", owner: "acme", repo: "demo", wantOK: true},
		{name: "dots", input: "acme.io/demo.js", owner: "acme.io", repo: "demo.js", wantOK: true},
		{name: "missing repo", input: "acme", wantOK: false},
		{name: "empty", input: "", wantOK: false},
		{name: "extra slash", input: "acme/demo/extra", wantOK: false},
		{name: "spaces", input: "acme/de mo", wantOK: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			owner, repo, ok := splitRepo(test.input)
			if ok != test.wantOK {
				t.Fatalf("ok = %v, want %v", ok, test.wantOK)
			}
			if owner != test.owner || repo != test.repo {
				t.Fatalf("got %q/%q, want %q/%q", owner, repo, test.owner, test.repo)
			}
		})
	}
}

func TestNormalizeAppName(t *testing.T) {
	if got := normalizeAppName("", "https://cloud.example.com"); got != "TinyCloud cloud-example-com" {
		t.Fatalf("unexpected generated name: %q", got)
	}
	if got := normalizeAppName("  My App  ", "https://cloud.example.com"); got != "My App" {
		t.Fatalf("unexpected trimmed name: %q", got)
	}
	long := strings.Repeat("a", 50)
	if got := normalizeAppName(long, "https://cloud.example.com"); len(got) != 34 {
		t.Fatalf("expected 34 characters, got %d", len(got))
	}
}

func TestBuildManifest(t *testing.T) {
	manifest := buildManifest("TinyCloud Test", "https://cloud.example.com/", false)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}

	if decoded["url"] != "https://cloud.example.com/admin/github" {
		t.Fatalf("unexpected url: %v", decoded["url"])
	}
	if decoded["redirect_url"] != "https://cloud.example.com/api/github/manifest/callback" {
		t.Fatalf("unexpected redirect_url: %v", decoded["redirect_url"])
	}
	hook, ok := decoded["hook_attributes"].(map[string]any)
	if !ok || hook["url"] != "https://cloud.example.com/api/webhooks/github" {
		t.Fatalf("unexpected hook_attributes: %v", decoded["hook_attributes"])
	}
	callbacks, ok := decoded["callback_urls"].([]any)
	if !ok || len(callbacks) != 1 || callbacks[0] != "https://cloud.example.com/api/github/callback" {
		t.Fatalf("unexpected callback_urls: %v", decoded["callback_urls"])
	}
	permissions, ok := decoded["default_permissions"].(map[string]any)
	if !ok || permissions["statuses"] != "write" || permissions["contents"] != "write" {
		t.Fatalf("unexpected permissions: %v", decoded["default_permissions"])
	}
	events, ok := decoded["default_events"].([]any)
	if !ok {
		t.Fatalf("unexpected default_events: %v", decoded["default_events"])
	}
	eventSet := make(map[string]bool, len(events))
	for _, event := range events {
		eventSet[event.(string)] = true
	}
	for _, want := range []string{"repository", "push"} {
		if !eventSet[want] {
			t.Fatalf("missing event %q in %v", want, events)
		}
	}
	for _, unsupported := range []string{"installation", "installation_repositories", "pull_request"} {
		if eventSet[unsupported] {
			t.Fatalf("event %q must not be in the manifest: %v", unsupported, events)
		}
	}
	if _, exists := decoded["setup_url"]; exists {
		t.Fatal("manifest must not set setup_url")
	}
	if decoded["request_oauth_on_install"] != true {
		t.Fatal("expected request_oauth_on_install")
	}
}

func TestNextLink(t *testing.T) {
	header := `<https://api.github.com/installation/repositories?per_page=100&page=2>; rel="next", <https://api.github.com/installation/repositories?per_page=100&page=5>; rel="last"`
	got := nextLink(header)
	if got != "/installation/repositories?per_page=100&page=2" {
		t.Fatalf("unexpected next link: %q", got)
	}
	if got := nextLink(`<https://api.github.com/items?page=2>; rel="last"`); got != "" {
		t.Fatalf("expected no next link, got %q", got)
	}
}

func TestAppJWT(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	service := &Service{}
	token, err := service.appJWT(App{AppID: 4242, privateKeyPEM: string(pemBytes)})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jwt.Parse(token, func(t *jwt.Token) (any, error) {
		return &key.PublicKey, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("unexpected claims type")
	}
	if claims["iss"] != float64(4242) {
		t.Fatalf("unexpected issuer: %v", claims["iss"])
	}
}

func TestGetRepoConfig(t *testing.T) {
	config := `{"version":1,"runtime":"static"}`
	body, _ := json.Marshal(map[string]any{
		"content":  base64.StdEncoding.EncodeToString([]byte(config)),
		"encoding": "base64",
		"size":     len(config),
		"sha":      "abc123",
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/demo/contents/tinycloud.json" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("ref") != "main" {
			t.Errorf("unexpected ref: %q", r.URL.Query().Get("ref"))
		}
		if r.Header.Get("Authorization") != "Bearer cached-token" {
			t.Errorf("unexpected authorization: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer server.Close()

	service := &Service{
		apiBase: server.URL,
		http:    server.Client(),
		tokens: map[int64]cachedToken{
			7: {Token: "cached-token", ExpiresAt: time.Now().Add(time.Hour)},
		},
	}
	got, err := service.getRepoConfig(context.Background(), App{}, 7, "acme", "demo", "main")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found {
		t.Fatal("expected the config to be found")
	}
	if string(got.Config) != config {
		t.Fatalf("unexpected config: %s", got.Config)
	}
	if got.SHA != "abc123" {
		t.Fatalf("unexpected sha: %q", got.SHA)
	}
}

func TestGetRepoConfigMissingAndInvalid(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		status     int
		wantFound  bool
		wantConfig bool
	}{
		{name: "missing", status: http.StatusNotFound, wantFound: false},
		{name: "invalid json", content: "not-json", status: http.StatusOK, wantFound: true},
		{name: "too large", content: strings.Repeat("a", 65*1024), status: http.StatusOK, wantFound: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.status != http.StatusOK {
					w.WriteHeader(test.status)
					return
				}
				body, _ := json.Marshal(map[string]any{
					"content":  base64.StdEncoding.EncodeToString([]byte(test.content)),
					"encoding": "base64",
					"size":     len(test.content),
					"sha":      "abc123",
				})
				_, _ = w.Write(body)
			}))
			defer server.Close()

			service := &Service{
				apiBase: server.URL,
				http:    server.Client(),
				tokens: map[int64]cachedToken{
					9: {Token: "cached-token", ExpiresAt: time.Now().Add(time.Hour)},
				},
			}
			got, err := service.getRepoConfig(context.Background(), App{}, 9, "acme", "demo", "main")
			if err != nil {
				t.Fatal(err)
			}
			if got.Found != test.wantFound {
				t.Fatalf("found = %v, want %v", got.Found, test.wantFound)
			}
			if (len(got.Config) > 0) != test.wantConfig {
				t.Fatalf("config present = %v, want %v", len(got.Config) > 0, test.wantConfig)
			}
		})
	}
}

func TestCanWriteContents(t *testing.T) {
	if !canWriteContents(App{Permissions: json.RawMessage(`{"contents":"write"}`)}) {
		t.Fatal("expected contents write permission to be detected")
	}
	if canWriteContents(App{Permissions: json.RawMessage(`{"contents":"read"}`)}) {
		t.Fatal("read-only contents permission must not allow writes")
	}
	if canWriteContents(App{Permissions: json.RawMessage(`not-json`)}) {
		t.Fatal("invalid permissions must not allow writes")
	}
}

func TestCreateRepoFileCreatesWithoutOverwriting(t *testing.T) {
	var method, path, auth string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":{"sha":"cfg-sha"},"commit":{"sha":"commit-sha"}}`))
	}))
	defer server.Close()

	service := &Service{
		apiBase: server.URL,
		http:    server.Client(),
		tokens: map[int64]cachedToken{
			11: {Token: "cached-token", ExpiresAt: time.Now().Add(time.Hour)},
		},
	}
	raw := []byte(`{"version":2,"compose":"compose.yaml","services":{}}`)
	result, err := service.createRepoFile(
		context.Background(), App{}, 11, "acme", "demo", "tinycloud.json", "feature/x", raw, CommitConfigMessage,
	)
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut {
		t.Fatalf("method = %q, want PUT", method)
	}
	if path != "/repos/acme/demo/contents/tinycloud.json" {
		t.Fatalf("path = %q", path)
	}
	if auth != "Bearer cached-token" {
		t.Fatalf("authorization = %q", auth)
	}
	if body["message"] != CommitConfigMessage {
		t.Fatalf("message = %v", body["message"])
	}
	if body["branch"] != "feature/x" {
		t.Fatalf("branch = %v", body["branch"])
	}
	if _, hasSHA := body["sha"]; hasSHA {
		t.Fatal("create must not send sha because that would overwrite an existing file")
	}
	decoded, err := base64.StdEncoding.DecodeString(body["content"].(string))
	if err != nil || string(decoded) != string(raw) {
		t.Fatalf("content mismatch: %q (%v)", decoded, err)
	}
	if result.CommitSHA != "commit-sha" || result.ContentSHA != "cfg-sha" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestRepoCacheStale(t *testing.T) {
	now := time.Now()
	config := json.RawMessage(`{"version":2}`)
	tests := []struct {
		name  string
		cache RepoCache
		want  bool
	}{
		{
			name:  "usable config within long ttl",
			cache: RepoCache{HasJSON: true, Config: config, CheckedAt: now.Add(-10 * time.Minute)},
			want:  false,
		},
		{
			name:  "usable config past long ttl",
			cache: RepoCache{HasJSON: true, Config: config, CheckedAt: now.Add(-16 * time.Minute)},
			want:  true,
		},
		{
			name:  "missing config within short ttl",
			cache: RepoCache{CheckedAt: now.Add(-30 * time.Second)},
			want:  false,
		},
		{
			name:  "missing config past short ttl",
			cache: RepoCache{CheckedAt: now.Add(-2 * time.Minute)},
			want:  true,
		},
		{
			name:  "unusable config past short ttl",
			cache: RepoCache{HasJSON: true, CheckedAt: now.Add(-2 * time.Minute)},
			want:  true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := repoCacheStale(test.cache, now); got != test.want {
				t.Fatalf("stale = %v, want %v", got, test.want)
			}
		})
	}
}

func TestWebhookPayloadTouchesConfigFile(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{
			name: "added in a commit",
			body: `{"commits":[{"added":["tinycloud.json"],"modified":[],"removed":[]}]}`,
			want: true,
		},
		{
			name: "removed in the head commit",
			body: `{"head_commit":{"added":[],"modified":[],"removed":["tinycloud.json"]}}`,
			want: true,
		},
		{
			name: "modified in a commit",
			body: `{"commits":[{"added":[],"modified":["README.md","tinycloud.json"],"removed":[]}]}`,
			want: true,
		},
		{
			name: "other files only",
			body: `{"commits":[{"added":["main.go"],"modified":["README.md"],"removed":[]}],"head_commit":{"added":[],"modified":["go.mod"],"removed":[]}}`,
			want: false,
		},
		{
			name: "nested config path",
			body: `{"commits":[{"added":["sub/tinycloud.json"],"modified":[],"removed":[]}]}`,
			want: false,
		},
		{name: "no commits", body: `{}`, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var payload webhookPayload
			if err := json.Unmarshal([]byte(test.body), &payload); err != nil {
				t.Fatal(err)
			}
			if got := payload.touchesConfigFile(); got != test.want {
				t.Fatalf("touchesConfigFile = %v, want %v", got, test.want)
			}
		})
	}
}

func TestCommitStatusTarget(t *testing.T) {
	got := commitStatusTarget("https://cloud.example.com/", "project-1", "deployment-1")
	want := "https://cloud.example.com/projects/project-1/deployments/deployment-1"
	if got != want {
		t.Fatalf("target = %q, want %q", got, want)
	}
	if got := commitStatusTarget("https://cloud.example.com", "project-1", ""); got != "" {
		t.Fatalf("empty deployment must not build a target, got %q", got)
	}
	if got := commitStatusTarget("", "project-1", "deployment-1"); got != "" {
		t.Fatalf("empty public URL must not build a target, got %q", got)
	}
}
