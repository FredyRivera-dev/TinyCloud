package github

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"tinycloud/backend/internal/secrets"
)

const (
	configFreshFor = 15 * time.Minute
	// Repos without a config are rechecked sooner. A commit that adds
	// tinycloud.json should show up without waiting for the full TTL when the
	// push webhook did not invalidate the cached row.
	configMissingFreshFor = time.Minute
	stateTTL              = 10 * time.Minute
)

var repoPartRegex = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

type Service struct {
	store   *Store
	cipher  *secrets.Cipher
	apiBase string
	webBase string
	http    *http.Client
	logger  *slog.Logger

	mu     sync.Mutex
	tokens map[int64]cachedToken
}

func NewService(store *Store, cipher *secrets.Cipher, apiBase, webBase string, logger *slog.Logger) *Service {
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	if webBase == "" {
		webBase = "https://github.com"
	}
	return &Service{
		store:   store,
		cipher:  cipher,
		apiBase: strings.TrimRight(apiBase, "/"),
		webBase: strings.TrimRight(webBase, "/"),
		http:    &http.Client{Timeout: 25 * time.Second},
		logger:  logger,
		tokens:  make(map[int64]cachedToken),
	}
}

func (s *Service) app(ctx context.Context) (App, error) {
	app, err := s.store.GetApp(ctx)
	if err != nil {
		return App{}, err
	}
	if app.clientSecret, err = s.cipher.Decrypt(app.ClientSecretEnc); err != nil {
		return App{}, fmt.Errorf("decrypt github client secret: %w", err)
	}
	if app.webhookSecret, err = s.cipher.Decrypt(app.WebhookSecretEnc); err != nil {
		return App{}, fmt.Errorf("decrypt github webhook secret: %w", err)
	}
	if app.privateKeyPEM, err = s.cipher.Decrypt(app.PrivateKeyEnc); err != nil {
		return App{}, fmt.Errorf("decrypt github private key: %w", err)
	}
	return app, nil
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	domainCount, err := s.store.CountMainDomains(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{
		DomainAvailable: domainCount > 0,
		Warnings:        make([]string, 0),
	}
	app, err := s.app(ctx)
	if errors.Is(err, ErrNoApp) {
		return st, nil
	}
	if err != nil {
		return Status{}, err
	}
	st.AppConfigured = true
	st.App = &app

	var permissions map[string]string
	permissionsErr := json.Unmarshal(app.Permissions, &permissions)
	if permissionsErr != nil || permissions["statuses"] != "write" {
		st.Warnings = append(st.Warnings, "The GitHub App cannot publish commit statuses. Set the Commit statuses repository permission to Read and write.")
	}
	if permissionsErr != nil || permissions["contents"] != "write" {
		st.Warnings = append(st.Warnings, "The GitHub App cannot commit tinycloud.json. Set the Contents repository permission to Read and write on GitHub and approve the update, or copy or download the generated file from the UI.")
	}

	installs, err := s.store.ListInstallations(ctx)
	if err != nil {
		return Status{}, err
	}
	st.InstallationsCount = len(installs)
	if len(installs) == 0 {
		st.Warnings = append(st.Warnings, "The GitHub App is not installed on any account yet.")
	}
	if app.WebhookVerifiedAt == nil {
		st.Warnings = append(st.Warnings, "GitHub has not delivered a webhook yet. Verify the webhook URL and the Cloudflare Access bypass.")
	}

	sources, err := s.store.ListProjectSources(ctx)
	if err != nil {
		return Status{}, err
	}
	st.SourcesCount = len(sources)
	for _, src := range sources {
		if src.Status != "active" {
			name := src.ProjectName
			if name == "" {
				name = src.ProjectID
			}
			st.Warnings = append(st.Warnings, fmt.Sprintf("%s needs attention: %s.", name, src.Status))
		}
	}
	return st, nil
}

func (s *Service) ListAllInstallations(ctx context.Context) ([]Installation, error) {
	return s.store.ListInstallations(ctx)
}

func (s *Service) ListAllSources(ctx context.Context) ([]ProjectSource, error) {
	return s.store.ListProjectSources(ctx)
}

func (s *Service) DomainOptions(ctx context.Context) ([]DomainOption, error) {
	return s.store.ListDomainOptions(ctx)
}

func (s *Service) Configured(ctx context.Context) bool {
	_, err := s.store.GetApp(ctx)
	return err == nil
}

func (s *Service) User(ctx context.Context, userID string) (GitHubUser, error) {
	return s.store.GetGitHubUser(ctx, userID)
}

func (s *Service) AdminOverview(ctx context.Context) (AdminOverview, error) {
	st, err := s.Status(ctx)
	if err != nil {
		return AdminOverview{}, err
	}
	installs, err := s.store.ListInstallations(ctx)
	if err != nil {
		return AdminOverview{}, err
	}
	sources, err := s.store.ListProjectSources(ctx)
	if err != nil {
		return AdminOverview{}, err
	}
	domains, err := s.store.ListDomainOptions(ctx)
	if err != nil {
		return AdminOverview{}, err
	}
	return AdminOverview{Status: st, Domains: domains, Installations: installs, Sources: sources}, nil
}

func (s *Service) CreateManifest(ctx context.Context, params ManifestParams) (ManifestResponse, error) {
	if _, err := s.store.GetApp(ctx); err == nil {
		return ManifestResponse{}, ErrAppExists
	} else if !errors.Is(err, ErrNoApp) {
		return ManifestResponse{}, err
	}
	ownerType := params.OwnerType
	if ownerType == "" {
		ownerType = "User"
	}
	if ownerType != "User" && ownerType != "Organization" {
		return ManifestResponse{}, fmt.Errorf("owner type must be User or Organization")
	}
	ownerLogin := strings.TrimSpace(params.OwnerLogin)
	if ownerType == "Organization" && ownerLogin == "" {
		return ManifestResponse{}, fmt.Errorf("organization login is required")
	}
	name := normalizeAppName(params.AppName, params.PublicURL)
	state := randomState()
	st := ManifestState{
		State:      state,
		UserID:     params.UserID,
		DomainID:   params.DomainID,
		PublicURL:  trimSlash(params.PublicURL),
		OwnerType:  ownerType,
		OwnerLogin: ownerLogin,
		AppName:    name,
		Public:     params.Public,
		ExpiresAt:  time.Now().Add(stateTTL),
	}
	if err := s.store.CreateManifestState(ctx, st); err != nil {
		return ManifestResponse{}, err
	}
	manifest := buildManifest(name, st.PublicURL, params.Public)
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return ManifestResponse{}, err
	}
	actionURL := s.webBase + "/settings/apps/new?state=" + url.QueryEscape(state)
	if ownerType == "Organization" {
		actionURL = s.webBase + "/organizations/" + url.PathEscape(ownerLogin) + "/settings/apps/new?state=" + url.QueryEscape(state)
	}
	return ManifestResponse{ActionURL: actionURL, Manifest: string(raw), State: state}, nil
}

