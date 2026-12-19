package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"tinycloud/backend/internal/deployments"
)

type PipelineConfig struct {
	DeployerID       string
	API              *InternalClient
	IngressNetwork   string
	CloudflaredImage string
	WorkDir          string
	LeaseTTL         time.Duration
	HeartbeatEvery   time.Duration
	PollInterval     time.Duration
	StatsInterval    time.Duration
	VolumeInterval   time.Duration
	RetentionDays    int
	LogRetentionDays int
	Probe            bool
}

type Pipeline struct {
	cfg    PipelineConfig
	store  *deployments.Store
	docker *Docker
	git    *GitClient
	logger *slog.Logger
	probe  *http.Client

	mu         sync.Mutex
	currentID  string
	logMu      sync.Mutex
	logStreams map[string]*containerLogStream
}

func NewPipeline(cfg PipelineConfig, store *deployments.Store, logger *slog.Logger) *Pipeline {
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 2 * time.Minute
	}
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = 20 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	if cfg.StatsInterval <= 0 {
		cfg.StatsInterval = 30 * time.Second
	}
	if cfg.VolumeInterval <= 0 {
		cfg.VolumeInterval = 5 * time.Minute
	}
	if cfg.RetentionDays <= 0 {
		cfg.RetentionDays = 90
	}
	if cfg.LogRetentionDays <= 0 {
		cfg.LogRetentionDays = 14
	}
	if cfg.IngressNetwork == "" {
		cfg.IngressNetwork = "tinycloud-ingress"
	}
	if cfg.CloudflaredImage == "" {
		cfg.CloudflaredImage = "cloudflare/cloudflared:2026.10.3"
	}
	if cfg.WorkDir == "" {
		cfg.WorkDir = "/tmp"
	}
	return &Pipeline{
		cfg:        cfg,
		store:      store,
		docker:     &Docker{Runner: ExecRunner{Env: dockerEnv()}},
		git:        &GitClient{Runner: ExecRunner{}, BaseDir: cfg.WorkDir},
		logger:     logger,
		probe:      &http.Client{Timeout: 5 * time.Second},
		logStreams: make(map[string]*containerLogStream),
	}
}

func (p *Pipeline) Run(ctx context.Context) {
	go p.deployerHeartbeat(ctx)
	go p.statsLoop(ctx)
	go p.volumeLoop(ctx)
	go p.connectorLoop(ctx)
	go p.commandLoop(ctx)
	go p.logLoop(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		p.reclaimExpired(ctx)
		deployment, err := p.store.LeaseNext(ctx, deployments.LeaseOptions{
			Owner: p.cfg.DeployerID,
			TTL:   p.cfg.LeaseTTL,
		})
		if err != nil {
			if !errors.Is(err, deployments.ErrNotFound) {
				p.logger.Error("lease deployment failed", "error", err)
			}
			if !sleep(ctx, p.cfg.PollInterval) {
				return
			}
			continue
		}
		p.setCurrent(deployment.ID)
		p.processWithLease(ctx, deployment)
		p.setCurrent("")
	}
}

func (p *Pipeline) processWithLease(ctx context.Context, deployment deployments.Deployment) {
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(p.cfg.HeartbeatEvery)
		defer ticker.Stop()
		for {
			select {
			case <-processCtx.Done():
				return
			case <-ticker.C:
				if err := p.store.Heartbeat(processCtx, deployment.ID, p.cfg.DeployerID, p.cfg.LeaseTTL); err != nil {
					p.logger.Warn("deployment lease lost", "deployment_id", deployment.ID, "error", err)
					cancel()
					return
				}
			}
		}
	}()

	p.process(processCtx, deployment)
	cancel()
	<-heartbeatDone
}

// detachedTimeout keeps working after the deployment context is cancelled
// (for example when the lease is lost) while still bounding the call.
func detachedTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), timeout)
}

// reclaimExpired fails deployments whose deployer stopped heartbeating and
// restores their previous containers. Without this a crashed deployer would
// leave a deployment marked failed with half-applied containers and no GitHub
// status.
func (p *Pipeline) reclaimExpired(ctx context.Context) {
	expired, err := p.store.ReclaimExpiredLeases(ctx)
	if err != nil {
		p.logger.Warn("reclaim expired deployment leases failed", "error", err)
		return
	}
	for _, deployment := range expired {
		p.recoverExpired(ctx, deployment)
	}
}

func (p *Pipeline) recoverExpired(ctx context.Context, deployment deployments.Deployment) {
	log := p.logger.With("deployment_id", deployment.ID, "project_id", deployment.ProjectID)
	if deployment.BaseDeploymentID != nil {
		envBundle, err := p.cfg.API.DeploymentEnv(ctx, deployment.ID)
		if err != nil {
			log.Warn("could not load environment to restore expired deployment", "error", err)
		} else if envFile, err := writeEnvFile(envBundle.Values); err != nil {
			log.Warn("could not write environment to restore expired deployment", "error", err)
		} else {
			restoreCtx, cancel := detachedTimeout(ctx, 5*time.Minute)
			if err := p.rollbackContainers(restoreCtx, deployment, envFile); err != nil {
				log.Error("could not restore containers after expired lease", "error", err)
			}
			cancel()
			os.Remove(envFile)
		}
	}
	_ = p.cfg.API.ReportGitHubStatus(context.Background(), deployment.ID, "failure", "TinyCloud deployment lost its deployer lease")
}

