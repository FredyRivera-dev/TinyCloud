package github

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const userAgent = "tinycloud-back"

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("github api %d: %s", e.Status, e.Message)
}

func isRateLimit(err error) bool {
	var apiErr *apiError
	return errors.As(err, &apiErr) && (apiErr.Status == 403 || apiErr.Status == 429)
}

func parsePrivateKey(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, fmt.Errorf("invalid private key PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not RSA")
	}
	return key, nil
}

func (s *Service) appJWT(app App) (string, error) {
	key, err := parsePrivateKey(app.privateKeyPEM)
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": app.AppID,
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	return token.SignedString(key)
}

func (s *Service) apiRequest(ctx context.Context, method, path, token string, body io.Reader, out any) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.apiBase+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", userAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		msg := strings.TrimSpace(string(data))
		var payload struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &payload) == nil && payload.Message != "" {
			msg = payload.Message
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return resp, &apiError{Status: resp.StatusCode, Message: msg}
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
			return resp, err
		}
	}
	return resp, nil
}

func nextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		start := strings.Index(part, "<")
		end := strings.Index(part, ">")
		if start < 0 || end <= start {
			continue
		}
		u, err := url.Parse(part[start+1 : end])
		if err != nil {
			continue
		}
		return u.RequestURI()
	}
	return ""
}

type installationPayload struct {
	ID                  int64      `json:"id"`
	Account             accountRef `json:"account"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at"`
}

type accountRef struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

func (p installationPayload) installation() Installation {
	return Installation{
		InstallationID:      p.ID,
		AccountGitHubID:     p.Account.ID,
		AccountLogin:        p.Account.Login,
		AccountType:         p.Account.Type,
		RepositorySelection: p.RepositorySelection,
		SuspendedAt:         p.SuspendedAt,
	}
}

func (s *Service) listAppInstallations(ctx context.Context, app App) ([]Installation, error) {
	token, err := s.appJWT(app)
	if err != nil {
		return nil, err
	}
	out := make([]Installation, 0)
	path := "/app/installations?per_page=100"
	for path != "" {
		var page []installationPayload
		resp, err := s.apiRequest(ctx, http.MethodGet, path, token, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			out = append(out, p.installation())
		}
		path = nextLink(resp.Header.Get("Link"))
	}
	return out, nil
}

func (s *Service) getInstallation(ctx context.Context, app App, installationID int64) (Installation, error) {
	token, err := s.appJWT(app)
	if err != nil {
		return Installation{}, err
	}
	var payload installationPayload
	_, err = s.apiRequest(ctx, http.MethodGet, fmt.Sprintf("/app/installations/%d", installationID), token, nil, &payload)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			if apiErr.Status == 404 {
				return Installation{}, ErrNotFound
			}
			if apiErr.Status == 403 || apiErr.Status == 429 {
				return Installation{}, ErrRateLimited
			}
		}
		return Installation{}, err
	}
	return payload.installation(), nil
}

type tokenPayload struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) mintInstallationToken(ctx context.Context, app App, installationID int64) (string, time.Time, error) {
	jwtToken, err := s.appJWT(app)
	if err != nil {
		return "", time.Time{}, err
	}
	var payload tokenPayload
	_, err = s.apiRequest(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), jwtToken, nil, &payload)
	if err != nil {
		return "", time.Time{}, err
	}
	if payload.Token == "" {
		return "", time.Time{}, fmt.Errorf("github returned an empty installation token")
	}
	return payload.Token, payload.ExpiresAt, nil
}

func (s *Service) installationToken(ctx context.Context, app App, installationID int64) (string, error) {
	s.mu.Lock()
	cached, ok := s.tokens[installationID]
	s.mu.Unlock()
	if ok && time.Now().Before(cached.ExpiresAt.Add(-5*time.Minute)) {
		return cached.Token, nil
	}

	token, expiresAt, err := s.mintInstallationToken(ctx, app, installationID)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.tokens[installationID] = cachedToken{Token: token, ExpiresAt: expiresAt}
	s.mu.Unlock()
	return token, nil
}

type reposPage struct {
	RepositorySelection string `json:"repository_selection"`
	Repositories        []struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		Private       bool   `json:"private"`
		DefaultBranch string `json:"default_branch"`
	} `json:"repositories"`
}

func (s *Service) listInstallationRepos(ctx context.Context, app App, installationID int64) ([]Repo, string, error) {
	token, err := s.installationToken(ctx, app, installationID)
	if err != nil {
		return nil, "", err
	}
	out := make([]Repo, 0)
	selection := "selected"
	path := "/installation/repositories?per_page=100"
	for path != "" {
		var page reposPage
		resp, err := s.apiRequest(ctx, http.MethodGet, path, token, nil, &page)
		if err != nil {
			if isRateLimit(err) {
				return nil, "", ErrRateLimited
			}
			return nil, "", err
		}
		if page.RepositorySelection != "" {
			selection = page.RepositorySelection
		}
		for _, r := range page.Repositories {
			branch := r.DefaultBranch
			if branch == "" {
				branch = "main"
			}
			out = append(out, Repo{
				RepoID:        r.ID,
				FullName:      r.FullName,
				Private:       r.Private,
				DefaultBranch: branch,
			})
		}
		path = nextLink(resp.Header.Get("Link"))
	}
	return out, selection, nil
}