func (s *Service) CompleteManifest(ctx context.Context, code, state string) (App, error) {
	st, err := s.store.ConsumeManifestState(ctx, state)
	if err != nil {
		return App{}, err
	}
	conv, err := s.convertManifest(ctx, code)
	if err != nil {
		return App{}, err
	}
	if conv.ID == 0 || conv.Slug == "" || conv.PEM == "" || conv.WebhookSecret == "" || conv.ClientSecret == "" {
		return App{}, fmt.Errorf("github returned incomplete app credentials")
	}
	ownerType := conv.Owner.Type
	if ownerType == "" {
		ownerType = st.OwnerType
	}
	ownerLogin := conv.Owner.Login
	if ownerLogin == "" {
		ownerLogin = st.OwnerLogin
	}
	clientSecretEnc, err := s.cipher.Encrypt(conv.ClientSecret)
	if err != nil {
		return App{}, err
	}
	webhookSecretEnc, err := s.cipher.Encrypt(conv.WebhookSecret)
	if err != nil {
		return App{}, err
	}
	privateKeyEnc, err := s.cipher.Encrypt(conv.PEM)
	if err != nil {
		return App{}, err
	}
	permissions := conv.Permissions
	if len(permissions) == 0 {
		permissions = map[string]string{"statuses": "write", "contents": "write", "metadata": "read"}
	}
	events := conv.Events
	if len(events) == 0 {
		events = defaultEvents()
	}
	permissionsJSON, _ := json.Marshal(permissions)
	eventsJSON, _ := json.Marshal(events)
	app := App{
		AppID:            conv.ID,
		Slug:             conv.Slug,
		Name:             conv.Name,
		OwnerLogin:       ownerLogin,
		OwnerType:        ownerType,
		DomainID:         st.DomainID,
		PublicURL:        st.PublicURL,
		ClientID:         conv.ClientID,
		Permissions:      permissionsJSON,
		Events:           eventsJSON,
		ClientSecretEnc:  clientSecretEnc,
		WebhookSecretEnc: webhookSecretEnc,
		PrivateKeyEnc:    privateKeyEnc,
	}
	if app.Name == "" {
		app.Name = st.AppName
	}
	if err := s.store.SaveApp(ctx, app); err != nil {
		return App{}, err
	}
	app.clientSecret = conv.ClientSecret
	app.webhookSecret = conv.WebhookSecret
	app.privateKeyPEM = conv.PEM
	return app, nil
}

