package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Docker struct {
	Runner CommandRunner
}

type ContainerInfo struct {
	ID             string
	Name           string
	Service        string
	ProjectID      string
	ProjectSlug    string
	DeploymentID   string
	ComposeProject string
	Image          string
	Status         string
	Running        bool
	Infra          bool
	Health         string
	RestartCount   int
	CPUPercent     float64
	MemUsedBytes   int64
	MemLimitBytes  int64
	NetRXBytes     int64
	NetTXBytes     int64
	PIDs           int
	StartedAt      string
	Labels         map[string]string
}

type dockerPS struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	State  string `json:"State"`
	Status string `json:"Status"`
	Labels string `json:"Labels"`
}

type dockerStats struct {
	ID       string `json:"ID"`
	Name     string `json:"Name"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"`
	PIDs     string `json:"PIDs"`
	NetIO    string `json:"NetIO"`
}

type dockerSystemDF struct {
	Volumes []dockerVolume `json:"Volumes"`
}

type dockerVolume struct {
	Name   string `json:"Name"`
	Labels string `json:"Labels"`
	Size   string `json:"Size"`
}

type VolumeUsage struct {
	Name   string
	Labels map[string]string
	Bytes  int64
}

type dockerInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Status       string `json:"Status"`
		Running      bool   `json:"Running"`
		StartedAt    string `json:"StartedAt"`
		RestartCount int    `json:"RestartCount"`
		Health       *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		Memory int64 `json:"Memory"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]struct {
			RxBytes int64 `json:"RxBytes"`
			TxBytes int64 `json:"TxBytes"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (d *Docker) runner() CommandRunner {
	if d.Runner == nil {
		d.Runner = ExecRunner{}
	}
	return d.Runner
}

func (d *Docker) EnsureNetwork(ctx context.Context, name string) error {
	if _, err := d.runner().Run(ctx, "", "docker", "network", "inspect", name); err == nil {
		return nil
	}
	_, err := d.runner().Run(ctx, "", "docker", "network", "create", "--driver", "bridge", name)
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return err
	}
	return nil
}

func (d *Docker) ConnectNetwork(ctx context.Context, network, container string) error {
	_, err := d.runner().Run(ctx, "", "docker", "network", "connect", network, container)
	if err != nil && !isBenignNetworkError(err) {
		return err
	}
	return nil
}

func (d *Docker) DisconnectNetwork(ctx context.Context, network, container string) error {
	_, err := d.runner().Run(ctx, "", "docker", "network", "disconnect", network, container)
	if err != nil && !isBenignNetworkError(err) {
		return err
	}
	return nil
}

func isBenignNetworkError(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "already exists") ||
		strings.Contains(message, "is not connected") ||
		strings.Contains(message, "no such network") ||
		strings.Contains(message, "not found")
}

func (d *Docker) ComposeBuild(ctx context.Context, dir, composeFile, envFile, projectName string) error {
	return d.ComposeBuildStream(ctx, dir, composeFile, envFile, projectName, nil)
}

// ComposeBuildStream runs the build and forwards its combined output line by
// line. --progress plain keeps BuildKit output line-oriented so each line can
// be stored independently.
func (d *Docker) ComposeBuildStream(ctx context.Context, dir, composeFile, envFile, projectName string, onLine func(string)) error {
	args := []string{
		"compose",
		"--project-name", projectName,
		"--project-directory", dir,
		"--env-file", envFile,
		"-f", composeFile,
		"build", "--progress", "plain",
	}
	if onLine == nil {
		_, err := d.runner().Run(ctx, dir, "docker", args...)
		return err
	}
	if streamer, ok := d.runner().(StreamCommandRunner); ok {
		return streamer.RunStream(ctx, dir, "docker", onLine, args...)
	}
	output, err := d.runner().Run(ctx, dir, "docker", args...)
	for _, line := range strings.Split(string(output), "\n") {
		if line = strings.TrimSuffix(line, "\r"); line != "" {
			onLine(line)
		}
	}
	return err
}

func (d *Docker) ComposeUp(ctx context.Context, dir, composeFile, envFile, projectName string) error {
	_, err := d.runner().Run(ctx, dir, "docker", "compose",
		"--project-name", projectName,
		"--project-directory", dir,
		"--env-file", envFile,
		"-f", composeFile,
		"up", "-d", "--remove-orphans", "--no-build")
	return err
}