// cancelIfRequested finishes a deployment the user cancelled. When containers
// were already applied it restores the previous compose model first, so a
// cancelled deployment never leaves half-applied containers behind.
func (p *Pipeline) cancelIfRequested(ctx context.Context, deployment deployments.Deployment, envFile string, applied bool) bool {
	if !cancelled(ctx, p.store, deployment.ID) {
		return false
	}
	finalCtx, cancel := detachedTimeout(ctx, 30*time.Second)
	defer cancel()
	if applied {
		if err := p.rollbackContainers(finalCtx, deployment, envFile); err != nil {
			p.logger.Error("could not restore previous containers after cancellation", "deployment_id", deployment.ID, "error", err)
		}
	}
	_ = p.store.MarkCancelled(finalCtx, deployment.ID, p.cfg.DeployerID, "Deployment cancelled.")
	_ = p.cfg.API.ReportGitHubStatus(context.Background(), deployment.ID, "error", "TinyCloud deployment cancelled")
	return true
}

func (p *Pipeline) process(ctx context.Context, deployment deployments.Deployment) {
	log := p.logger.With("deployment_id", deployment.ID, "project_id", deployment.ProjectID)
	fail := func(phase deployments.Phase, err error) {
		message := err.Error()
		if len(message) > 4000 {
			message = message[:4000]
		}
		log.Error("deployment failed", "phase", phase, "error", message)
		// The lease may already be gone, which cancels ctx. The terminal
		// writes still have to happen, so use a detached context.
		finalCtx, cancel := detachedTimeout(ctx, 30*time.Second)
		defer cancel()
		_ = p.store.SetPhase(finalCtx, deployment.ID, p.cfg.DeployerID, phase)
		_ = p.store.AddEvent(finalCtx, deployment.ID, "error", string(phase), message)
		_ = p.store.Fail(finalCtx, deployment.ID, p.cfg.DeployerID, message)
		_ = p.cfg.API.ReportGitHubStatus(context.Background(), deployment.ID, "failure", "TinyCloud deployment failed in "+string(phase))
	}

	if deployment.Trigger == "rollback" && deployment.RollbackOf != nil {
		if err := p.processRollback(ctx, deployment); err != nil {
			fail(deployments.PhaseRollback, err)
		}
		return
	}

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseFetch)
	source, err := p.cfg.API.DeploymentSource(ctx, deployment.ID)
	if err != nil {
		fail(deployments.PhaseFetch, err)
		return
	}
	if source.SHA != deployment.CommitSHA {
		fail(deployments.PhaseFetch, fmt.Errorf("source SHA %s does not match deployment SHA %s", source.SHA, deployment.CommitSHA))
		return
	}

	workDir := filepath.Join(p.cfg.WorkDir, "tinycloud-"+deployment.ID)
	cleanup, err := p.git.Checkout(ctx, source, workDir)
	if err != nil {
		fail(deployments.PhaseFetch, err)
		return
	}
	defer cleanup()

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseValidate)
	analysis := AnalyzeProject(workDir)
	if !analysis.Valid() {
		for _, diagnostic := range analysis.Errors {
			_ = p.store.AddEvent(ctx, deployment.ID, "error", "validate", diagnostic.Message)
		}
		fail(deployments.PhaseValidate, fmt.Errorf("repository validation failed: %s", analysis.Errors[0].Message))
		return
	}
	for _, warning := range analysis.Warnings {
		_ = p.store.AddEvent(ctx, deployment.ID, "warn", "validate", warning.Message)
	}

	resolved, err := ResolveCompose(ctx, p.docker.Runner, workDir, analysis.ComposePath)
	if err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}
	envBundle, err := p.cfg.API.DeploymentEnv(ctx, deployment.ID)
	if err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}
	for _, name := range resolved.RequiredEnv {
		if _, ok := envBundle.Values[name]; !ok {
			fail(deployments.PhaseValidate, fmt.Errorf("environment variable %s is required by the project but has no value in TinyCloud", name))
			return
		}
	}
	for name, value := range envBundle.Values {
		if strings.ContainsAny(value, "\r\n\x00") {
			fail(deployments.PhaseValidate, fmt.Errorf("environment variable %s contains a newline or NUL byte", name))
			return
		}
	}

	normalized, err := Normalize(ctx, workDir, deployment.ProjectID, deployment.ProjectSlug, deployment.ID, deployment.CommitSHA, *analysis.Config, resolved, envBundle.Values)
	if err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}

	rawConfig, err := os.ReadFile(analysis.ConfigPath)
	if err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}
	composeJSON, err := json.Marshal(normalized.Model)
	if err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}
	if err := p.store.SetConfig(ctx, deployment.ID, p.cfg.DeployerID, rawConfig, composeJSON, normalized.Digest); err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}
	if err := p.store.SetEnvRevision(ctx, deployment.ID, p.cfg.DeployerID, envBundle.Revision); err != nil {
		fail(deployments.PhaseValidate, err)
		return
	}

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhasePlan)
	plan := p.compareWithBaseline(ctx, deployment, *analysis.Config, normalized.Plan)
	hash := HashPlan(deployment.ProjectID, stringValue(deployment.BaseDeploymentID), deployment.CommitSHA, normalized.Digest, plan)
	if err := p.store.SetPlan(ctx, deployment.ID, p.cfg.DeployerID, storedPlan(plan), hash); err != nil {
		fail(deployments.PhasePlan, err)
		return
	}
	if plan.Blocked {
		fail(deployments.PhasePlan, fmt.Errorf("deployment is blocked: %s", plan.Changes[0].Message))
		return
	}
	if plan.RequiresConfirmation {
		if deployment.ConfirmedAt == nil || deployment.ConfirmationHash != hash {
			if err := p.store.AwaitConfirmation(ctx, deployment.ID, p.cfg.DeployerID, storedPlan(plan), hash); err != nil {
				fail(deployments.PhasePlan, err)
				return
			}
			_ = p.cfg.API.ReportGitHubStatus(context.Background(), deployment.ID, "pending", "TinyCloud is waiting for confirmation of destructive changes")
			return
		}
	}

	envFile, err := writeEnvFile(envBundle.Values)
	if err != nil {
		fail(deployments.PhaseApply, err)
		return
	}
	defer os.Remove(envFile)
	composeFile := filepath.Join(workDir, ".tinycloud-compose.yml")
	encoded, err := EncodeCompose(normalized.Model)
	if err != nil {
		fail(deployments.PhaseApply, err)
		return
	}
	if err := os.WriteFile(composeFile, encoded, 0o600); err != nil {
		fail(deployments.PhaseApply, err)
		return
	}
	if err := p.docker.EnsureNetwork(ctx, ProjectNetwork(deployment.ProjectSlug)); err != nil {
		fail(deployments.PhaseApply, err)
		return
	}
	if err := p.docker.EnsureNetwork(ctx, p.cfg.IngressNetwork); err != nil {
		fail(deployments.PhaseApply, err)
		return
	}

	if p.cancelIfRequested(ctx, deployment, envFile, false) {
		return
	}

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseBuild)
	if hasBuild(normalized.Model) {
		if err := p.runBuild(ctx, deployment, workDir, composeFile, envFile); err != nil {
			fail(deployments.PhaseBuild, err)
			return
		}
	}
	digests := p.collectImageDigests(ctx, normalized.Model)
	if err := p.store.SetImageDigests(ctx, deployment.ID, p.cfg.DeployerID, digests); err != nil {
		fail(deployments.PhaseBuild, err)
		return
	}

	if p.cancelIfRequested(ctx, deployment, envFile, false) {
		return
	}

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseApply)
	applyCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	err = p.docker.ComposeUp(applyCtx, workDir, composeFile, envFile, ProjectName(deployment.ProjectSlug))
	cancel()
	if err != nil {
		rollbackCtx, rollbackCancel := detachedTimeout(ctx, 5*time.Minute)
		if rbErr := p.rollbackContainers(rollbackCtx, deployment, envFile); rbErr != nil {
			log.Error("could not restore previous containers", "error", rbErr)
		}
		rollbackCancel()
		fail(deployments.PhaseApply, err)
		return
	}
	if p.cancelIfRequested(ctx, deployment, envFile, true) {
		return
	}

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseVerify)
	if err := p.verify(ctx, deployment, *analysis.Config, normalized.Model); err != nil {
		rollbackCtx, rollbackCancel := detachedTimeout(ctx, 5*time.Minute)
		if rbErr := p.rollbackContainers(rollbackCtx, deployment, envFile); rbErr != nil {
			log.Error("could not restore previous containers", "error", rbErr)
		}
		rollbackCancel()
		fail(deployments.PhaseVerify, err)
		return
	}

	if p.cancelIfRequested(ctx, deployment, envFile, true) {
		return
	}
	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseRoutes)
	routes := routesForConfig(*analysis.Config)
	active, err := p.cfg.API.ApplyRoutes(ctx, deployment.ID, routes)
	if err != nil {
		rollbackCtx, rollbackCancel := detachedTimeout(ctx, 5*time.Minute)
		if rbErr := p.rollbackContainers(rollbackCtx, deployment, envFile); rbErr != nil {
			log.Error("could not restore previous containers", "error", rbErr)
		}
		rollbackCancel()
		fail(deployments.PhaseRoutes, err)
		return
	}
	if err := p.store.SetRouteSet(ctx, deployment.ID, p.cfg.DeployerID, activeRoutes(active)); err != nil {
		fail(deployments.PhaseRoutes, err)
		return
	}

	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseFinalize)
	if err := p.store.Succeed(ctx, deployment.ID, p.cfg.DeployerID); err != nil {
		fail(deployments.PhaseFinalize, err)
		return
	}
	_ = p.cfg.API.ReportGitHubStatus(context.Background(), deployment.ID, "success", "TinyCloud deployment succeeded")
}