func (s *Service) ConnectURL(ctx context.Context, userID string) (string, error) {
	app, err := s.app(ctx)
	if err != nil {
		return "", err
	}
	state := randomState()
	if err := s.store.CreateOAuthState(ctx, OAuthState{
		State:     state,
		UserID:    userID,
		ExpiresAt: time.Now().Add(stateTTL),
	}); err != nil {
		return "", err
	}
	return s.webBase + "/apps/" + url.PathEscape(app.Slug) + "/installations/new?state=" + url.QueryEscape(state), nil
}

func (s *Service) CompleteConnect(ctx context.Context, params ConnectParams) (ConnectResult, error) {
	if params.Error != "" {
		return ConnectResult{Status: "cancelled"}, nil
	}
	st, err := s.store.ConsumeOAuthState(ctx, params.State)
	if err != nil {
		return ConnectResult{}, err
	}
	app, err := s.app(ctx)
	if err != nil {
		return ConnectResult{}, err
	}
	if params.SetupAction == "request" {
		return ConnectResult{Status: "request-pending"}, nil
	}
	if params.Code == "" && params.InstallationID == 0 {
		return ConnectResult{}, fmt.Errorf("github callback is missing code and installation_id")
	}

	var userToken string
	if params.Code != "" {
		userToken, err = s.exchangeUserCode(ctx, app, params.Code)
		if err != nil {
			return ConnectResult{}, err
		}
		ghUser, err := s.getUser(ctx, userToken)
		if err != nil {
			return ConnectResult{}, err
		}
		if err := s.store.UpsertGitHubUser(ctx, st.UserID, ghUser.ID, ghUser.Login, ghUser.AvatarURL); err != nil {
			return ConnectResult{}, err
		}
	}

	if params.InstallationID != 0 {
		inst, err := s.getInstallation(ctx, app, params.InstallationID)
		if err != nil {
			return ConnectResult{}, err
		}
		if err := s.store.UpsertInstallation(ctx, inst); err != nil {
			return ConnectResult{}, err
		}
		if err := s.store.LinkUserInstallation(ctx, st.UserID, inst.InstallationID); err != nil {
			return ConnectResult{}, err
		}
	} else if userToken != "" {
		installs, err := s.listUserInstallations(ctx, userToken)
		if err != nil {
			return ConnectResult{}, err
		}
		for _, inst := range installs {
			if err := s.store.UpsertInstallation(ctx, inst); err != nil {
				return ConnectResult{}, err
			}
			if err := s.store.LinkUserInstallation(ctx, st.UserID, inst.InstallationID); err != nil {
				return ConnectResult{}, err
			}
		}
	}
	return ConnectResult{Status: "connected"}, nil
}