func (d *Docker) ComposeDown(ctx context.Context, dir, composeFile, envFile, projectName string) error {
	_, err := d.runner().Run(ctx, dir, "docker", "compose",
		"--project-name", projectName,
		"--project-directory", dir,
		"--env-file", envFile,
		"-f", composeFile,
		"down", "--remove-orphans", "--volumes=false")
	return err
}

// RunInput runs a command with stdin. Docker exec uses it to stream SQL to
// psql inside a project container.
func (d *Docker) RunInput(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	runner, ok := d.runner().(InputCommandRunner)
	if !ok {
		return nil, fmt.Errorf("command runner does not support stdin")
	}
	return runner.RunInput(ctx, input, "", name, args...)
}

// FindProjectService returns the running container of one project service.
// Old deployments can leave stopped containers with the same labels, so it
// inspects every match and prefers a running one.
func (d *Docker) FindProjectService(ctx context.Context, projectID, service string) (ContainerInfo, error) {
	output, err := d.runner().Run(ctx, "", "docker", "ps",
		"-a",
		"--filter", "label=tinycloud.project-id="+projectID,
		"--filter", "label=tinycloud.service="+service,
		"--format", "{{.ID}}")
	if err != nil {
		return ContainerInfo{}, err
	}
	ids := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if id := strings.TrimSpace(line); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ContainerInfo{}, fmt.Errorf("database service %s was not found", service)
	}
	infos, err := d.inspect(ctx, ids...)
	if err != nil {
		return ContainerInfo{}, err
	}
	for _, info := range infos {
		if info.Running {
			return info, nil
		}
	}
	return ContainerInfo{}, fmt.Errorf("database service %s is not running", service)
}

