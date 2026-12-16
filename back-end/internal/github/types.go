package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"tinycloud/backend/internal/projectconfig"
)

var (
	ErrNoApp                   = errors.New("github app is not configured")
	ErrAppExists               = errors.New("github app already exists")
	ErrInvalidState            = errors.New("invalid or expired state")
	ErrInvalidSignature        = errors.New("invalid webhook signature")
	ErrNotFound                = errors.New("not found")
	ErrConflict                = errors.New("conflict")
	ErrInstallationUnavailable = errors.New("installation unavailable")
	ErrConfigMissing           = errors.New("tinycloud.json is missing or invalid")
	ErrConfigInvalid           = errors.New("tinycloud.json is invalid")
	ErrConfigExists            = errors.New("tinycloud.json already exists on this branch")
	ErrComposeMissing          = errors.New("no Compose file was found at the repository root (compose.yaml, compose.yml, docker-compose.yml, docker-compose.yaml)")
	ErrComposeInvalid          = errors.New("compose file is invalid")
	ErrContentsWriteRequired   = errors.New("the GitHub App needs Contents: Read and write permission")
	ErrCommitRejected          = errors.New("github rejected the commit")
	ErrRateLimited             = errors.New("github rate limit reached")
	ErrChecksNotImplemented    = errors.New("checks are not implemented yet")
	ErrSourceInactive          = errors.New("repository source is not active")
	ErrSourceMissing           = errors.New("repository source is not linked")
)

const (
	RepoConfigReady   = "ready"
	RepoConfigMissing = "missing_config"
	RepoConfigInvalid = "invalid_config"
)

// ConfigValidationError carries the field-level validation result when a
// commit is rejected because tinycloud.json is invalid for the Compose file.
type ConfigValidationError struct {
	Result projectconfig.ValidationResult
}

func (e *ConfigValidationError) Error() string {
	if len(e.Result.Errors) == 0 {
		return ErrConfigInvalid.Error()
	}
	first := e.Result.Errors[0]
	if first.Path != "" {
		return fmt.Sprintf("%s: %s: %s", ErrConfigInvalid, first.Path, first.Message)
	}
	return fmt.Sprintf("%s: %s", ErrConfigInvalid, first.Message)
}

func (e *ConfigValidationError) Unwrap() error {
	return ErrConfigInvalid
}

// CommitRejectedError carries an actionable GitHub error message while still
// matching ErrCommitRejected with errors.Is.
type CommitRejectedError struct {
	Message string
}

func (e *CommitRejectedError) Error() string {
	if e.Message == "" {
		return ErrCommitRejected.Error()
	}
	return fmt.Sprintf("%s: %s", ErrCommitRejected, e.Message)
}

func (e *CommitRejectedError) Unwrap() error {
	return ErrCommitRejected
}

// App is the singleton GitHub App created through the manifest flow. Encrypted
// fields are never serialized; the service decrypts them into unexported
// fields only while handling a request.
type App struct {
	AppID             int64           `json:"app_id"`
	Slug              string          `json:"slug"`
	Name              string          `json:"name"`
	OwnerLogin        string          `json:"owner_login"`
	OwnerType         string          `json:"owner_type"`
	DomainID          string          `json:"domain_id"`
	PublicURL         string          `json:"public_url"`
	ClientID          string          `json:"client_id"`
	Permissions       json.RawMessage `json:"permissions,omitempty"`
	Events            json.RawMessage `json:"events,omitempty"`
	WebhookVerifiedAt *time.Time      `json:"webhook_verified_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`

	ClientSecretEnc  []byte `json:"-"`
	WebhookSecretEnc []byte `json:"-"`
	PrivateKeyEnc    []byte `json:"-"`

	clientSecret  string
	webhookSecret string
	privateKeyPEM string
}

func (a App) WebhookURL() string {
	return trimSlash(a.PublicURL) + "/api/webhooks/github"
}

func (a App) ManifestCallbackURL() string {
	return trimSlash(a.PublicURL) + "/api/github/manifest/callback"
}

