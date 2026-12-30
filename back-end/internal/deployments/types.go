package deployments

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrNotFound          = errors.New("deployment not found")
	ErrSourceMissing     = errors.New("project source is not linked")
	ErrSourceInactive    = errors.New("project source is not active")
	ErrNotPending        = errors.New("deployment is not pending")
	ErrNotAwaiting       = errors.New("deployment is not awaiting confirmation")
	ErrConfirmation      = errors.New("deployment confirmation is invalid")
	ErrDuplicate         = errors.New("deployment already exists for this delivery or commit")
	ErrCancelRequested   = errors.New("deployment cancellation was requested")
	ErrCommandCancelled  = errors.New("runtime command cancellation was requested")
	ErrConflict          = errors.New("deployment conflict")
	ErrEnvNameInvalid    = errors.New("invalid environment variable name")
	ErrEnvValueTooLarge  = errors.New("environment value is too large")
	ErrLeaseLost         = errors.New("deployment lease was lost")
	ErrProjectNotFound   = errors.New("project not found")
	ErrDeploymentRunning = errors.New("a deployment is already running")
	ErrProjectPaused     = errors.New("project is paused")
	ErrAlreadyPaused     = errors.New("project is already paused")
	ErrNotPaused         = errors.New("project is not paused")
	ErrCommandInProgress = errors.New("another runtime command is already in progress")
)

type Status string

const (
	StatusQueued               Status = "queued"
	StatusRunning              Status = "running"
	StatusAwaitingConfirmation Status = "awaiting_confirmation"
	StatusSucceeded            Status = "succeeded"
	StatusFailed               Status = "failed"
	StatusCancelled            Status = "cancelled"
)

type Phase string

const (
	PhaseQueued   Phase = "queued"
	PhaseFetch    Phase = "fetch"
	PhaseValidate Phase = "validate"
	PhasePlan     Phase = "plan"
	PhaseBuild    Phase = "build"
	PhaseApply    Phase = "apply"
	PhaseVerify   Phase = "verify"
	PhaseRoutes   Phase = "routes"
	PhaseFinalize Phase = "finalize"
	PhaseRollback Phase = "rollback"
)

type ChangeSeverity string

const (
	ChangeSafe    ChangeSeverity = "safe"
	ChangeConfirm ChangeSeverity = "confirm"
	ChangeBlocked ChangeSeverity = "blocked"
)

type Change struct {
	Severity ChangeSeverity `json:"severity"`
	Code     string         `json:"code"`
	Path     string         `json:"path"`
	Message  string         `json:"message"`
	From     string         `json:"from,omitempty"`
	To       string         `json:"to,omitempty"`
}

type ChangeCounts struct {
	Safe    int `json:"safe"`
	Confirm int `json:"confirm"`
	Blocked int `json:"blocked"`
}

type ChangePlan struct {
	BaselineID           string       `json:"baseline_id,omitempty"`
	BaselineSHA          string       `json:"baseline_sha,omitempty"`
	Changes              []Change     `json:"changes"`
	Counts               ChangeCounts `json:"change_counts"`
	Blocked              bool         `json:"blocked"`
	RequiresConfirmation bool         `json:"requires_confirmation"`
	Notes                []string     `json:"notes,omitempty"`
}

func (p ChangePlan) Normalize() ChangePlan {
	if p.Changes == nil {
		p.Changes = []Change{}
	}
	if p.Notes == nil {
		p.Notes = []string{}
	}
	p.Counts = ChangeCounts{}
	for _, change := range p.Changes {
		switch change.Severity {
		case ChangeSafe:
			p.Counts.Safe++
		case ChangeConfirm:
			p.Counts.Confirm++
		case ChangeBlocked:
			p.Counts.Blocked++
		}
	}
	p.Blocked = p.Counts.Blocked > 0
	p.RequiresConfirmation = p.Counts.Confirm > 0
	return p
}

