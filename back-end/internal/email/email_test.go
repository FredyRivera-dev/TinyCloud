package email

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResendClientDomainLifecycle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer re_test" {
			t.Errorf("authorization = %q", got)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/domains":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create: %v", err)
			}
			if body["name"] != "mail.example.com" {
				t.Errorf("domain name = %q", body["name"])
			}
			_ = json.NewEncoder(w).Encode(Domain{
				ID: "dom_1", Name: body["name"], Status: "not_started",
				Records: []DomainRecord{{Record: "DKIM", Name: "resend._domainkey", Type: "TXT", Value: "p=abc"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/domains/dom_1":
			_ = json.NewEncoder(w).Encode(Domain{ID: "dom_1", Name: "mail.example.com", Status: "verified"})
		case r.Method == http.MethodPost && r.URL.Path == "/domains/dom_1/verify":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "dom_1"})
		case r.Method == http.MethodGet && r.URL.Path == "/domains":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []Domain{{ID: "dom_1", Name: "mail.example.com"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewResendClient(server.URL, "re_test")
	ctx := context.Background()

	domain, err := client.CreateDomain(ctx, "mail.example.com")
	if err != nil || domain.ID != "dom_1" || len(domain.Records) != 1 {
		t.Fatalf("create domain = %+v, %v", domain, err)
	}
	got, err := client.GetDomain(ctx, "dom_1")
	if err != nil || got.Status != "verified" {
		t.Fatalf("get domain = %+v, %v", got, err)
	}
	if err := client.VerifyDomain(ctx, "dom_1"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	listed, err := client.ListDomains(ctx)
	if err != nil || len(listed) != 1 || listed[0].Name != "mail.example.com" {
		t.Fatalf("list domains = %+v, %v", listed, err)
	}
}

func TestResendClientSendEmailUsesIdempotencyKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Idempotency-Key"); got != "deployment_failed:abc:123" {
			t.Errorf("idempotency key = %q", got)
		}
		var message OutgoingEmail
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			t.Errorf("decode message: %v", err)
		}
		if message.From != "TinyCloud <alerts@example.com>" || len(message.To) != 1 || message.To[0] != "owner@example.com" {
			t.Errorf("unexpected message: %+v", message)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "email_1"})
	}))
	defer server.Close()

	client := NewResendClient(server.URL, "re_test")
	id, err := client.SendEmail(context.Background(), "deployment_failed:abc:123", OutgoingEmail{
		From:    "TinyCloud <alerts@example.com>",
		To:      []string{"owner@example.com"},
		Subject: "Deployment failed",
		Text:    "body",
	})
	if err != nil || id != "email_1" {
		t.Fatalf("send = %q, %v", id, err)
	}
}

func TestResendClientReturnsTypedError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"statusCode": 403,
			"name":       "validation_error",
			"message":    "Domain is not verified",
		})
	}))
	defer server.Close()

	_, err := NewResendClient(server.URL, "re_test").SendEmail(context.Background(), "", OutgoingEmail{
		From: "alerts@example.com", To: []string{"owner@example.com"}, Subject: "x",
	})
	var resendErr *ResendError
	if !errors.As(err, &resendErr) {
		t.Fatalf("expected a ResendError, got %v", err)
	}
	if resendErr.Status != http.StatusForbidden || !strings.Contains(resendErr.Message, "not verified") {
		t.Fatalf("unexpected error: %+v", resendErr)
	}
}

func TestDNSSpecs(t *testing.T) {
	domain := Domain{
		Name: "example.com",
		Records: []DomainRecord{
			{Record: "DKIM", Name: "resend._domainkey", Type: "TXT", Value: "p=abc"},
			{Record: "SPF", Name: "send", Type: "MX", Value: "feedback-smtp.us-east-1.amazonses.com", Priority: 10},
			{Record: "SPF", Name: "send", Type: "TXT", Value: `"v=spf1 include:amazonses.com ~all"`},
			{Record: "Tracking", Name: "links.example.com", Type: "CNAME", Value: "links1.resend-dns.com"},
			{Record: "Ignored", Name: "x", Type: "A", Value: "1.2.3.4"},
		},
	}
	specs := dnsSpecs(domain)
	if len(specs) != 5 {
		t.Fatalf("specs = %+v, want 4 supported records plus DMARC", specs)
	}
	dmarc := specs[len(specs)-1]
	if dmarc.Type != "TXT" || dmarc.Name != "_dmarc.example.com" || !dmarc.CreateOnly ||
		!strings.HasPrefix(dmarc.Content, "v=DMARC1") {
		t.Fatalf("unexpected DMARC spec: %+v", dmarc)
	}
	byType := map[string][]string{}
	for _, spec := range specs {
		byType[spec.Type] = append(byType[spec.Type], spec.Name)
	}
	if len(byType["MX"]) != 1 || byType["MX"][0] != "send.example.com" ||
		len(byType["CNAME"]) != 1 || byType["CNAME"][0] != "links.example.com" ||
		len(byType["TXT"]) != 3 || byType["TXT"][0] != "resend._domainkey.example.com" ||
		byType["TXT"][1] != "send.example.com" || byType["TXT"][2] != "_dmarc.example.com" {
		t.Fatalf("unexpected names: %+v", byType)
	}
	if specs[2].Content != "v=spf1 include:amazonses.com ~all" {
		t.Fatalf("TXT quotes were not stripped: %q", specs[2].Content)
	}
	if specs[1].Priority != 10 {
		t.Fatalf("MX priority = %d", specs[1].Priority)
	}
}