func (d *Docker) ProjectContainers(ctx context.Context, projectSlug string) ([]ContainerInfo, error) {
	output, err := d.runner().Run(ctx, "", "docker", "ps", "-a",
		"--filter", "label=tinycloud.project="+projectSlug,
		"--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row dockerPS
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		if row.ID != "" {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) == 0 {
		return []ContainerInfo{}, nil
	}
	return d.inspect(ctx, ids...)
}

// ManagedContainers lists every container TinyCloud owns, including stopped
// ones. The log collector filters on Running; metrics and teardown use the
// full list.
func (d *Docker) ManagedContainers(ctx context.Context) ([]ContainerInfo, error) {
	ids := d.listContainerIDs(ctx, "label=tinycloud.managed=true")
	if len(ids) == 0 {
		return []ContainerInfo{}, nil
	}
	return d.inspect(ctx, ids...)
}

func (d *Docker) inspect(ctx context.Context, ids ...string) ([]ContainerInfo, error) {
	if len(ids) == 0 {
		return []ContainerInfo{}, nil
	}
	args := append([]string{"inspect"}, ids...)
	output, err := d.runner().Run(ctx, "", "docker", args...)
	if err != nil {
		return nil, err
	}
	var rows []dockerInspect
	if err := json.Unmarshal(output, &rows); err != nil {
		return nil, err
	}
	out := make([]ContainerInfo, 0, len(rows))
	for _, row := range rows {
		info := ContainerInfo{
			ID:            row.ID,
			Name:          strings.TrimPrefix(row.Name, "/"),
			Image:         row.Config.Image,
			Status:        row.State.Status,
			Running:       row.State.Running,
			RestartCount:  row.State.RestartCount,
			MemLimitBytes: row.HostConfig.Memory,
			StartedAt:     row.State.StartedAt,
		}
		if row.State.Health != nil {
			info.Health = row.State.Health.Status
		}
		if labels := row.Config.Labels; labels != nil {
			info.Labels = labels
			info.Service = labels["tinycloud.service"]
			if info.Service == "" {
				info.Service = labels["com.docker.compose.service"]
			}
			info.ProjectID = labels["tinycloud.project-id"]
			info.ProjectSlug = labels["tinycloud.project"]
			info.DeploymentID = labels["tinycloud.deployment-id"]
			info.ComposeProject = labels["com.docker.compose.project"]
		}
		for _, network := range row.NetworkSettings.Networks {
			info.NetRXBytes += network.RxBytes
			info.NetTXBytes += network.TxBytes
		}
		out = append(out, info)
	}
	return out, nil
}

func (d *Docker) Stats(ctx context.Context) ([]ContainerInfo, error) {
	output, err := d.runner().Run(ctx, "", "docker", "stats", "--no-stream", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	statsByID := map[string]dockerStats{}
	ids := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row dockerStats
		if err := json.Unmarshal([]byte(line), &row); err != nil || row.ID == "" {
			continue
		}
		statsByID[row.ID[:min(12, len(row.ID))]] = row
		ids = append(ids, row.ID)
	}
	infraIDs := d.infraContainerIDs(ctx)
	// docker stats only reports running containers. Add the stopped ones that
	// the platform manages, plus every infra container, so paused or crashed
	// services still show up with their real state instead of vanishing from
	// the samples.
	known := make(map[string]bool, len(ids))
	for _, id := range ids {
		known[id[:min(12, len(id))]] = true
	}
	for _, extra := range []struct {
		label string
		ids   []string
	}{
		{label: "tinycloud.managed=true", ids: d.listContainerIDs(ctx, "label=tinycloud.managed=true")},
		{label: "infra", ids: infraIDs},
	} {
		for _, id := range extra.ids {
			if !known[id[:min(12, len(id))]] {
				ids = append(ids, id)
				known[id[:min(12, len(id))]] = true
			}
		}
	}
	infos, err := d.inspect(ctx, ids...)
	if err != nil {
		return nil, err
	}
	// docker ps -q returns short ids while inspect returns the full id, so
	// compare them with the same prefix.
	infraSet := make(map[string]bool, len(infraIDs))
	for _, id := range infraIDs {
		infraSet[id[:min(12, len(id))]] = true
	}
	for i := range infos {
		key := infos[i].ID[:min(12, len(infos[i].ID))]
		infos[i].Infra = infraSet[key]
		row, ok := statsByID[key]
		if !ok {
			continue
		}
		infos[i].CPUPercent = parsePercent(row.CPUPerc)
		infos[i].MemUsedBytes = parseFirstBytes(row.MemUsage)
		infos[i].PIDs, _ = strconv.Atoi(strings.TrimSpace(row.PIDs))
		rx, tx := parseNetIO(row.NetIO)
		infos[i].NetRXBytes = rx
		infos[i].NetTXBytes = tx
	}
	return infos, nil
}

func (d *Docker) listContainerIDs(ctx context.Context, filter string) []string {
	output, err := d.runner().Run(ctx, "", "docker", "ps", "-a", "-q", "--filter", filter)
	if err != nil {
		return nil
	}
	return splitLines(string(output))
}

// infraContainerIDs returns the containers that belong to the TinyCloud stack.
// Explicit labels win. When they are absent, the deployer falls back to the
// Compose project that owns its own container, which keeps the sampler working
// for stacks deployed from another Compose file.
func (d *Docker) infraContainerIDs(ctx context.Context) []string {
	if ids := d.listContainerIDs(ctx, "label=tinycloud.infra=true"); len(ids) > 0 {
		return ids
	}
	project := d.ownComposeProject(ctx)
	if project == "" {
		return nil
	}
	return d.listContainerIDs(ctx, "label=com.docker.compose.project="+project)
}

func (d *Docker) ownComposeProject(ctx context.Context) string {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		return ""
	}
	infos, err := d.inspect(ctx, hostname)
	if err != nil || len(infos) == 0 {
		return ""
	}
	return infos[0].ComposeProject
}

// VolumeUsage returns every named Docker volume with its current size. The
// call can be expensive because the daemon walks each volume, so callers
// should use it on a slower schedule than container sampling.
func (d *Docker) VolumeUsage(ctx context.Context) ([]VolumeUsage, error) {
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	output, err := d.runner().Run(callCtx, "", "docker", "system", "df", "-v", "--format", "json")
	if err != nil {
		return nil, err
	}
	var report dockerSystemDF
	if err := json.Unmarshal(output, &report); err != nil {
		return nil, err
	}
	out := make([]VolumeUsage, 0, len(report.Volumes))
	for _, volume := range report.Volumes {
		out = append(out, VolumeUsage{
			Name:   volume.Name,
			Labels: parseDockerLabels(volume.Labels),
			Bytes:  parseHumanBytes(volume.Size),
		})
	}
	return out, nil
}

func parseDockerLabels(raw string) map[string]string {
	out := make(map[string]string)
	for _, pair := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key != "" {
			out[key] = strings.TrimSpace(value)
		}
	}
	return out
}

// dockerPruneUntil keeps a week of unused images and build cache. Recent
// layers stay available for rollbacks and quick rebuilds.
const dockerPruneUntil = "168h"

// PruneDanglingImages removes untagged images older than the retention
// window. It never passes --all, so images referenced by containers,
// including the previous deployment kept for rollback, are never removed.
func (d *Docker) PruneDanglingImages(ctx context.Context) error {
	_, err := d.runner().Run(ctx, "", "docker", "image", "prune", "-f", "--filter", "until="+dockerPruneUntil)
	return err
}