// runBuild streams the compose build into deployment_logs. The phase event
// stays a compact audit entry; the raw output is what the Build logs tab shows.
func (p *Pipeline) runBuild(ctx context.Context, deployment deployments.Deployment, workDir, composeFile, envFile string) error {
	_ = p.store.AddDeploymentLog(ctx, deployment.ID, "build", "$ docker compose build")
	buildCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	started := time.Now()
	err := p.docker.ComposeBuildStream(buildCtx, workDir, composeFile, envFile, ProjectName(deployment.ProjectSlug), func(line string) {
		_ = p.store.AddDeploymentLog(ctx, deployment.ID, "build", line)
	})
	if err != nil {
		_ = p.store.AddDeploymentLog(ctx, deployment.ID, "build", "Build failed: "+err.Error())
		return err
	}
	_ = p.store.AddDeploymentLog(ctx, deployment.ID, "build",
		fmt.Sprintf("Build completed in %s.", time.Since(started).Round(time.Second)))
	return nil
}

func (p *Pipeline) processRollback(ctx context.Context, deployment deployments.Deployment) error {
	target, err := p.store.Get(ctx, *deployment.RollbackOf)
	if err != nil {
		return fmt.Errorf("load rollback target: %w", err)
	}
	if !target.HasConfig() || !target.HasCompose() {
		return fmt.Errorf("rollback target %s does not have a stored deployment image", target.ID)
	}
	config, diags := ParseConfig(target.ConfigJSON)
	if len(diags) > 0 {
		return fmt.Errorf("rollback target configuration is invalid: %s", diags[0].Message)
	}
	var model map[string]any
	if err := json.Unmarshal(target.ComposeJSON, &model); err != nil {
		return fmt.Errorf("decode rollback compose model: %w", err)
	}
	model, err = Relabel(model, deployment.ProjectID, deployment.ProjectSlug, deployment.ID)
	if err != nil {
		return err
	}

	source, err := p.cfg.API.DeploymentSource(ctx, deployment.ID)
	if err != nil {
		return err
	}
	workDir := filepath.Join(p.cfg.WorkDir, "tinycloud-"+deployment.ID)
	cleanup, err := p.git.Checkout(ctx, source, workDir)
	if err != nil {
		return err
	}
	defer cleanup()

	envBundle, err := p.cfg.API.DeploymentEnv(ctx, deployment.ID)
	if err != nil {
		return err
	}
	for name, value := range envBundle.Values {
		if strings.ContainsAny(value, "\r\n\x00") {
			return fmt.Errorf("environment variable %s contains a newline or NUL byte", name)
		}
	}
	envFile, err := writeEnvFile(envBundle.Values)
	if err != nil {
		return err
	}
	defer os.Remove(envFile)
	composeFile := filepath.Join(workDir, ".tinycloud-compose.yml")
	encoded, err := EncodeCompose(model)
	if err != nil {
		return err
	}
	if err := os.WriteFile(composeFile, encoded, 0o600); err != nil {
		return err
	}
	composeJSON, _ := json.Marshal(model)
	if err := p.store.SetConfig(ctx, deployment.ID, p.cfg.DeployerID, target.ConfigJSON, composeJSON, target.ComposeDigest); err != nil {
		return err
	}
	if err := p.store.SetEnvRevision(ctx, deployment.ID, p.cfg.DeployerID, envBundle.Revision); err != nil {
		return err
	}
	plan := EmptyPlan()
	plan.Notes = []string{fmt.Sprintf("Rolls back to deployment %s at %s.", target.ID, shortSHA(target.CommitSHA))}
	if err := p.store.SetPlan(ctx, deployment.ID, p.cfg.DeployerID, storedPlan(plan), HashPlan(deployment.ProjectID, target.ID, target.CommitSHA, target.ComposeDigest, plan)); err != nil {
		return err
	}

	if err := p.docker.EnsureNetwork(ctx, ProjectNetwork(deployment.ProjectSlug)); err != nil {
		return err
	}
	if err := p.docker.EnsureNetwork(ctx, p.cfg.IngressNetwork); err != nil {
		return err
	}
	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseBuild)
	missing := false
	for _, service := range PlanFromCompose(model, config) {
		if service.Image != "" && !p.docker.ImageExists(ctx, service.Image) {
			missing = true
			break
		}
	}
	if missing {
		if err := p.runBuild(ctx, deployment, workDir, composeFile, envFile); err != nil {
			return err
		}
	}
	if p.cancelIfRequested(ctx, deployment, envFile, false) {
		return nil
	}
	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseApply)
	applyCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	err = p.docker.ComposeUp(applyCtx, workDir, composeFile, envFile, ProjectName(deployment.ProjectSlug))
	cancel()
	if err != nil {
		return err
	}
	if p.cancelIfRequested(ctx, deployment, envFile, true) {
		return nil
	}
	// Once the target containers are up, a later failure has to put the
	// previous ones back or the project would stay half-rolled-back.
	restore := func(cause error) error {
		rollbackCtx, rollbackCancel := detachedTimeout(ctx, 5*time.Minute)
		if rbErr := p.rollbackContainers(rollbackCtx, deployment, envFile); rbErr != nil {
			p.logger.Error("could not restore previous containers after failed rollback", "deployment_id", deployment.ID, "error", rbErr)
		}
		rollbackCancel()
		return cause
	}
	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseVerify)
	if err := p.verify(ctx, deployment, config, model); err != nil {
		return restore(err)
	}
	if p.cancelIfRequested(ctx, deployment, envFile, true) {
		return nil
	}
	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseRoutes)
	active, err := p.cfg.API.ApplyRoutes(ctx, deployment.ID, routesForConfig(config))
	if err != nil {
		return restore(err)
	}
	if err := p.store.SetRouteSet(ctx, deployment.ID, p.cfg.DeployerID, activeRoutes(active)); err != nil {
		return err
	}
	_ = p.store.SetPhase(ctx, deployment.ID, p.cfg.DeployerID, deployments.PhaseFinalize)
	if err := p.store.Succeed(ctx, deployment.ID, p.cfg.DeployerID); err != nil {
		return err
	}
	_ = p.cfg.API.ReportGitHubStatus(context.Background(), deployment.ID, "success", "TinyCloud rollback succeeded")
	return nil
}