func TestValidAddress(t *testing.T) {
	for _, valid := range []string{"a@example.com", "alerts@sub.example.com"} {
		if !validAddress(valid) {
			t.Fatalf("expected %q to be valid", valid)
		}
	}
	for _, invalid := range []string{"", "example.com", "@example.com", "a@", "a b@example.com", "a@@example.com"} {
		if validAddress(invalid) {
			t.Fatalf("expected %q to be invalid", invalid)
		}
	}
}

func TestDeploymentFailureEmail(t *testing.T) {
	failure := FailedDeployment{
		ID:          "dep-1",
		ProjectID:   "proj-1",
		ProjectName: `<Script> & Co`,
		ProjectSlug: "script-co",
		CommitSHA:   "abcdef1234567890",
		Branch:      "main",
		Phase:       "apply",
		Error:       `boom <img src=x onerror=alert(1)>`,
		FinishedAt:  time.Date(2026, 12, 19, 18, 0, 0, 0, time.UTC),
	}
	htmlBody, text := deploymentFailureEmail(failure, "https://tinycloud.example.com/projects/proj-1/deployments")
	for _, want := range []string{
		"background:#000000",
		"Deployment failed",
		"View deployment",
		"https://github.com/FredyRivera-dev/tinycloud",
		"cid:tinycloud-logo",
		"failed",
		"abcdef123456",
	} {
		if !strings.Contains(htmlBody, want) {
			t.Fatalf("email is missing %q", want)
		}
	}
	if strings.Contains(htmlBody, "<Script>") || strings.Contains(htmlBody, "<img src=x") {
		t.Fatal("project name or error was not escaped")
	}
	if !strings.Contains(text, "Phase: apply") || !strings.Contains(text, "https://tinycloud.example.com/projects/proj-1/deployments") {
		t.Fatalf("unexpected text body: %s", text)
	}
}

func TestDeploymentFailureEmailOmitsCTAWithoutPublicURL(t *testing.T) {
	htmlBody, _ := deploymentFailureEmail(FailedDeployment{
		ID: "dep-1", ProjectName: "Demo", CommitSHA: "abcdef1234567890", Branch: "main", Phase: "build",
	}, "")
	if strings.Contains(htmlBody, "View deployment") {
		t.Fatal("the CTA must not render without a public URL")
	}
}

func TestBaseURLPrefersInstanceDomain(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := &Service{
		fallbackURL: "http://localhost:3000",
		logger:      logger,
		mainHostname: func(context.Context) (string, error) {
			return "cloud.example.com", nil
		},
	}
	if got := service.baseURL(context.Background()); got != "https://cloud.example.com" {
		t.Fatalf("base URL = %q", got)
	}

	service.publicURL = "https://override.example.com"
	if got := service.baseURL(context.Background()); got != "https://override.example.com" {
		t.Fatalf("explicit base URL = %q", got)
	}

	service.publicURL = ""
	service.mainHostname = func(context.Context) (string, error) { return "", nil }
	if got := service.baseURL(context.Background()); got != "http://localhost:3000" {
		t.Fatalf("fallback base URL = %q", got)
	}
}

func TestTestEmailUsesDarkShell(t *testing.T) {
	body := testEmail("https://tinycloud.example.com", "TinyCloud <alerts@example.com>")
	for _, want := range []string{"background:#000000", "configured", "Open TinyCloud", "alerts@example.com"} {
		if !strings.Contains(body, want) {
			t.Fatalf("test email is missing %q", want)
		}
	}
}

func TestSenderAndRecipientHash(t *testing.T) {
	if got := sender(Settings{FromAddress: "a@example.com"}); got != "a@example.com" {
		t.Fatalf("sender = %q", got)
	}
	if got := sender(Settings{FromAddress: "a@example.com", FromName: "TinyCloud"}); got != "TinyCloud <a@example.com>" {
		t.Fatalf("sender = %q", got)
	}
	if hashRecipient("Owner@Example.com") != hashRecipient("owner@example.com") {
		t.Fatal("recipient hash must be case-insensitive")
	}
	if hashRecipient("a@example.com") == hashRecipient("b@example.com") {
		t.Fatal("different recipients must have different hashes")
	}
}