func (s *Service) ListUserInstallations(ctx context.Context, userID string) ([]Installation, error) {
	return s.store.ListUserInstallations(ctx, userID)
}

func canWriteContents(app App) bool {
	var permissions map[string]string
	if err := json.Unmarshal(app.Permissions, &permissions); err != nil {
		return false
	}
	return permissions["contents"] == "write"
}

func (s *Service) ListRepos(ctx context.Context, userID string, installationID int64) (RepoList, error) {
	owned, err := s.store.UserOwnsInstallation(ctx, userID, installationID)
	if err != nil {
		return RepoList{}, err
	}
	if !owned {
		return RepoList{}, ErrNotFound
	}
	inst, err := s.store.GetInstallation(ctx, installationID)
	if err != nil {
		return RepoList{}, err
	}
	if !inst.Available() {
		return RepoList{}, ErrInstallationUnavailable
	}
	app, err := s.app(ctx)
	if err != nil {
		return RepoList{}, err
	}
	repos, selection, err := s.listInstallationRepos(ctx, app, installationID)
	if err != nil {
		return RepoList{}, err
	}
	if selection != "" {
		_ = s.store.UpdateInstallationSelection(ctx, installationID, selection)
	}

	cached, err := s.store.ListRepoCache(ctx, installationID)
	if err != nil {
		return RepoList{}, err
	}
	cacheByID := make(map[int64]RepoCache, len(cached))
	for _, c := range cached {
		cacheByID[c.RepoID] = c
	}
	liveIDs := make([]int64, 0, len(repos))
	for _, r := range repos {
		liveIDs = append(liveIDs, r.RepoID)
	}
	if err := s.store.DeleteRepoCacheExcept(ctx, installationID, liveIDs); err != nil {
		return RepoList{}, err
	}

	stale := make([]Repo, 0)
	for _, r := range repos {
		c, ok := cacheByID[r.RepoID]
		if !ok || repoCacheStale(c, time.Now()) {
			stale = append(stale, r)
		}
	}
	if len(stale) > 0 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 10)
		var mu sync.Mutex
		var firstErr error
		for _, r := range stale {
			r := r
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				owner, repoName, ok := splitRepo(r.FullName)
				if !ok {
					return
				}
				cfg, err := s.getRepoConfig(ctx, app, installationID, owner, repoName, r.DefaultBranch)
				if err != nil {
					mu.Lock()
					if firstErr == nil && errors.Is(err, ErrRateLimited) {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				c := RepoCache{
					InstallationID: installationID,
					RepoID:         r.RepoID,
					FullName:       r.FullName,
					DefaultBranch:  r.DefaultBranch,
					Private:        r.Private,
					HasJSON:        cfg.Found,
					Config:         cfg.Config,
					ConfigSHA:      cfg.SHA,
					CheckedAt:      time.Now(),
				}
				if err := s.store.UpsertRepoCache(ctx, c); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				mu.Lock()
				cacheByID[r.RepoID] = c
				mu.Unlock()
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return RepoList{}, firstErr
		}
	}

	out := make([]Repo, 0, len(repos))
	for _, r := range repos {
		repo := Repo{
			RepoID:        r.RepoID,
			FullName:      r.FullName,
			Private:       r.Private,
			DefaultBranch: r.DefaultBranch,
			ConfigStatus:  RepoConfigMissing,
		}
		if c, ok := cacheByID[r.RepoID]; ok && c.HasJSON {
			if repoConfigUsable(c.Config) {
				repo.ConfigStatus = RepoConfigReady
				repo.Config = c.Config
			} else {
				repo.ConfigStatus = RepoConfigInvalid
			}
		}
		out = append(out, repo)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].FullName) < strings.ToLower(out[j].FullName)
	})
	return RepoList{Repositories: out, CanWriteContents: canWriteContents(app)}, nil
}