type Deployment struct {
	ID               string          `json:"id"`
	ProjectID        string          `json:"project_id"`
	ProjectSlug      string          `json:"project_slug"`
	ProjectName      string          `json:"project_name"`
	RepoFullName     string          `json:"repo_full_name"`
	Branch           string          `json:"branch"`
	CommitSHA        string          `json:"commit_sha"`
	CommitMessage    string          `json:"commit_message"`
	Trigger          string          `json:"trigger"`
	Status           Status          `json:"status"`
	Phase            Phase           `json:"phase"`
	BaseDeploymentID *string         `json:"base_deployment_id,omitempty"`
	RollbackOf       *string         `json:"rollback_of,omitempty"`
	ConfigJSON       json.RawMessage `json:"config,omitempty"`
	ComposeJSON      json.RawMessage `json:"compose,omitempty"`
	ComposeDigest    string          `json:"compose_digest,omitempty"`
	ChangePlan       json.RawMessage `json:"change_plan,omitempty"`
	ConfirmationHash string          `json:"-"`
	ConfirmedBy      *string         `json:"confirmed_by,omitempty"`
	ConfirmedAt      *time.Time      `json:"confirmed_at,omitempty"`
	ImageDigests     json.RawMessage `json:"image_digests,omitempty"`
	EnvRevision      string          `json:"env_revision,omitempty"`
	RouteSet         json.RawMessage `json:"routes,omitempty"`
	RequestedBy      *string         `json:"requested_by,omitempty"`
	LeaseOwner       string          `json:"-"`
	LeaseExpiresAt   *time.Time      `json:"-"`
	HeartbeatAt      *time.Time      `json:"-"`
	CancelRequested  bool            `json:"cancel_requested"`
	Error            string          `json:"error,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	StartedAt        *time.Time      `json:"started_at,omitempty"`
	FinishedAt       *time.Time      `json:"finished_at,omitempty"`
}

func (d Deployment) HasConfig() bool {
	return len(d.ConfigJSON) > 0 && string(d.ConfigJSON) != "null"
}

func (d Deployment) HasCompose() bool {
	return len(d.ComposeJSON) > 0 && string(d.ComposeJSON) != "null"
}

type Event struct {
	ID           int64           `json:"id"`
	DeploymentID string          `json:"deployment_id"`
	Level        string          `json:"level"`
	Phase        string          `json:"phase"`
	Message      string          `json:"message"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

type EnvVar struct {
	Name      string    `json:"name"`
	Revision  string    `json:"revision"`
	UpdatedBy *string   `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type EnvBundle struct {
	ProjectID string            `json:"project_id"`
	Revision  string            `json:"revision"`
	Values    map[string]string `json:"values"`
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

type EnqueueParams struct {
	ProjectID     string
	CommitSHA     string
	CommitMessage string
	Trigger       string
	RequestedBy   *string
	RepoFullName  string
	Branch        string
	RollbackOf    *string
	// DeliveryID is the GitHub webhook delivery that produced this push. It
	// makes enqueueing idempotent when GitHub retries a delivery.
	DeliveryID string
}

type LeaseOptions struct {
	Owner string
	TTL   time.Duration
}

type ProjectStats struct {
	ProjectID string         `json:"project_id"`
	Latest    []ContainerRow `json:"latest"`
}

type ContainerRow struct {
	SampledAt     time.Time `json:"sampled_at"`
	ContainerID   string    `json:"container_id"`
	ContainerName string    `json:"container_name"`
	Service       string    `json:"service"`
	DeploymentID  *string   `json:"deployment_id,omitempty"`
	CPUPercent    float64   `json:"cpu_pct"`
	MemUsedBytes  int64     `json:"mem_used_bytes"`
	MemLimitBytes int64     `json:"mem_limit_bytes"`
	NetRXBytes    int64     `json:"net_rx_bytes"`
	NetTXBytes    int64     `json:"net_tx_bytes"`
	PIDs          int       `json:"pids"`
	Status        string    `json:"status"`
	Health        string    `json:"health"`
	RestartCount  int       `json:"restart_count"`
	Scope         string    `json:"scope,omitempty"`
}

type ContainerSample struct {
	SampledAt     time.Time
	ContainerID   string
	ProjectID     *string
	DeploymentID  *string
	Service       string
	ContainerName string
	CPUPercent    float64
	MemUsedBytes  int64
	MemLimitBytes int64
	NetRXBytes    int64
	NetTXBytes    int64
	PIDs          int
	Status        string
	Health        string
	RestartCount  int
	Scope         string
}

type VolumeSample struct {
	SampledAt  time.Time
	Scope      string
	ProjectID  *string
	Owner      string
	VolumeName string
	Bytes      int64
}

type VolumeRow struct {
	SampledAt time.Time `json:"sampled_at"`
	Bytes     int64     `json:"bytes"`
	Volumes   int       `json:"volumes"`
}

type InfraVolumeUsage struct {
	Bytes   int64 `json:"bytes"`
	Volumes int   `json:"volumes"`
}

type ProjectUsage struct {
	ProjectID    string  `json:"project_id"`
	ProjectName  string  `json:"project_name"`
	ProjectSlug  string  `json:"project_slug"`
	CPUPercent   float64 `json:"cpu_pct"`
	MemUsedBytes int64   `json:"mem_used_bytes"`
	VolumeBytes  int64   `json:"volume_bytes"`
	Containers   int     `json:"containers"`
	Running      int     `json:"running"`
}

type DailyInfraUsage struct {
	Day          time.Time `json:"day"`
	Service      string    `json:"service"`
	AvgCPUPct    float64   `json:"avg_cpu_pct"`
	MaxCPUPct    float64   `json:"max_cpu_pct"`
	AvgMemUsedMB float64   `json:"avg_mem_used_mb"`
	MaxMemUsedMB float64   `json:"max_mem_used_mb"`
	Samples      int       `json:"samples"`
}

type DailyProjectUsage struct {
	Day            time.Time `json:"day"`
	ProjectID      string    `json:"project_id"`
	ProjectName    string    `json:"project_name"`
	ProjectSlug    string    `json:"project_slug"`
	AvgCPUPct      float64   `json:"avg_cpu_pct"`
	MaxCPUPct      float64   `json:"max_cpu_pct"`
	AvgMemUsedMB   float64   `json:"avg_mem_used_mb"`
	MaxMemUsedMB   float64   `json:"max_mem_used_mb"`
	AvgVolumeBytes float64   `json:"avg_volume_bytes"`
	MaxVolumeBytes float64   `json:"max_volume_bytes"`
	Samples        int       `json:"samples"`
}

type ConnectorStatus struct {
	Running   bool       `json:"running"`
	State     string     `json:"state,omitempty"`
	Error     string     `json:"error,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
}
