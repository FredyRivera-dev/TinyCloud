// Package cloudflare is a small, typed client for the parts of the Cloudflare
// API TinyCloud needs: zones, remotely-managed tunnels, DNS records and the
// GraphQL analytics endpoint.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "https://api.cloudflare.com/client/v4"
	userAgent      = "tinycloud-api"
	maxBodyBytes   = 4 << 20
)

var (
	ErrNotFound              = errors.New("cloudflare resource not found")
	ErrConflict              = errors.New("cloudflare resource conflict")
	ErrUnauthorized          = errors.New("cloudflare token is unauthorized")
	ErrZoneNotFound          = errors.New("cloudflare zone not found")
	ErrAnalyticsUnauthorized = errors.New("cloudflare analytics permission missing")
)

// APIError is a non-success response from the Cloudflare REST API.
type APIError struct {
	Status  int
	Code    int
	Message string
	Method  string
	Path    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("cloudflare %s %s: HTTP %d", e.Method, e.Path, e.Status)
	}
	return fmt.Sprintf("cloudflare %s %s: %s", e.Method, e.Path, e.Message)
}

func (e *APIError) Unwrap() error {
	message := strings.ToLower(e.Message)
	switch {
	case e.Status == http.StatusNotFound:
		return ErrNotFound
	case e.Status == http.StatusConflict:
		return ErrConflict
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden:
		return ErrUnauthorized
	case e.Code == 6003 || e.Code == 9109 || e.Code == 10000:
		// Cloudflare reports some credential problems as HTTP 400 with these
		// codes ("invalid request headers", "invalid access token",
		// "authentication error").
		return ErrUnauthorized
	case strings.Contains(message, "invalid request headers"),
		strings.Contains(message, "invalid access token"),
		strings.Contains(message, "authentication error"):
		return ErrUnauthorized
	case e.Code == 81057 || e.Code == 81058:
		return ErrConflict
	}
	return nil
}

// IsAPIError reports whether err came from the Cloudflare REST API.
func IsAPIError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr)
}

type Client struct {
	baseURL string
	http    *http.Client
}

func New(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{baseURL: DefaultBaseURL, http: httpClient}
}

func NewWithBaseURL(baseURL string, httpClient *http.Client) *Client {
	c := New(httpClient)
	c.baseURL = strings.TrimRight(baseURL, "/")
	return c
}