func (p *Pipeline) compareWithBaseline(ctx context.Context, deployment deployments.Deployment, current Config, currentPlan []PlanService) ChangePlan {
	baseline := Baseline{PlanComplete: true}
	if deployment.BaseDeploymentID != nil {
		base, err := p.store.Get(ctx, *deployment.BaseDeploymentID)
		if err == nil {
			baseline.ID = base.ID
			baseline.SHA = base.CommitSHA
			if base.HasConfig() {
				if cfg, diags := ParseConfig(base.ConfigJSON); len(diags) == 0 {
					baseline.Config = &cfg
				}
			}
			if base.HasCompose() {
				var model map[string]any
				if err := json.Unmarshal(base.ComposeJSON, &model); err == nil {
					cfgValue := Config{}
					if baseline.Config != nil {
						cfgValue = *baseline.Config
					}
					baseline.Plan = PlanFromCompose(model, cfgValue)
					baseline.PlanComplete = true
				}
			} else {
				baseline.PlanComplete = false
			}
			baseline.ComposeSpecified = true
			if !base.HasConfig() {
				baseline.Notes = append(baseline.Notes, "The baseline has no tinycloud.json; service policy changes cannot be compared.")
			}
		}
	}
	return Compare(current, currentPlan, baseline)
}

func (p *Pipeline) verify(ctx context.Context, deployment deployments.Deployment, config Config, model map[string]any) error {
	services, _ := model["services"].(map[string]any)
	required := make(map[string]bool)
	for name := range config.Services {
		required[name] = true
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		containers, err := p.docker.ProjectContainers(ctx, deployment.ProjectSlug)
		if err != nil {
			return err
		}
		status := map[string]ContainerInfo{}
		for _, container := range containers {
			status[container.Service] = container
		}
		ready := true
		for name := range required {
			container, ok := status[name]
			if !ok {
				ready = false
				continue
			}
			rawService, _ := services[name].(map[string]any)
			oneShot := false
			if rawService != nil {
				restart, _ := rawService["restart"].(string)
				oneShot = restart == "no" || restart == "on-failure"
			}
			if container.Status == "exited" && oneShot {
				continue
			}
			if !container.Running {
				return fmt.Errorf("service %s is not running (status %s)", name, container.Status)
			}
			if container.Health == "unhealthy" {
				return fmt.Errorf("service %s is unhealthy", name)
			}
			if container.Health == "starting" {
				ready = false
			}
		}
		if ready {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("services did not become healthy before the verification deadline")
		}
		if !sleep(ctx, 2*time.Second) {
			return ctx.Err()
		}
	}

	if !p.cfg.Probe {
		return nil
	}
	network := ProjectNetwork(deployment.ProjectSlug)
	connected := false
	if hostname, err := os.Hostname(); err == nil && hostname != "" {
		if err := p.docker.ConnectNetwork(ctx, network, hostname); err == nil {
			connected = true
			defer func() { _ = p.docker.DisconnectNetwork(context.Background(), network, hostname) }()
		}
	}
	for serviceName, service := range config.Services {
		if service.Type != "app" {
			continue
		}
		for _, entry := range service.Expose {
			url := fmt.Sprintf("http://%s:%d/", ServiceAlias(deployment.ProjectSlug, serviceName), entry.Port)
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			request.Host = entry.Domain
			response, err := p.probe.Do(request)
			if err != nil {
				if connected {
					return fmt.Errorf("service %s did not answer at %s: %w", serviceName, url, err)
				}
				p.logger.Warn("could not probe service because the deployer is not attached to the project network", "service", serviceName, "error", err)
				continue
			}
			_ = response.Body.Close()
			if response.StatusCode >= 500 {
				return fmt.Errorf("service %s returned HTTP %d during verification", serviceName, response.StatusCode)
			}
		}
	}
	return nil
}

