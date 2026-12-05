package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type InternalClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

type ConnectorBundle struct {
	AccountID   string   `json:"account_id"`
	CFAccountID string   `json:"cf_account_id"`
	AccountName string   `json:"account_name"`
	TunnelID    string   `json:"tunnel_id"`
	TunnelName  string   `json:"tunnel_name"`
	Token       string   `json:"token"`
	Networks    []string `json:"networks"`
	Routes      []Route  `json:"routes"`
}

type Route struct {
	Hostname string `json:"hostname"`
	Service  string `json:"service"`
	Port     int    `json:"port"`
}

type ActiveRoute struct {
	ID          string `json:"id"`
	DomainID    string `json:"domain_id"`
	AccountID   string `json:"account_id"`
	Hostname    string `json:"hostname"`
	Service     string `json:"service"`
	Target      string `json:"target"`
	DNSRecordID string `json:"dns_record_id,omitempty"`
}

type EnvBundle struct {
	ProjectID string            `json:"project_id"`
	Revision  string            `json:"revision"`
	Values    map[string]string `json:"values"`
}

func (c *InternalClient) client() *http.Client {
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	return c.HTTP
}

func (c *InternalClient) do(ctx context.Context, method, path string, body any, out any) error {
	if strings.TrimSpace(c.BaseURL) == "" {
		return fmt.Errorf("internal API base URL is not configured")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return fmt.Errorf("internal API %s %s returned %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

func (c *InternalClient) DeploymentSource(ctx context.Context, deploymentID string) (Source, error) {
	var source Source
	err := c.do(ctx, http.MethodGet, "/internal/deployments/"+url.PathEscape(deploymentID)+"/source", nil, &source)
	return source, err
}

func (c *InternalClient) DeploymentEnv(ctx context.Context, deploymentID string) (EnvBundle, error) {
	var bundle EnvBundle
	err := c.do(ctx, http.MethodPost, "/internal/deployments/"+url.PathEscape(deploymentID)+"/env", nil, &bundle)
	return bundle, err
}

func (c *InternalClient) ApplyRoutes(ctx context.Context, deploymentID string, routes []Route) ([]ActiveRoute, error) {
	var response struct {
		Routes []ActiveRoute `json:"routes"`
	}
	err := c.do(ctx, http.MethodPost, "/internal/deployments/"+url.PathEscape(deploymentID)+"/routes",
		map[string]any{"routes": routes}, &response)
	return response.Routes, err
}

func (c *InternalClient) Connectors(ctx context.Context) ([]ConnectorBundle, error) {
	var response struct {
		Connectors []ConnectorBundle `json:"connectors"`
	}
	err := c.do(ctx, http.MethodGet, "/internal/connectors", nil, &response)
	return response.Connectors, err
}

func (c *InternalClient) ReportGitHubStatus(ctx context.Context, deploymentID, state, description string) error {
	return c.do(ctx, http.MethodPost, "/internal/deployments/"+url.PathEscape(deploymentID)+"/github-status",
		map[string]string{"state": state, "description": description}, nil)
}

// TeardownProject asks the API to remove the public routes and the stored
// secrets of a deleted project. It is safe to call more than once.
func (c *InternalClient) TeardownProject(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodPost, "/internal/projects/"+url.PathEscape(projectID)+"/teardown", nil, nil)
}