func (a App) ConnectCallbackURL() string {
	return trimSlash(a.PublicURL) + "/api/github/callback"
}

type ManifestState struct {
	State      string
	UserID     string
	DomainID   string
	PublicURL  string
	OwnerType  string
	OwnerLogin string
	AppName    string
	Public     bool
	ExpiresAt  time.Time
}

type OAuthState struct {
	State     string
	UserID    string
	ExpiresAt time.Time
}

type Installation struct {
	InstallationID      int64      `json:"installation_id"`
	AccountGitHubID     int64      `json:"account_github_id"`
	AccountLogin        string     `json:"account_login"`
	AccountType         string     `json:"account_type"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at,omitempty"`
	DeletedAt           *time.Time `json:"deleted_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (i Installation) Available() bool {
	return i.DeletedAt == nil && i.SuspendedAt == nil
}

type GitHubUser struct {
	UserID       string    `json:"user_id"`
	GitHubUserID int64     `json:"github_user_id"`
	Login        string    `json:"login"`
	AvatarURL    string    `json:"avatar_url"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type UserAccount struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

type Repo struct {
	RepoID        int64           `json:"repo_id"`
	FullName      string          `json:"full_name"`
	Private       bool            `json:"private"`
	DefaultBranch string          `json:"default_branch"`
	ConfigStatus  string          `json:"config_status"`
	Config        json.RawMessage `json:"config,omitempty"`
}

type RepoList struct {
	Repositories     []Repo `json:"repositories"`
	CanWriteContents bool   `json:"can_write_contents"`
}

type ConfigCommitResult struct {
	Source    ProjectSource `json:"source"`
	CommitSHA string        `json:"commit_sha"`
}

type Branch struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
}

type ProjectSource struct {
	ProjectID      string          `json:"project_id"`
	ProjectName    string          `json:"project_name,omitempty"`
	InstallationID int64           `json:"installation_id"`
	RepoID         int64           `json:"github_repo_id"`
	Repo           string          `json:"repo"`
	Branch         string          `json:"branch"`
	Status         string          `json:"status"`
	Config         json.RawMessage `json:"config,omitempty"`
	ConfigSHA      string          `json:"config_sha,omitempty"`
	CreatedBy      *string         `json:"created_by"`
	LastCheckedAt  *time.Time      `json:"last_checked_at,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type Status struct {
	DomainAvailable    bool     `json:"domain_available"`
	AppConfigured      bool     `json:"app_configured"`
	App                *App     `json:"app,omitempty"`
	InstallationsCount int      `json:"installations_count"`
	SourcesCount       int      `json:"sources_count"`
	Warnings           []string `json:"warnings"`
}

type AdminOverview struct {
	Status        Status          `json:"status"`
	Domains       []DomainOption  `json:"domains"`
	Installations []Installation  `json:"installations"`
	Sources       []ProjectSource `json:"sources"`
}

type ManifestResponse struct {
	ActionURL string `json:"action_url"`
	Manifest  string `json:"manifest"`
	State     string `json:"state"`
}

type ManifestParams struct {
	UserID     string
	DomainID   string
	PublicURL  string
	OwnerType  string
	OwnerLogin string
	AppName    string
	Public     bool
}

type ConnectParams struct {
	Code           string
	State          string
	InstallationID int64
	SetupAction    string
	Error          string
}

type ConnectResult struct {
	Status string // connected, request-pending, cancelled
}

type RepoConfig struct {
	Found  bool
	Config json.RawMessage
	SHA    string
}

type cachedToken struct {
	Token     string
	ExpiresAt time.Time
}

type Delivery struct {
	DeliveryID     string
	Event          string
	Action         string
	InstallationID int64
	RepoID         int64
	Ref            string
	AfterSHA       string
	Status         string
}

func trimSlash(value string) string {
	for len(value) > 0 && value[len(value)-1] == '/' {
		value = value[:len(value)-1]
	}
	return value
}