func (p *Pipeline) rollbackContainers(ctx context.Context, deployment deployments.Deployment, envFile string) error {
	if deployment.BaseDeploymentID == nil {
		return nil
	}
	base, err := p.store.Get(ctx, *deployment.BaseDeploymentID)
	if err != nil {
		return fmt.Errorf("load previous deployment: %w", err)
	}
	if !base.HasCompose() {
		return nil
	}
	var model map[string]any
	if err := json.Unmarshal(base.ComposeJSON, &model); err != nil {
		return fmt.Errorf("decode previous compose model: %w", err)
	}
	relabeled, err := Relabel(model, deployment.ProjectID, deployment.ProjectSlug, deployment.ID)
	if err != nil {
		return err
	}
	workDir := filepath.Join(p.cfg.WorkDir, "tinycloud-rollback-"+deployment.ID)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	composeFile := filepath.Join(workDir, ".tinycloud-compose.yml")
	encoded, err := EncodeCompose(relabeled)
	if err != nil {
		return err
	}
	if err := os.WriteFile(composeFile, encoded, 0o600); err != nil {
		return err
	}
	rollbackCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := p.docker.ComposeUp(rollbackCtx, workDir, composeFile, envFile, ProjectName(deployment.ProjectSlug)); err != nil {
		return fmt.Errorf("restore previous containers: %w", err)
	}
	return nil
}