type repoPayload struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}

func (s *Service) getRepo(ctx context.Context, app App, installationID int64, owner, repo string) (repoPayload, error) {
	token, err := s.installationToken(ctx, app, installationID)
	if err != nil {
		return repoPayload{}, err
	}
	var payload repoPayload
	_, err = s.apiRequest(ctx, http.MethodGet,
		"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo), token, nil, &payload)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			if apiErr.Status == 404 {
				return repoPayload{}, ErrNotFound
			}
			if apiErr.Status == 403 || apiErr.Status == 429 {
				return repoPayload{}, ErrRateLimited
			}
		}
		return repoPayload{}, err
	}
	return payload, nil
}

func (s *Service) getRepoConfig(ctx context.Context, app App, installationID int64, owner, repo, ref string) (RepoConfig, error) {
	token, err := s.installationToken(ctx, app, installationID)
	if err != nil {
		return RepoConfig{}, err
	}
	var payload struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		Size     int    `json:"size"`
		SHA      string `json:"sha"`
	}
	_, err = s.apiRequest(ctx, http.MethodGet,
		"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/contents/tinycloud.json?ref="+url.QueryEscape(ref),
		token, nil, &payload)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			if apiErr.Status == 404 {
				return RepoConfig{Found: false}, nil
			}
			if apiErr.Status == 403 || apiErr.Status == 429 {
				return RepoConfig{}, ErrRateLimited
			}
		}
		return RepoConfig{}, err
	}
	if payload.Encoding != "base64" || payload.Content == "" {
		return RepoConfig{Found: true}, nil
	}
	if payload.Size > 64*1024 {
		return RepoConfig{Found: true}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(payload.Content, "\n", ""))
	if err != nil || len(raw) == 0 || len(raw) > 64*1024 {
		return RepoConfig{Found: true}, nil
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return RepoConfig{Found: true}, nil
	}
	sha := payload.SHA
	if sha == "" {
		sum := sha256.Sum256(raw)
		sha = hex.EncodeToString(sum[:])
	}
	return RepoConfig{Found: true, Config: json.RawMessage(raw), SHA: sha}, nil
}

func (s *Service) listBranches(ctx context.Context, app App, installationID int64, owner, repo string) ([]Branch, error) {
	token, err := s.installationToken(ctx, app, installationID)
	if err != nil {
		return nil, err
	}
	var payload []struct {
		Name      string `json:"name"`
		Protected bool   `json:"protected"`
	}
	_, err = s.apiRequest(ctx, http.MethodGet,
		"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/branches?per_page=100",
		token, nil, &payload)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			if apiErr.Status == 404 {
				return nil, ErrNotFound
			}
			if apiErr.Status == 403 || apiErr.Status == 429 {
				return nil, ErrRateLimited
			}
		}
		return nil, err
	}
	out := make([]Branch, 0, len(payload))
	for _, b := range payload {
		out = append(out, Branch{Name: b.Name, Protected: b.Protected})
	}
	return out, nil
}

type manifestConversion struct {
	ID            int64             `json:"id"`
	Slug          string            `json:"slug"`
	Name          string            `json:"name"`
	ClientID      string            `json:"client_id"`
	ClientSecret  string            `json:"client_secret"`
	WebhookSecret string            `json:"webhook_secret"`
	PEM           string            `json:"pem"`
	HTMLURL       string            `json:"html_url"`
	Owner         accountRef        `json:"owner"`
	Permissions   map[string]string `json:"permissions"`
	Events        []string          `json:"events"`
}

func (s *Service) convertManifest(ctx context.Context, code string) (manifestConversion, error) {
	var out manifestConversion
	_, err := s.apiRequest(ctx, http.MethodPost,
		"/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, &out)
	return out, err
}

type userPayload struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
}

func (s *Service) exchangeUserCode(ctx context.Context, app App, code string) (string, error) {
	form := url.Values{}
	form.Set("client_id", app.ClientID)
	form.Set("client_secret", app.clientSecret)
	form.Set("code", code)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.webBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var payload struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 || payload.Error != "" {
		msg := payload.ErrorDescription
		if msg == "" {
			msg = payload.Error
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return "", fmt.Errorf("github oauth: %s", msg)
	}
	if payload.AccessToken == "" {
		return "", fmt.Errorf("github oauth returned an empty token")
	}
	return payload.AccessToken, nil
}

func (s *Service) getUser(ctx context.Context, token string) (userPayload, error) {
	var out userPayload
	_, err := s.apiRequest(ctx, http.MethodGet, "/user", token, nil, &out)
	return out, err
}

func (s *Service) listUserInstallations(ctx context.Context, token string) ([]Installation, error) {
	out := make([]Installation, 0)
	path := "/user/installations?per_page=100"
	for path != "" {
		var page struct {
			Installations []installationPayload `json:"installations"`
		}
		resp, err := s.apiRequest(ctx, http.MethodGet, path, token, nil, &page)
		if err != nil {
			if isRateLimit(err) {
				return nil, ErrRateLimited
			}
			return nil, err
		}
		for _, p := range page.Installations {
			out = append(out, p.installation())
		}
		path = nextLink(resp.Header.Get("Link"))
	}
	return out, nil
}
