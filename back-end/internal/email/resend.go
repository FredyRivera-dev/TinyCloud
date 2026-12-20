// Package email integrates Resend: it stores the instance email settings,
// manages the sending domain and its DNS records through Cloudflare, and runs
// a durable outbox for deployment failure notifications.
package email

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultResendBaseURL = "https://api.resend.com"
	maxResendBody        = 1 << 20
	resendRequestTimeout = 20 * time.Second
)

// ResendError is a non-success response from the Resend API.
type ResendError struct {
	Status  int
	Name    string
	Message string
}

func (e *ResendError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("resend returned HTTP %d", e.Status)
	}
	return "resend: " + e.Message
}

type ResendClient struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

func NewResendClient(baseURL, apiKey string) *ResendClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultResendBaseURL
	}
	return &ResendClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:  strings.TrimSpace(apiKey),
		http:    &http.Client{Timeout: resendRequestTimeout},
	}
}

func (c *ResendClient) do(ctx context.Context, method, path string, body any, out any, headers map[string]string) error {
	if c.apiKey == "" {
		return fmt.Errorf("resend API key is empty")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode resend request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("create resend request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "TinyCloud-API")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("resend request failed: %w", err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResendBody))
	if err != nil {
		return fmt.Errorf("read resend response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		apiErr := &ResendError{Status: response.StatusCode}
		var payload struct {
			StatusCode int    `json:"statusCode"`
			Name       string `json:"name"`
			Message    string `json:"message"`
		}
		if json.Unmarshal(raw, &payload) == nil {
			apiErr.Name = payload.Name
			apiErr.Message = payload.Message
		}
		if apiErr.Message == "" {
			apiErr.Message = strings.TrimSpace(string(raw))
		}
		// Never echo the key if Resend includes request details in the message.
		apiErr.Message = strings.ReplaceAll(apiErr.Message, c.apiKey, "[redacted]")
		return apiErr
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode resend response: %w", err)
		}
	}
	return nil
}

type DomainRecord struct {
	Record   string `json:"record"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	TTL      string `json:"ttl"`
	Status   string `json:"status"`
	Priority int    `json:"priority,omitempty"`
}

type Domain struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Status  string         `json:"status"`
	Region  string         `json:"region"`
	Records []DomainRecord `json:"records"`
}

func (c *ResendClient) CreateDomain(ctx context.Context, name string) (Domain, error) {
	var domain Domain
	err := c.do(ctx, http.MethodPost, "/domains", map[string]any{"name": name}, &domain, nil)
	return domain, err
}

func (c *ResendClient) GetDomain(ctx context.Context, id string) (Domain, error) {
	var domain Domain
	err := c.do(ctx, http.MethodGet, "/domains/"+id, nil, &domain, nil)
	return domain, err
}

// ListDomains returns every domain in the Resend account, used to adopt one
// that already exists instead of failing on create.
func (c *ResendClient) ListDomains(ctx context.Context) ([]Domain, error) {
	var response struct {
		Data []Domain `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/domains", nil, &response, nil); err != nil {
		return nil, err
	}
	return response.Data, nil
}

func (c *ResendClient) VerifyDomain(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/domains/"+id+"/verify", nil, nil, nil)
}

// Attachment is an inline file. Content is base64 encoded, as Resend expects.
type Attachment struct {
	Filename  string `json:"filename"`
	Content   string `json:"content"`
	ContentID string `json:"content_id,omitempty"`
}

type OutgoingEmail struct {
	From        string       `json:"from"`
	To          []string     `json:"to"`
	Subject     string       `json:"subject"`
	Text        string       `json:"text,omitempty"`
	HTML        string       `json:"html,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// SendEmail sends one email. The idempotency key makes retries safe: Resend
// deduplicates requests that reuse it within 24 hours.
func (c *ResendClient) SendEmail(ctx context.Context, idempotencyKey string, message OutgoingEmail) (string, error) {
	var response struct {
		ID string `json:"id"`
	}
	headers := map[string]string{}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	if err := c.do(ctx, http.MethodPost, "/emails", message, &response, headers); err != nil {
		return "", err
	}
	return response.ID, nil
}