// repoCacheStale reports whether a cached config check must be repeated.
// Entries with a usable config keep the long TTL; missing or unusable configs
// are rechecked sooner so a newly added tinycloud.json appears quickly.
func repoCacheStale(c RepoCache, now time.Time) bool {
	freshFor := configFreshFor
	if !c.HasJSON || !repoConfigUsable(c.Config) {
		freshFor = configMissingFreshFor
	}
	return now.Sub(c.CheckedAt) >= freshFor
}

func repoConfigUsable(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var object map[string]any
	return json.Unmarshal(raw, &object) == nil && object != nil
}

func (s *Service) ListBranches(ctx context.Context, userID string, installationID int64, owner, repo string) ([]Branch, error) {
	if !repoPartRegex.MatchString(owner) || !repoPartRegex.MatchString(repo) {
		return nil, ErrNotFound
	}
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	if installationID == 0 {
		installs, err := s.store.ListUserInstallations(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, inst := range installs {
			if !inst.Available() {
				continue
			}
			branches, err := s.listBranches(ctx, app, inst.InstallationID, owner, repo)
			if err == nil {
				return branches, nil
			}
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		return nil, ErrNotFound
	}
	owned, err := s.store.UserOwnsInstallation(ctx, userID, installationID)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, ErrNotFound
	}
	inst, err := s.store.GetInstallation(ctx, installationID)
	if err != nil {
		return nil, err
	}
	if !inst.Available() {
		return nil, ErrInstallationUnavailable
	}
	return s.listBranches(ctx, app, installationID, owner, repo)
}

func (s *Service) LinkProject(ctx context.Context, projectID, userID string, installationID int64, repoFullName, branch string) (ProjectSource, error) {
	owner, repoName, ok := splitRepo(repoFullName)
	if !ok {
		return ProjectSource{}, fmt.Errorf("invalid repository")
	}
	branch = strings.TrimSpace(branch)
	if branch == "" || len(branch) > 255 {
		return ProjectSource{}, fmt.Errorf("invalid branch")
	}
	owned, err := s.store.UserOwnsInstallation(ctx, userID, installationID)
	if err != nil {
		return ProjectSource{}, err
	}
	if !owned {
		return ProjectSource{}, ErrNotFound
	}
	inst, err := s.store.GetInstallation(ctx, installationID)
	if err != nil {
		return ProjectSource{}, err
	}
	if !inst.Available() {
		return ProjectSource{}, ErrInstallationUnavailable
	}
	app, err := s.app(ctx)
	if err != nil {
		return ProjectSource{}, err
	}
	meta, err := s.getRepo(ctx, app, installationID, owner, repoName)
	if err != nil {
		return ProjectSource{}, err
	}
	if meta.ID == 0 || meta.FullName == "" {
		return ProjectSource{}, ErrNotFound
	}
	cfg, err := s.getRepoConfig(ctx, app, installationID, owner, repoName, branch)
	if err != nil {
		return ProjectSource{}, err
	}
	if !cfg.Found || len(cfg.Config) == 0 {
		return ProjectSource{}, ErrConfigMissing
	}

	existing, err := s.store.ProjectSource(ctx, projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return ProjectSource{}, err
	}
	sameSource := err == nil && existing.RepoID == meta.ID && existing.Branch == branch
	if sameSource && existing.Status == "active" && existing.ConfigSHA == cfg.SHA {
		return existing, nil
	}
	duplicate, err := s.store.SourceExistsForRepoBranch(ctx, meta.ID, branch, projectID)
	if err != nil {
		return ProjectSource{}, err
	}
	if duplicate {
		return ProjectSource{}, ErrConflict
	}
	src := ProjectSource{
		ProjectID:      projectID,
		InstallationID: installationID,
		RepoID:         meta.ID,
		Repo:           meta.FullName,
		Branch:         branch,
		Status:         "active",
		Config:         cfg.Config,
		ConfigSHA:      cfg.SHA,
		CreatedBy:      &userID,
	}
	if sameSource && existing.CreatedBy != nil {
		src.CreatedBy = existing.CreatedBy
	}
	if err := s.store.UpsertProjectSource(ctx, src); err != nil {
		return ProjectSource{}, err
	}
	return s.store.ProjectSource(ctx, projectID)
}

func (s *Service) ProjectSource(ctx context.Context, projectID string) (ProjectSource, error) {
	return s.store.ProjectSource(ctx, projectID)
}

func (s *Service) UnlinkProject(ctx context.Context, projectID string) error {
	return s.store.DeleteProjectSource(ctx, projectID)
}

func (s *Service) SyncInstallations(ctx context.Context) ([]Installation, error) {
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	installs, err := s.listAppInstallations(ctx, app)
	if err != nil {
		return nil, err
	}
	for _, inst := range installs {
		if err := s.store.UpsertInstallation(ctx, inst); err != nil {
			return nil, err
		}
	}
	return s.store.ListInstallations(ctx)
}

func (s *Service) DeleteApp(ctx context.Context) error {
	return s.store.DeleteApp(ctx)
}

func (s *Service) AccountsForUser(ctx context.Context, userID string) ([]UserAccount, error) {
	installs, err := s.store.ListUserInstallations(ctx, userID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(installs))
	out := make([]UserAccount, 0, len(installs))
	for _, inst := range installs {
		if inst.AccountLogin == "" || seen[inst.AccountLogin] {
			continue
		}
		seen[inst.AccountLogin] = true
		out = append(out, UserAccount{Login: inst.AccountLogin, Type: inst.AccountType})
	}
	return out, nil
}

func (s *Service) IsCanonicalDomain(ctx context.Context, domainID string) (bool, error) {
	return s.store.IsCanonicalDomain(ctx, domainID)
}

func verifySignature(secret string, body []byte, signature string) bool {
	if secret == "" || signature == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}

func randomState() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func splitRepo(fullName string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(fullName), "/", 2)
	if len(parts) != 2 || !repoPartRegex.MatchString(parts[0]) || !repoPartRegex.MatchString(parts[1]) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func normalizeAppName(raw, publicURL string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		host := "instance"
		if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
		name = "TinyCloud " + strings.ReplaceAll(host, ".", "-")
	}
	if len(name) > 34 {
		name = name[:34]
	}
	return name
}

