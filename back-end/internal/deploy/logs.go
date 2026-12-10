package deploy

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"tinycloud/backend/internal/deployments"
)

const (
	logReconcileInterval = 5 * time.Second
	logFlushInterval     = time.Second
	logFlushSize         = 128
)

var ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// cleanLogLine removes terminal colors and control bytes that would corrupt
// the JSON log viewer, then caps the line at the database limit.
func cleanLogLine(line string) string {
	line = ansiEscapePattern.ReplaceAllString(line, "")
	line = strings.TrimRight(line, "\r")
	line = strings.Map(func(r rune) rune {
		if r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, line)
	if len(line) > 4000 {
		line = strings.ToValidUTF8(line[:4000], "")
	}
	return line
}

func parseDockerLogLine(line string) (time.Time, string) {
	line = strings.TrimRight(line, "\r")
	prefix, rest, found := strings.Cut(line, " ")
	if found {
		if parsed, err := time.Parse(time.RFC3339Nano, prefix); err == nil {
			return parsed, cleanLogLine(rest)
		}
	}
	return time.Now().UTC(), cleanLogLine(line)
}

// StreamContainerLogs follows one container and reports timestamped lines.
// Docker's --timestamps prefix lets the collector order output even when the
// deployer reconnects after a restart.
func (d *Docker) StreamContainerLogs(
	ctx context.Context,
	containerID string,
	since *time.Time,
	tail int,
	onLine func(time.Time, string),
) error {
	streamer, ok := d.runner().(StreamCommandRunner)
	if !ok {
		return fmt.Errorf("the configured command runner does not support streaming")
	}
	args := []string{"logs", "--follow", "--timestamps"}
	if since != nil && !since.IsZero() {
		args = append(args, "--since", since.UTC().Format(time.RFC3339Nano))
	}
	if tail > 0 {
		args = append(args, "--tail", strconv.Itoa(tail))
	}
	args = append(args, containerID)
	return streamer.RunStream(ctx, "", "docker", func(line string) {
		loggedAt, message := parseDockerLogLine(line)
		if message == "" {
			return
		}
		onLine(loggedAt, message)
	}, args...)
}

type containerLogStream struct {
	cancel context.CancelFunc
}

func (p *Pipeline) logLoop(ctx context.Context) {
	p.reconcileContainerLogs(ctx)
	ticker := time.NewTicker(logReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.stopContainerLogs()
			return
		case <-ticker.C:
			p.reconcileContainerLogs(ctx)
		}
	}
}

func (p *Pipeline) reconcileContainerLogs(ctx context.Context) {
	containers, err := p.docker.ManagedContainers(ctx)
	if err != nil {
		p.logger.Warn("container log discovery failed", "error", err)
		return
	}
	projects, err := p.store.ProjectIDsBySlug(ctx)
	if err != nil {
		p.logger.Warn("load projects for container logs failed", "error", err)
		return
	}
	active := make(map[string]string, len(projects))
	for slug, id := range projects {
		active[id] = slug
	}

	running := make(map[string]bool)
	for _, container := range containers {
		if !container.Running || container.ProjectID == "" || container.ProjectSlug == "" {
			continue
		}
		if _, ok := active[container.ProjectID]; !ok {
			continue
		}
		running[container.ID] = true
		p.ensureContainerLogStream(ctx, container)
	}

	p.logMu.Lock()
	for id, stream := range p.logStreams {
		if running[id] {
			continue
		}
		delete(p.logStreams, id)
		stream.cancel()
	}
	p.logMu.Unlock()
}

func (p *Pipeline) ensureContainerLogStream(ctx context.Context, container ContainerInfo) {
	p.logMu.Lock()
	if p.logStreams == nil {
		p.logStreams = make(map[string]*containerLogStream)
	}
	if _, ok := p.logStreams[container.ID]; ok {
		p.logMu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream := &containerLogStream{cancel: cancel}
	p.logStreams[container.ID] = stream
	p.logMu.Unlock()

	go func() {
		defer func() {
			stream.cancel()
			p.logMu.Lock()
			if p.logStreams[container.ID] == stream {
				delete(p.logStreams, container.ID)
			}
			p.logMu.Unlock()
		}()
		p.runContainerLogStream(streamCtx, container)
	}()
}

func (p *Pipeline) stopContainerLogs() {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	for id, stream := range p.logStreams {
		delete(p.logStreams, id)
		stream.cancel()
	}
}

func (p *Pipeline) runContainerLogStream(ctx context.Context, container ContainerInfo) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		since, found, err := p.store.LatestContainerLogTime(ctx, container.ID)
		if err != nil {
			p.logger.Warn("load container log cursor failed", "error", err, "container_id", container.ID)
		}

		var sincePtr *time.Time
		tail := 0
		if err == nil && found {
			sincePtr = &since
		} else if err == nil {
			// The first attach reads a bounded tail so a long-running container
			// does not replay its entire history into Postgres.
			tail = 200
			if started, parseErr := time.Parse(time.RFC3339Nano, container.StartedAt); parseErr == nil {
				sincePtr = &started
			}
		}

		err = p.persistContainerLogs(ctx, container, sincePtr, tail)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			// A normal end means the container stopped. Reconciliation starts
			// a new stream if it comes back.
			return
		}
		p.logger.Warn("container log stream failed",
			"error", err, "container_id", container.ID, "container", container.Name)
		if !sleep(ctx, backoff) {
			return
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (p *Pipeline) persistContainerLogs(ctx context.Context, container ContainerInfo, since *time.Time, tail int) error {
	lines := make(chan deployments.ContainerLog, 256)
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		batch := make([]deployments.ContainerLog, 0, logFlushSize)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			// The stream context is cancelled when a container stops. Flush
			// with a short independent context so the final lines survive.
			insertCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := p.store.InsertContainerLogs(insertCtx, batch)
			cancel()
			if err != nil {
				p.logger.Warn("store container logs failed", "error", err, "container_id", container.ID)
			}
			batch = batch[:0]
		}
		ticker := time.NewTicker(logFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case entry, ok := <-lines:
				if !ok {
					flush()
					return
				}
				batch = append(batch, entry)
				if len(batch) >= logFlushSize {
					flush()
				}
			case <-ticker.C:
				flush()
			}
		}
	}()

	err := p.docker.StreamContainerLogs(ctx, container.ID, since, tail, func(loggedAt time.Time, message string) {
		if since != nil && !loggedAt.After(*since) {
			return
		}
		var deploymentID *string
		if container.DeploymentID != "" {
			id := container.DeploymentID
			deploymentID = &id
		}
		entry := deployments.ContainerLog{
			ProjectID:     container.ProjectID,
			DeploymentID:  deploymentID,
			ContainerID:   container.ID,
			ContainerName: container.Name,
			Service:       container.Service,
			Message:       message,
			LoggedAt:      loggedAt.UTC(),
		}
		select {
		case lines <- entry:
		case <-ctx.Done():
		}
	})
	close(lines)
	<-flushed
	return err
}