func (p *Pipeline) collectImageDigests(ctx context.Context, model map[string]any) map[string]string {
	out := map[string]string{}
	services, _ := model["services"].(map[string]any)
	for name, raw := range services {
		service, _ := raw.(map[string]any)
		image, _ := service["image"].(string)
		if image == "" {
			continue
		}
		out[name] = p.docker.ImageID(ctx, image)
	}
	return out
}

func (p *Pipeline) deployerHeartbeat(ctx context.Context) {
	hostname, _ := os.Hostname()
	_ = p.store.UpsertDeployer(ctx, p.cfg.DeployerID, hostname, "1")
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.mu.Lock()
			current := p.currentID
			p.mu.Unlock()
			_ = p.store.UpsertDeployer(ctx, p.cfg.DeployerID, hostname, "1")
			_ = p.store.HeartbeatDeployer(ctx, p.cfg.DeployerID, map[string]string{"deployment_id": current})
		}
	}
}

func (p *Pipeline) statsLoop(ctx context.Context) {
	// Take one sample immediately so a fresh deployer does not leave the
	// dashboard empty until the first tick.
	p.sampleContainers(ctx)
	p.pruneSamples(ctx)
	ticker := time.NewTicker(p.cfg.StatsInterval)
	defer ticker.Stop()
	pruneTicker := time.NewTicker(6 * time.Hour)
	defer pruneTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.sampleContainers(ctx)
		case <-pruneTicker.C:
			p.pruneSamples(ctx)
			p.pruneDocker(ctx)
		}
	}
}

func (p *Pipeline) pruneSamples(ctx context.Context) {
	if _, err := p.store.PruneContainerSamples(ctx, p.cfg.RetentionDays); err != nil {
		p.logger.Warn("prune container samples failed", "error", err)
	}
	if _, err := p.store.PruneVolumeSamples(ctx, p.cfg.RetentionDays); err != nil {
		p.logger.Warn("prune volume samples failed", "error", err)
	}
	if _, _, err := p.store.PruneLogs(ctx, p.cfg.LogRetentionDays); err != nil {
		p.logger.Warn("prune logs failed", "error", err)
	}
}

// pruneDocker reclaims disk on the same slow cadence as the sample pruning.
// Dangling images and build cache are removed with an age filter; volumes and
// tagged images are never pruned because rollback and running containers may
// still need them.
func (p *Pipeline) pruneDocker(ctx context.Context) {
	if err := p.docker.PruneDanglingImages(ctx); err != nil {
		p.logger.Warn("prune dangling images failed", "error", err)
	}
	if err := p.docker.PruneBuildCache(ctx); err != nil {
		p.logger.Warn("prune build cache failed", "error", err)
	}
}