type hookAttributes struct {
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

type appManifest struct {
	Name                  string            `json:"name"`
	URL                   string            `json:"url"`
	Description           string            `json:"description"`
	HookAttributes        hookAttributes    `json:"hook_attributes"`
	RedirectURL           string            `json:"redirect_url"`
	CallbackURLs          []string          `json:"callback_urls"`
	Public                bool              `json:"public"`
	DefaultPermissions    map[string]string `json:"default_permissions"`
	DefaultEvents         []string          `json:"default_events"`
	RequestOAuthOnInstall bool              `json:"request_oauth_on_install"`
}

func defaultEvents() []string {
	// GitHub sends installation, installation_repositories and
	// installation_target to every App automatically. Listing them in the
	// manifest makes GitHub reject the configuration as unsupported.
	return []string{
		"repository",
		"push",
	}
}

func buildManifest(name, publicURL string, public bool) appManifest {
	base := trimSlash(publicURL)
	return appManifest{
		Name:        name,
		URL:         base + "/admin/github",
		Description: "GitHub repository links and commit checks for TinyCloud projects",
		HookAttributes: hookAttributes{
			URL:    base + "/api/webhooks/github",
			Active: true,
		},
		RedirectURL:           base + "/api/github/manifest/callback",
		CallbackURLs:          []string{base + "/api/github/callback"},
		Public:                public,
		DefaultPermissions:    map[string]string{"statuses": "write", "contents": "write", "metadata": "read"},
		DefaultEvents:         defaultEvents(),
		RequestOAuthOnInstall: true,
	}
}

// Webhook handling

type webhookPayload struct {
	Action              string               `json:"action"`
	Installation        *installationPayload `json:"installation"`
	Repositories        []repoRef            `json:"repositories"`
	RepositoriesAdded   []repoRef            `json:"repositories_added"`
	RepositoriesRemoved []repoRef            `json:"repositories_removed"`
	Repository          *repoRef             `json:"repository"`
	Ref                 string               `json:"ref"`
	After               string               `json:"after"`
	HeadCommit          *hookCommit          `json:"head_commit"`
	Commits             []hookCommit         `json:"commits"`
}

type hookCommit struct {
	Added    []string `json:"added"`
	Modified []string `json:"modified"`
	Removed  []string `json:"removed"`
}

// touchesConfigFile reports whether any commit in a push payload added,
// modified or removed the root tinycloud.json.
func (p webhookPayload) touchesConfigFile() bool {
	commits := make([]hookCommit, 0, len(p.Commits)+1)
	commits = append(commits, p.Commits...)
	if p.HeadCommit != nil {
		commits = append(commits, *p.HeadCommit)
	}
	for _, commit := range commits {
		for _, files := range [][]string{commit.Added, commit.Modified, commit.Removed} {
			for _, file := range files {
				if file == "tinycloud.json" {
					return true
				}
			}
		}
	}
	return false
}

type repoRef struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}