// PruneBuildCache removes build cache older than the retention window.
func (d *Docker) PruneBuildCache(ctx context.Context) error {
	_, err := d.runner().Run(ctx, "", "docker", "builder", "prune", "-f", "--filter", "until="+dockerPruneUntil)
	return err
}

func (d *Docker) ImageExists(ctx context.Context, reference string) bool {
	_, err := d.runner().Run(ctx, "", "docker", "image", "inspect", reference)
	return err == nil
}

func (d *Docker) ImageID(ctx context.Context, reference string) string {
	output, err := d.runner().Run(ctx, "", "docker", "image", "inspect", "--format", "{{.Id}}", reference)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

func (d *Docker) ContainerByName(ctx context.Context, name string) (*ContainerInfo, error) {
	infos, err := d.inspect(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		return nil, nil
	}
	return &infos[0], nil
}

func (d *Docker) RemoveContainer(ctx context.Context, name string) error {
	_, err := d.runner().Run(ctx, "", "docker", "rm", "-f", name)
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "no such container") {
		return err
	}
	return nil
}

func (d *Docker) RunConnector(ctx context.Context, name, network, image, accountID, token string) error {
	args := []string{
		"run", "-d",
		"--name", name,
		"--restart", "unless-stopped",
		"--label", "tinycloud.connector=" + accountID,
		"--label", "tinycloud.connector-token=" + connectorTokenFingerprint(token),
		"--network", network,
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--memory", "256m",
		"--tmpfs", "/tmp",
		"-e", "TUNNEL_TOKEN=" + token,
		image,
		"tunnel", "--no-autoupdate", "run",
	}
	_, err := d.runner().Run(ctx, "", "docker", args...)
	return err
}

func (d *Docker) ConnectorContainers(ctx context.Context) ([]ContainerInfo, error) {
	output, err := d.runner().Run(ctx, "", "docker", "ps", "-a",
		"--filter", "label=tinycloud.connector",
		"--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row dockerPS
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		if row.ID != "" {
			ids = append(ids, row.ID)
		}
	}
	return d.inspect(ctx, ids...)
}

func (d *Docker) NetworkNames(ctx context.Context, prefix string) ([]string, error) {
	output, err := d.runner().Run(ctx, "", "docker", "network", "ls", "--format", "{{.Name}}")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0)
	for _, line := range strings.Split(string(output), "\n") {
		name := strings.TrimSpace(line)
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, "-net") {
			out = append(out, name)
		}
	}
	return out, nil
}

func parsePercent(value string) float64 {
	value = strings.TrimSpace(strings.TrimSuffix(value, "%"))
	parsed, _ := strconv.ParseFloat(value, 64)
	return parsed
}

func parseFirstBytes(value string) int64 {
	first := strings.TrimSpace(strings.SplitN(value, "/", 2)[0])
	return parseHumanBytes(first)
}

func parseNetIO(value string) (int64, int64) {
	parts := strings.SplitN(value, "/", 2)
	if len(parts) != 2 {
		return 0, 0
	}
	return parseHumanBytes(strings.TrimSpace(parts[0])), parseHumanBytes(strings.TrimSpace(parts[1]))
}

func parseHumanBytes(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	multiplier := float64(1)
	units := []struct {
		suffix string
		value  float64
	}{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"B", 1},
	}
	upper := value
	for _, unit := range units {
		if strings.HasSuffix(upper, unit.suffix) {
			multiplier = unit.value
			value = strings.TrimSpace(strings.TrimSuffix(upper, unit.suffix))
			break
		}
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return int64(number * multiplier)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func FormatDigest(reference, imageID string) string {
	if imageID == "" {
		return reference
	}
	return imageID
}

func sanitizeDockerName(value string) string {
	value = strings.ToLower(value)
	var builder strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			builder.WriteRune(r)
		default:
			builder.WriteByte('-')
		}
	}
	out := strings.Trim(builder.String(), "-.")
	if out == "" {
		out = "connector"
	}
	return out
}

func ConnectorName(accountID string) string {
	short := strings.ReplaceAll(accountID, "-", "")
	if len(short) > 12 {
		short = short[:12]
	}
	return "tinycloud-connector-" + sanitizeDockerName(short)
}

func connectorTokenFingerprint(token string) string {
	digest := sha256Hex([]byte(token))
	return digest[:12]
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:])
}
