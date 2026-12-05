package deploy

import (
	"context"
	"fmt"
	"strings"
)

const stopGraceSeconds = "30"

// projectContainerIDs lists every container of a project, running or not. It
// filters by project id rather than slug: a slug can be reused by a new
// project once the old one is deleted.
func (d *Docker) projectContainerIDs(ctx context.Context, projectID string) ([]string, error) {
	output, err := d.runner().Run(ctx, "", "docker", "ps", "-a", "-q",
		"--filter", "label=tinycloud.managed=true",
		"--filter", "label=tinycloud.project-id="+projectID)
	if err != nil {
		return nil, err
	}
	return splitLines(string(output)), nil
}

func splitLines(value string) []string {
	out := make([]string, 0)
	for _, line := range strings.Split(value, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (d *Docker) runOnProject(ctx context.Context, projectID string, args ...string) (int, error) {
	ids, err := d.projectContainerIDs(ctx, projectID)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if _, err := d.runner().Run(ctx, "", "docker", append(args, ids...)...); err != nil {
		return len(ids), err
	}
	return len(ids), nil
}

// StopProject stops every container of the project and keeps them, with their
// volumes, so a resume brings the same containers back.
func (d *Docker) StopProject(ctx context.Context, projectID string) (int, error) {
	return d.runOnProject(ctx, projectID, "stop", "-t", stopGraceSeconds)
}

// StartProject starts the stopped containers of the project.
func (d *Docker) StartProject(ctx context.Context, projectID string) (int, error) {
	return d.runOnProject(ctx, projectID, "start")
}

// RestartProject restarts the containers of the project in place. It does not
// rebuild or re-read environment variables; a redeploy does that.
func (d *Docker) RestartProject(ctx context.Context, projectID string) (int, error) {
	return d.runOnProject(ctx, projectID, "restart", "-t", stopGraceSeconds)
}

// RemoveProject deletes everything the deployer created for a project:
// containers with their anonymous volumes, named volumes and the network.
// Connector containers are detached from the network first, otherwise Docker
// refuses to remove it. Missing objects are not an error, so a retried
// teardown converges.
func (d *Docker) RemoveProject(ctx context.Context, projectID, slug string) error {
	var failures []string

	ids, err := d.projectContainerIDs(ctx, projectID)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		args := append([]string{"rm", "-f", "-v"}, ids...)
		if _, err := d.runner().Run(ctx, "", "docker", args...); err != nil && !isNoSuchObject(err) {
			failures = append(failures, "containers: "+err.Error())
		}
	}

	volumes, err := d.runner().Run(ctx, "", "docker", "volume", "ls", "-q",
		"--filter", "label=tinycloud.project="+slug)
	if err != nil {
		failures = append(failures, "list volumes: "+err.Error())
	} else if names := splitLines(string(volumes)); len(names) > 0 {
		args := append([]string{"volume", "rm", "-f"}, names...)
		if _, err := d.runner().Run(ctx, "", "docker", args...); err != nil && !isNoSuchObject(err) {
			failures = append(failures, "volumes: "+err.Error())
		}
	}

	network := ProjectNetwork(slug)
	if connectors, err := d.ConnectorContainers(ctx); err == nil {
		for _, connector := range connectors {
			_ = d.DisconnectNetwork(ctx, network, connector.Name)
		}
	}
	if _, err := d.runner().Run(ctx, "", "docker", "network", "rm", network); err != nil && !isNoSuchObject(err) {
		failures = append(failures, "network: "+err.Error())
	}

	if len(failures) > 0 {
		return fmt.Errorf("teardown incomplete: %s", strings.Join(failures, "; "))
	}
	return nil
}

func isNoSuchObject(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "no such") || strings.Contains(message, "not found")
}