// WebhookResult tells the HTTP handler whether a delivery still needs work.
// Push deliveries stay pending until the deployment is queued, so a failed
// enqueue can be retried by GitHub instead of being lost.
type WebhookResult struct {
	DeliveryID string
	Duplicate  bool
	Pending    bool
}

func (s *Service) HandleWebhook(ctx context.Context, event, deliveryID, signature string, body []byte) (WebhookResult, error) {
	app, err := s.app(ctx)
	if err != nil {
		return WebhookResult{}, err
	}
	if !verifySignature(app.webhookSecret, body, signature) {
		return WebhookResult{}, ErrInvalidSignature
	}
	var payload webhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return WebhookResult{}, fmt.Errorf("decode webhook: %w", err)
	}
	delivery := Delivery{
		DeliveryID: deliveryID,
		Event:      event,
		Action:     payload.Action,
		Ref:        payload.Ref,
		AfterSHA:   payload.After,
		Status:     "received",
	}
	if payload.Installation != nil {
		delivery.InstallationID = payload.Installation.ID
	}
	if payload.Repository != nil {
		delivery.RepoID = payload.Repository.ID
	}
	inserted, err := s.store.RecordDelivery(ctx, delivery)
	if err != nil {
		return WebhookResult{}, err
	}
	if !inserted {
		return WebhookResult{DeliveryID: deliveryID, Duplicate: true}, nil
	}
	// GitHub's initial ping can arrive before the manifest callback has stored
	// the app, so waiting only for "ping" leaves the UI stuck on "waiting for
	// the first delivery" even when later events arrive. Any valid signed
	// delivery proves the endpoint works.
	if err := s.store.MarkWebhookVerified(ctx); err != nil {
		s.logger.Warn("mark github webhook verified failed", "error", err)
	}
	if err := s.processWebhook(ctx, event, payload); err != nil {
		_ = s.store.DeleteDelivery(ctx, deliveryID)
		return WebhookResult{}, err
	}
	if event == "push" && payload.Repository != nil && strings.HasPrefix(payload.Ref, "refs/heads/") {
		// The handler completes the delivery after queueing the deployment.
		return WebhookResult{DeliveryID: deliveryID, Pending: true}, nil
	}
	if err := s.store.SetDeliveryStatus(ctx, deliveryID, "processed"); err != nil {
		return WebhookResult{}, err
	}
	return WebhookResult{DeliveryID: deliveryID}, nil
}

