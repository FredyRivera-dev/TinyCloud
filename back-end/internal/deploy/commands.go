package deploy

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"tinycloud/backend/internal/deployments"
)

const commandRetryDelay = 30 * time.Second

// commandLoop runs project runtime commands (pause, resume, restart and
// teardown). It is separate from the deployment loop so a long build never
// delays a pause, and the queue itself keeps a project's commands away from
// its running deployment.
func (p *Pipeline) commandLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		command, err := p.store.LeaseCommand(ctx, deployments.LeaseOptions{
			Owner: p.cfg.DeployerID,
			TTL:   p.cfg.LeaseTTL,
		})
		if err != nil {
			if !errors.Is(err, deployments.ErrNotFound) {
				p.logger.Error("lease command failed", "error", err)
			}
			if !sleep(ctx, p.cfg.PollInterval) {
				return
			}
			continue
		}
		p.runCommand(ctx, command)
	}
}

func (p *Pipeline) runCommand(ctx context.Context, command deployments.Command) {
	log := p.logger.With("command_id", command.ID, "project_id", command.ProjectID,
		"action", string(command.Action), "attempt", command.Attempts)
	p.trackCommand(command.ID)
	defer p.untrackCommand(command.ID)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	cancelRequested := false
	leaseLost := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(p.cfg.HeartbeatEvery)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				err := p.store.HeartbeatCommand(runCtx, command.ID, p.cfg.DeployerID, p.cfg.LeaseTTL)
				if err == nil {
					continue
				}
				mu.Lock()
				if errors.Is(err, deployments.ErrCommandCancelled) {
					cancelRequested = true
				} else {
					leaseLost = true
				}
				mu.Unlock()
				if errors.Is(err, deployments.ErrCommandCancelled) {
					log.Info("runtime command cancellation requested")
				} else {
					log.Warn("command lease lost", "error", err)
				}
				cancel()
				return
			}
		}
	}()

	err := p.applyCommand(runCtx, command)
	cancel()
	<-done

	mu.Lock()
	wasCancelRequested := cancelRequested
	wasLeaseLost := leaseLost
	mu.Unlock()

	// Record the outcome with a detached context: runCtx is cancelled when the
	// lease is lost or cancellation is requested, but the final state write
	// still has to be attempted.
	finalCtx, finalCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer finalCancel()
	if wasCancelRequested {
		log.Info("runtime command cancelled")
		if markErr := p.store.MarkCommandCancelled(finalCtx, command.ID, p.cfg.DeployerID, "cancelled"); markErr != nil {
			log.Warn("could not record command cancellation", "error", markErr)
		}
		return
	}
	if err != nil {
		if wasLeaseLost {
			log.Warn("runtime command stopped after losing its lease", "error", err)
			return
		}
		log.Error("runtime command failed", "error", err)
		if failErr := p.store.FailCommand(finalCtx, command.ID, p.cfg.DeployerID, err.Error(), commandRetryDelay); failErr != nil {
			log.Warn("could not record command failure", "error", failErr)
		}
		return
	}
	if err := p.store.CompleteCommand(finalCtx, command.ID, p.cfg.DeployerID); err != nil {
		log.Warn("could not record command result", "error", err)
		return
	}
	log.Info("runtime command finished")
}

func (p *Pipeline) applyCommand(ctx context.Context, command deployments.Command) error {
	switch command.Action {
	case deployments.CommandPause:
		_, err := p.docker.StopProject(ctx, command.ProjectID)
		return err
	case deployments.CommandResume:
		_, err := p.docker.StartProject(ctx, command.ProjectID)
		return err
	case deployments.CommandRestart:
		_, err := p.docker.RestartProject(ctx, command.ProjectID)
		return err
	case deployments.CommandTeardown:
		// Public routes go first so traffic stops before the containers do,
		// then the Docker objects. Both steps are idempotent for retries.
		if err := p.cfg.API.TeardownProject(ctx, command.ProjectID); err != nil {
			return fmt.Errorf("remove routes and secrets: %w", err)
		}
		return p.docker.RemoveProject(ctx, command.ProjectID, command.ProjectSlug)
	default:
		return fmt.Errorf("unknown command action %q", command.Action)
	}
}