type apiMessage struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type envelope struct {
	Success bool            `json:"success"`
	Errors  []apiMessage    `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

func (c *Client) do(ctx context.Context, token, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode cloudflare request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("create cloudflare request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cloudflare request failed: %w", err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes))
	if err != nil {
		return fmt.Errorf("read cloudflare response: %w", err)
	}

	if res.StatusCode == http.StatusNoContent || (len(raw) == 0 && res.StatusCode >= 200 && res.StatusCode < 300) {
		return nil
	}

	var env envelope
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			return &APIError{
				Status:  res.StatusCode,
				Message: "Cloudflare returned a non-JSON response",
				Method:  method,
				Path:    path,
			}
		}
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 || !env.Success {
		msg := ""
		code := 0
		if len(env.Errors) > 0 {
			msg = env.Errors[0].Message
			code = env.Errors[0].Code
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", res.StatusCode)
		}
		return &APIError{
			Status:  res.StatusCode,
			Code:    code,
			Message: redactToken(msg),
			Method:  method,
			Path:    path,
		}
	}

	if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("decode cloudflare response: %w", err)
		}
	}
	return nil
}

func redactToken(message string) string {
	// Cloudflare should never echo a token, but a defensive redaction keeps an
	// accidental echo out of logs and API responses.
	fields := strings.Fields(message)
	for i, field := range fields {
		if strings.HasPrefix(strings.ToLower(field), "bearer") && i+1 < len(fields) {
			fields[i+1] = "[redacted]"
		}
	}
	return strings.Join(fields, " ")
}

// VerifyToken checks that the API token is active. It intentionally does not
// inspect scopes: the first zone lookup gives a more useful permission error.
func (c *Client) VerifyToken(ctx context.Context, token string) error {
	var result struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, token, http.MethodGet, "/user/tokens/verify", nil, &result); err != nil {
		return err
	}
	if result.Status != "active" {
		return fmt.Errorf("cloudflare token status is %q", result.Status)
	}
	return nil
}

type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

func (c *Client) ZoneByName(ctx context.Context, token, name string) (Zone, error) {
	query := url.Values{}
	query.Set("name", name)
	query.Set("per_page", "50")
	var zones []Zone
	if err := c.do(ctx, token, http.MethodGet, "/zones?"+query.Encode(), nil, &zones); err != nil {
		return Zone{}, err
	}
	if len(zones) == 0 {
		return Zone{}, fmt.Errorf("%w: no zone named %s is visible to this token", ErrZoneNotFound, name)
	}
	// Cloudflare returns at most one zone for an exact name, but choose the
	// active one first if duplicates somehow exist.
	for _, zone := range zones {
		if zone.Status == "active" {
			return zone, nil
		}
	}
	return zones[0], nil
}

type Tunnel struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type TunnelConnection struct {
	ID            string    `json:"id"`
	ColoName      string    `json:"colo_name"`
	ClientVersion string    `json:"client_version"`
	OpenedAt      time.Time `json:"opened_at"`
}

func (c *Client) ListTunnels(ctx context.Context, token, accountID, name string) ([]Tunnel, error) {
	query := url.Values{}
	if name != "" {
		query.Set("name", name)
	}
	query.Set("is_deleted", "false")
	query.Set("per_page", "50")
	var tunnels []Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel?%s", url.PathEscape(accountID), query.Encode())
	if err := c.do(ctx, token, http.MethodGet, path, nil, &tunnels); err != nil {
		return nil, err
	}
	return tunnels, nil
}

func (c *Client) GetTunnel(ctx context.Context, token, accountID, tunnelID string) (Tunnel, error) {
	var tunnel Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s", url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, token, http.MethodGet, path, nil, &tunnel); err != nil {
		return Tunnel{}, err
	}
	return tunnel, nil
}

func (c *Client) CreateTunnel(ctx context.Context, token, accountID, name string) (Tunnel, error) {
	var tunnel Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel", url.PathEscape(accountID))
	body := map[string]string{"name": name, "config_src": "cloudflare"}
	if err := c.do(ctx, token, http.MethodPost, path, body, &tunnel); err != nil {
		return Tunnel{}, err
	}
	return tunnel, nil
}

// EnsureTunnel returns the named tunnel, creating it when it does not exist.
// Cloudflare tunnel names are account-scoped, so one "tinycloud" tunnel can
// carry every hostname in that account.
func (c *Client) EnsureTunnel(ctx context.Context, token, accountID, name string) (Tunnel, error) {
	tunnels, err := c.ListTunnels(ctx, token, accountID, name)
	if err != nil {
		return Tunnel{}, err
	}
	for _, tunnel := range tunnels {
		if tunnel.Name == name {
			return tunnel, nil
		}
	}
	tunnel, err := c.CreateTunnel(ctx, token, accountID, name)
	if err == nil {
		return tunnel, nil
	}
	if errors.Is(err, ErrConflict) {
		// A concurrent request won the race. Re-list and reuse it.
		tunnels, listErr := c.ListTunnels(ctx, token, accountID, name)
		if listErr == nil {
			for _, candidate := range tunnels {
				if candidate.Name == name {
					return candidate, nil
				}
			}
		}
	}
	return Tunnel{}, err
}

func (c *Client) TunnelToken(ctx context.Context, token, accountID, tunnelID string) (string, error) {
	var tunnelToken string
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/token",
		url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, token, http.MethodGet, path, nil, &tunnelToken); err != nil {
		return "", err
	}
	if strings.TrimSpace(tunnelToken) == "" {
		return "", errors.New("cloudflare returned an empty tunnel token")
	}
	return tunnelToken, nil
}

func (c *Client) TunnelConnections(ctx context.Context, token, accountID, tunnelID string) ([]TunnelConnection, error) {
	var connections []TunnelConnection
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/connections",
		url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, token, http.MethodGet, path, nil, &connections); err != nil {
		return nil, err
	}
	return connections, nil
}

// DeleteTunnel is idempotent: a tunnel that is already gone counts as success.
func (c *Client) DeleteTunnel(ctx context.Context, token, accountID, tunnelID string) error {
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s",
		url.PathEscape(accountID), url.PathEscape(tunnelID))
	err := c.do(ctx, token, http.MethodDelete, path, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

type IngressRule struct {
	Hostname string `json:"hostname,omitempty"`
	Path     string `json:"path,omitempty"`
	Service  string `json:"service"`
}

// PutIngress replaces the full remote ingress configuration. Cloudflare
// requires the catch-all rule to be last.
func (c *Client) PutIngress(ctx context.Context, token, accountID, tunnelID string, rules []IngressRule) error {
	ingress := make([]IngressRule, 0, len(rules)+1)
	for _, rule := range rules {
		if strings.TrimSpace(rule.Service) == "" {
			continue
		}
		ingress = append(ingress, rule)
	}
	if len(ingress) == 0 || ingress[len(ingress)-1].Hostname != "" || ingress[len(ingress)-1].Path != "" {
		ingress = append(ingress, IngressRule{Service: "http_status:404"})
	}
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations",
		url.PathEscape(accountID), url.PathEscape(tunnelID))
	body := map[string]any{"config": map[string]any{"ingress": ingress}}
	return c.do(ctx, token, http.MethodPut, path, body, nil)
}

type DNSRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	Proxied  bool   `json:"proxied"`
	TTL      int    `json:"ttl"`
	Priority int    `json:"priority,omitempty"`
}

// DNSRecordInput is a record to create or update. Priority is only sent for
// MX records, where Cloudflare requires it.
type DNSRecordInput struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  bool   `json:"proxied"`
	Priority *int   `json:"priority,omitempty"`
}

// ListDNSRecords returns the records at an exact name, optionally filtered by
// type. MX and TXT records often share a name, so callers that manage both
// must filter.
func (c *Client) ListDNSRecords(ctx context.Context, token, zoneID, name, recordType string) ([]DNSRecord, error) {
	query := url.Values{}
	query.Set("name", name)
	query.Set("per_page", "100")
	if recordType != "" {
		query.Set("type", recordType)
	}
	var records []DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records?%s", url.PathEscape(zoneID), query.Encode())
	if err := c.do(ctx, token, http.MethodGet, path, nil, &records); err != nil {
		return nil, err
	}
	out := make([]DNSRecord, 0, len(records))
	for _, record := range records {
		if !strings.EqualFold(record.Name, name) {
			continue
		}
		if recordType != "" && !strings.EqualFold(record.Type, recordType) {
			continue
		}
		out = append(out, record)
	}
	return out, nil
}

func (c *Client) CreateDNSRecord(ctx context.Context, token, zoneID string, input DNSRecordInput) (DNSRecord, error) {
	var record DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID))
	if err := c.do(ctx, token, http.MethodPost, path, input, &record); err != nil {
		return DNSRecord{}, err
	}
	return record, nil
}

func (c *Client) UpdateDNSRecord(ctx context.Context, token, zoneID, recordID string, input DNSRecordInput) (DNSRecord, error) {
	var record DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	if err := c.do(ctx, token, http.MethodPatch, path, input, &record); err != nil {
		return DNSRecord{}, err
	}
	return record, nil
}

func (c *Client) FindDNSRecord(ctx context.Context, token, zoneID, hostname string) (*DNSRecord, error) {
	query := url.Values{}
	query.Set("name", hostname)
	query.Set("per_page", "50")
	var records []DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records?%s", url.PathEscape(zoneID), query.Encode())
	if err := c.do(ctx, token, http.MethodGet, path, nil, &records); err != nil {
		return nil, err
	}
	for i := range records {
		if strings.EqualFold(records[i].Name, hostname) {
			return &records[i], nil
		}
	}
	return nil, nil
}

func (c *Client) CreateCNAME(ctx context.Context, token, zoneID, hostname, target string) (DNSRecord, error) {
	var record DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID))
	body := map[string]any{
		"type":    "CNAME",
		"name":    hostname,
		"content": target,
		"proxied": true,
		"ttl":     1,
	}
	if err := c.do(ctx, token, http.MethodPost, path, body, &record); err != nil {
		return DNSRecord{}, err
	}
	return record, nil
}

func (c *Client) UpdateCNAME(ctx context.Context, token, zoneID, recordID, hostname, target string) (DNSRecord, error) {
	var record DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	body := map[string]any{
		"type":    "CNAME",
		"name":    hostname,
		"content": target,
		"proxied": true,
		"ttl":     1,
	}
	if err := c.do(ctx, token, http.MethodPatch, path, body, &record); err != nil {
		return DNSRecord{}, err
	}
	return record, nil
}

func (c *Client) DeleteDNSRecord(ctx context.Context, token, zoneID, recordID string) error {
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	err := c.do(ctx, token, http.MethodDelete, path, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