// CompleteDelivery marks a webhook delivery as fully processed.
func (s *Service) CompleteDelivery(ctx context.Context, deliveryID string) error {
	return s.store.SetDeliveryStatus(ctx, deliveryID, "processed")
}

// AbandonDelivery removes a delivery that could not be processed so GitHub
// can retry it.
func (s *Service) AbandonDelivery(ctx context.Context, deliveryID string) error {
	return s.store.DeleteDelivery(ctx, deliveryID)
}

func (s *Service) processWebhook(ctx context.Context, event string, payload webhookPayload) error {
	switch event {
	case "ping":
		return s.store.MarkWebhookVerified(ctx)
	case "installation":
		if payload.Installation == nil {
			return nil
		}
		inst := payload.Installation.installation()
		switch payload.Action {
		case "deleted":
			if err := s.store.MarkInstallationDeleted(ctx, inst.InstallationID); err != nil {
				return err
			}
			return s.store.UpdateSourceStatus(ctx, inst.InstallationID, "suspended_install", nil)
		case "suspend":
			if err := s.store.SetInstallationSuspended(ctx, inst.InstallationID, true); err != nil {
				return err
			}
			return s.store.UpdateSourceStatus(ctx, inst.InstallationID, "suspended_install", nil)
		case "unsuspend":
			if err := s.store.SetInstallationSuspended(ctx, inst.InstallationID, false); err != nil {
				return err
			}
			return s.store.UpdateSourceStatus(ctx, inst.InstallationID, "active", nil)
		default:
			return s.store.UpsertInstallation(ctx, inst)
		}
	case "installation_repositories":
		if payload.Installation == nil {
			return nil
		}
		inst := payload.Installation.installation()
		if err := s.store.UpsertInstallation(ctx, inst); err != nil {
			return err
		}
		if len(payload.RepositoriesRemoved) > 0 {
			ids := make([]int64, 0, len(payload.RepositoriesRemoved))
			for _, r := range payload.RepositoriesRemoved {
				ids = append(ids, r.ID)
			}
			if err := s.store.UpdateSourceStatus(ctx, inst.InstallationID, "repo_removed", ids); err != nil {
				return err
			}
		}
		if len(payload.RepositoriesAdded) > 0 {
			ids := make([]int64, 0, len(payload.RepositoriesAdded))
			for _, r := range payload.RepositoriesAdded {
				ids = append(ids, r.ID)
			}
			if err := s.store.UpdateSourceStatus(ctx, inst.InstallationID, "active", ids); err != nil {
				return err
			}
		}
		return nil
	case "repository":
		if payload.Repository == nil {
			return nil
		}
		switch payload.Action {
		case "renamed", "transferred":
			if err := s.store.UpdateSourceRepoName(ctx, payload.Repository.ID, payload.Repository.FullName); err != nil {
				return err
			}
			return s.store.DeleteRepoCacheByRepo(ctx, payload.Repository.ID)
		case "deleted":
			if payload.Installation != nil {
				return s.store.UpdateSourceStatus(ctx, payload.Installation.ID, "repo_removed", []int64{payload.Repository.ID})
			}
			return s.store.UpdateSourceStatusByRepo(ctx, payload.Repository.ID, "repo_removed")
		}
	case "push":
		if payload.Repository != nil && strings.HasPrefix(payload.Ref, "refs/heads/") {
			branch := strings.TrimPrefix(payload.Ref, "refs/heads/")
			if err := s.store.TouchSource(ctx, payload.Repository.ID, branch); err != nil {
				return err
			}
			if payload.touchesConfigFile() {
				// Drop the cached config check so the next repository
				// listing rechecks this repo against GitHub right away.
				return s.store.DeleteRepoCacheByRepo(ctx, payload.Repository.ID)
			}
		}
	}
	return nil
}