func (p *Pipeline) volumeLoop(ctx context.Context) {
	// Measuring volumes walks every named volume on the host, so it runs on a
	// slower schedule than container sampling. Take one sample at startup so
	// the project storage charts populate without waiting for the first tick.
	p.sampleVolumes(ctx)
	ticker := time.NewTicker(p.cfg.VolumeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.sampleVolumes(ctx)
		}
	}
}

func (p *Pipeline) sampleContainers(ctx context.Context) {
	containers, err := p.docker.Stats(ctx)
	if err != nil {
		p.logger.Warn("container stats sampling failed", "error", err)
		return
	}
	// A managed container can outlive its project (a failed teardown or a
	// manual delete). Its label then points at a project that no longer
	// exists, and inserting that sample would make the whole batch fail. Load
	// the active projects once and drop stale containers before writing.
	projects, err := p.store.ProjectIDsBySlug(ctx)
	if err != nil {
		p.logger.Warn("load projects for container samples failed", "error", err)
		return
	}
	samples := make([]deployments.ContainerSample, 0, len(containers))
	now := time.Now().UTC()
	for _, container := range containers {
		sample := deployments.ContainerSample{
			SampledAt:     now,
			ContainerID:   container.ID,
			Service:       container.Service,
			ContainerName: container.Name,
			CPUPercent:    container.CPUPercent,
			MemUsedBytes:  container.MemUsedBytes,
			MemLimitBytes: container.MemLimitBytes,
			NetRXBytes:    container.NetRXBytes,
			NetTXBytes:    container.NetTXBytes,
			PIDs:          container.PIDs,
			Status:        container.Status,
			Health:        container.Health,
			RestartCount:  container.RestartCount,
		}
		switch {
		case container.ProjectID != "" && !container.Infra:
			projectID, ok := projects[container.ProjectSlug]
			if !ok || projectID != container.ProjectID {
				continue
			}
			sample.Scope = "project"
			sample.ProjectID = &projectID
		case container.Infra:
			sample.Scope = "infra"
		default:
			continue
		}
		if container.DeploymentID != "" {
			deploymentID := container.DeploymentID
			sample.DeploymentID = &deploymentID
		}
		samples = append(samples, sample)
	}
	if err := p.store.InsertContainerSamples(ctx, samples); err != nil {
		p.logger.Warn("store container samples failed", "error", err)
	}
}

func (p *Pipeline) sampleVolumes(ctx context.Context) {
	volumes, err := p.docker.VolumeUsage(ctx)
	if err != nil {
		p.logger.Warn("volume stats sampling failed", "error", err)
		return
	}
	projects, err := p.store.ProjectIDsBySlug(ctx)
	if err != nil {
		p.logger.Warn("load project slugs for volume labels failed", "error", err)
		projects = map[string]string{}
	}
	infraProject := p.docker.ownComposeProject(ctx)
	now := time.Now().UTC()
	samples := make([]deployments.VolumeSample, 0, len(volumes))
	for _, volume := range volumes {
		if slug := volume.Labels["tinycloud.project"]; slug != "" {
			projectID, ok := projects[slug]
			if !ok {
				continue
			}
			id := projectID
			samples = append(samples, deployments.VolumeSample{
				SampledAt:  now,
				Scope:      "project",
				ProjectID:  &id,
				Owner:      slug,
				VolumeName: volume.Name,
				Bytes:      volume.Bytes,
			})
			continue
		}
		if volume.Labels["tinycloud.infra"] == "true" ||
			(infraProject != "" && volume.Labels["com.docker.compose.project"] == infraProject) {
			owner := infraProject
			if owner == "" {
				owner = "tinycloud"
			}
			samples = append(samples, deployments.VolumeSample{
				SampledAt:  now,
				Scope:      "infra",
				Owner:      owner,
				VolumeName: volume.Name,
				Bytes:      volume.Bytes,
			})
		}
	}
	if err := p.store.InsertVolumeSamples(ctx, samples); err != nil {
		p.logger.Warn("store volume samples failed", "error", err)
	}
}

func (p *Pipeline) connectorLoop(ctx context.Context) {
	p.reconcileConnectors(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.reconcileConnectors(ctx)
		}
	}
}

func (p *Pipeline) reconcileConnectors(ctx context.Context) {
	if err := p.docker.EnsureNetwork(ctx, p.cfg.IngressNetwork); err != nil {
		p.logger.Warn("could not ensure ingress network", "error", err)
		return
	}
	bundles, err := p.cfg.API.Connectors(ctx)
	if err != nil {
		p.logger.Warn("could not load connector bundles", "error", err)
		return
	}
	desired := map[string]bool{}
	for _, bundle := range bundles {
		if bundle.AccountID == "" || bundle.Token == "" || bundle.TunnelID == "" {
			continue
		}
		desired[bundle.AccountID] = true
		name := ConnectorName(bundle.AccountID)
		fingerprint := connectorTokenFingerprint(bundle.Token)
		existing, _ := p.docker.ContainerByName(ctx, name)
		replace := existing == nil || !existing.Running ||
			existing.Labels["tinycloud.connector-token"] != fingerprint
		if replace {
			_ = p.docker.RemoveContainer(ctx, name)
			if err := p.docker.RunConnector(ctx, name, p.cfg.IngressNetwork, p.cfg.CloudflaredImage, bundle.AccountID, bundle.Token); err != nil {
				_ = p.store.UpsertConnector(ctx, bundle.AccountID, "", name, "error", err.Error(), nil)
				p.logger.Error("start connector failed", "account_id", bundle.AccountID, "error", err)
				continue
			}
		}
		networks := append([]string{p.cfg.IngressNetwork}, bundle.Networks...)
		for _, network := range uniqueStrings(networks) {
			if network == "" || network == p.cfg.IngressNetwork {
				continue
			}
			if err := p.docker.ConnectNetwork(ctx, network, name); err != nil {
				p.logger.Warn("could not attach connector to project network", "account_id", bundle.AccountID, "network", network, "error", err)
			}
		}
		container, _ := p.docker.ContainerByName(ctx, name)
		state := "stopped"
		var started *time.Time
		if container != nil && container.Running {
			state = "running"
			if parsed, err := time.Parse(time.RFC3339Nano, container.StartedAt); err == nil {
				started = &parsed
			}
		}
		_ = p.store.UpsertConnector(ctx, bundle.AccountID, containerID(container), name, state, "", started)
	}

	connectors, err := p.docker.ConnectorContainers(ctx)
	if err != nil {
		return
	}
	for _, container := range connectors {
		accountID := container.Labels["tinycloud.connector"]
		if accountID == "" || desired[accountID] {
			continue
		}
		_ = p.docker.RemoveContainer(ctx, container.Name)
		_ = p.store.UpsertConnector(ctx, accountID, "", container.Name, "stopped", "", nil)
	}
}

func (p *Pipeline) setCurrent(id string) {
	p.mu.Lock()
	p.currentID = id
	p.mu.Unlock()
}

func writeEnvFile(values map[string]string) (string, error) {
	file, err := os.CreateTemp("", "tinycloud-env-*")
	if err != nil {
		return "", err
	}
	defer file.Close()
	if err := file.Chmod(0o600); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := file.WriteString(name + "=" + quoteEnvValue(values[name]) + "\n"); err != nil {
			os.Remove(file.Name())
			return "", err
		}
	}
	return file.Name(), nil
}

func routesForConfig(config Config) []Route {
	routes := make([]Route, 0)
	for serviceName, service := range config.Services {
		if service.Type != "app" {
			continue
		}
		for _, entry := range service.Expose {
			routes = append(routes, Route{Hostname: entry.Domain, Service: serviceName, Port: entry.Port})
		}
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].Hostname < routes[j].Hostname })
	return routes
}

func storedPlan(plan ChangePlan) deployments.ChangePlan {
	changes := make([]deployments.Change, 0, len(plan.Changes))
	for _, change := range plan.Changes {
		changes = append(changes, deployments.Change{
			Severity: deployments.ChangeSeverity(change.Severity),
			Code:     change.Code,
			Path:     change.Path,
			Message:  change.Message,
			From:     change.From,
			To:       change.To,
		})
	}
	return deployments.ChangePlan{
		BaselineID:           plan.BaselineID,
		BaselineSHA:          plan.BaselineSHA,
		Changes:              changes,
		Counts:               deployments.ChangeCounts{Safe: plan.Counts.Safe, Confirm: plan.Counts.Confirm, Blocked: plan.Counts.Blocked},
		Blocked:              plan.Blocked,
		RequiresConfirmation: plan.RequiresConfirmation,
		Notes:                append([]string{}, plan.Notes...),
	}.Normalize()
}

func activeRoutes(routes []ActiveRoute) []deployments.ActiveRoute {
	out := make([]deployments.ActiveRoute, 0, len(routes))
	for _, route := range routes {
		out = append(out, deployments.ActiveRoute{
			ID: route.ID, DomainID: route.DomainID, AccountID: route.AccountID,
			Hostname: route.Hostname, Service: route.Service, Target: route.Target,
			DNSRecordID: route.DNSRecordID,
		})
	}
	return out
}

func hasBuild(model map[string]any) bool {
	services, _ := model["services"].(map[string]any)
	for _, raw := range services {
		service, _ := raw.(map[string]any)
		if _, ok := service["build"]; ok {
			return true
		}
	}
	return false
}

func cancelled(ctx context.Context, store *deployments.Store, id string) bool {
	requested, err := store.CancelRequested(ctx, id)
	return err == nil && requested
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func containerID(container *ContainerInfo) string {
	if container == nil {
		return ""
	}
	return container.ID
}

func sleep(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// quoteEnvValue keeps arbitrary environment values intact when Compose parses
// the short-lived interpolation file. Double quotes preserve spaces and #;
// escaping \, " and $ prevents the dotenv parser from stripping or
// interpolating secret content.
func quoteEnvValue(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`)
	return `"` + replacer.Replace(value) + `"`
}
