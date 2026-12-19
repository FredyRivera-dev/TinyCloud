package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const composeConfigArgs = "config"

var (
	composeNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
)

type CommandRunner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

type ResolvedCompose struct {
	Model       map[string]any
	Services    map[string]map[string]any
	RequiredEnv []string
	ComposePath string
	Warnings    []string
}

type NormalizedCompose struct {
	Model  map[string]any
	Digest string
	Plan   []PlanService
}

// ResolveCompose is the only place where repository Compose content is
// converted into a model. The Docker CLI is used with interpolation, path and
// env resolution disabled, so the deployer sees exactly what the repository
// declares and can reject it before any container runs.
func ResolveCompose(ctx context.Context, runner CommandRunner, root, composePath string) (*ResolvedCompose, error) {
	raw, err := os.ReadFile(composePath)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}
	if err := rejectComposeIncludes(raw); err != nil {
		return nil, err
	}
	args := []string{
		"compose",
		"--project-directory", root,
		"-f", composePath,
		"--profile", "*",
		composeConfigArgs,
		"--no-interpolate",
		"--no-path-resolution",
		"--no-env-resolution",
		"--format", "json",
	}
	output, err := runner.Run(ctx, root, "docker", args...)
	if err != nil {
		return nil, fmt.Errorf("docker compose config failed: %w", err)
	}
	var model map[string]any
	if err := json.Unmarshal(output, &model); err != nil {
		return nil, fmt.Errorf("docker compose config returned invalid JSON: %w", err)
	}
	services, err := composeServices(model)
	if err != nil {
		return nil, err
	}
	required, err := RequiredEnvNames(root, composePath, raw)
	if err != nil {
		return nil, err
	}
	return &ResolvedCompose{Model: model, Services: services, RequiredEnv: required, ComposePath: composePath}, nil
}

func composeServices(model map[string]any) (map[string]map[string]any, error) {
	rawServices, ok := model["services"].(map[string]any)
	if !ok || len(rawServices) == 0 {
		return nil, fmt.Errorf("compose model must define at least one service")
	}
	services := make(map[string]map[string]any, len(rawServices))
	for name, raw := range rawServices {
		service, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("compose service %q is not an object", name)
		}
		if !composeNamePattern.MatchString(name) {
			return nil, fmt.Errorf("compose service name %q is invalid", name)
		}
		services[name] = service
	}
	return services, nil
}

func rejectComposeIncludes(raw []byte) error {
	// Include is always rejected: its path resolution differs between Compose
	// versions and it is unnecessary for the supported single-file model.
	var doc map[string]any
	if err := yamlUnmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse compose file: %w", err)
	}
	if _, exists := doc["include"]; exists {
		return fmt.Errorf("compose include is not supported; keep one declarative compose file in the repository")
	}
	return nil
}

// Normalize applies TinyCloud policy to the resolved Compose model and returns
// a safe model plus the service plan used by the change policy.
func Normalize(ctx context.Context, root, projectID, projectSlug, deploymentID, commitSHA string, config Config, resolved *ResolvedCompose, envValues map[string]string) (*NormalizedCompose, error) {
	model, err := deepCopyMap(resolved.Model)
	if err != nil {
		return nil, err
	}
	services, err := composeServices(model)
	if err != nil {
		return nil, err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}

	for _, name := range sortedServiceNames(services) {
		service := services[name]
		configured, managed := config.Services[name]
		if err := injectEnvFileValues(root, resolved.ComposePath, name, service, envValues); err != nil {
			return nil, err
		}
		if err := normalizeService(root, realRoot, projectSlug, commitSHA, name, service, configured, managed); err != nil {
			return nil, err
		}
	}

	// Bind the whole project to one bridge network. Every service joins it; the
	// Cloudflare connector joins it later to reach exposed aliases.
	networkName := ProjectNetwork(projectSlug)
	networks, _ := model["networks"].(map[string]any)
	if networks != nil {
		for networkName, raw := range networks {
			network, _ := raw.(map[string]any)
			if network == nil {
				return nil, fmt.Errorf("compose network %q is not an object", networkName)
			}
			if external, _ := network["external"].(bool); external {
				return nil, fmt.Errorf("compose network %q is external", networkName)
			}
			if driver, _ := network["driver"].(string); driver != "" && driver != "bridge" {
				return nil, fmt.Errorf("compose network %q uses unsupported driver %q", networkName, driver)
			}
		}
	}
	model["networks"] = map[string]any{
		"default": map[string]any{
			"name":   networkName,
			"driver": "bridge",
		},
	}

	for _, name := range sortedServiceNames(services) {
		service := services[name]
		configured, managed := config.Services[name]
		service["networks"] = map[string]any{
			"default": routeAliases(projectSlug, name, managed && configured.Type == "app"),
		}
		applyResources(service, configured, managed)
		addLabels(service, projectID, projectSlug, deploymentID, name)
		applyLogging(service)
		if _, exists := service["restart"]; !exists {
			service["restart"] = "unless-stopped"
		}
	}
	model["name"] = ProjectName(projectSlug)

	if err := validateVolumes(model, projectSlug); err != nil {
		return nil, err
	}
	if err := validateFileObjects(model, realRoot); err != nil {
		return nil, err
	}

	// Required names come from the raw compose file. Scanning the resolved
	// model again can turn escaped dollars into fake references, depending on
	// the Compose version and the resolution mode. env_file values are checked
	// and replaced by injectEnvFileValues above.
	for _, name := range resolved.RequiredEnv {
		if _, ok := envValues[name]; !ok {
			return nil, fmt.Errorf("environment variable %s is required but has no value in TinyCloud", name)
		}
	}

	digestRaw, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(digestRaw)
	return &NormalizedCompose{
		Model:  model,
		Digest: hex.EncodeToString(sum[:]),
		Plan:   PlanFromCompose(model, config),
	}, nil
}

// injectEnvFileValues replaces env_file declarations with explicit values
// supplied through the TinyCloud UI. Values in the repository env_file are
// never read; only its variable names are discovered.
func injectEnvFileValues(root, composePath, name string, service map[string]any, values map[string]string) error {
	raw, exists := service["env_file"]
	if !exists {
		return nil
	}
	var files []string
	switch list := raw.(type) {
	case string:
		files = append(files, list)
	case []any:
		for _, item := range list {
			switch entry := item.(type) {
			case string:
				files = append(files, entry)
			case map[string]any:
				if text, ok := entry["path"].(string); ok {
					files = append(files, text)
				}
			}
		}
	default:
		return fmt.Errorf("service %s env_file must be a string or an array", name)
	}
	names := map[string]bool{}
	for _, file := range files {
		file = strings.TrimSpace(file)
		if file == "" || filepath.IsAbs(file) {
			return fmt.Errorf("service %s env_file %q must be inside the repository", name, file)
		}
		candidate := filepath.Join(filepath.Dir(composePath), filepath.FromSlash(file))
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			realRoot = root
		}
		realCandidate, err := filepath.EvalSymlinks(candidate)
		if err != nil || !isInside(realRoot, realCandidate) {
			return fmt.Errorf("service %s env_file %q must be inside the repository", name, file)
		}
		readEnvNames(realCandidate, names)
	}
	if len(names) == 0 {
		return nil
	}
	environment := map[string]any{}
	switch current := service["environment"].(type) {
	case map[string]any:
		for key, value := range current {
			environment[key] = value
		}
	case []any:
		for _, item := range current {
			text, _ := item.(string)
			key, value, _ := strings.Cut(text, "=")
			environment[key] = value
		}
	}
	for key := range names {
		if _, present := environment[key]; present {
			continue
		}
		if _, ok := values[key]; !ok {
			return fmt.Errorf("environment variable %s is required by service %s but has no value in TinyCloud", key, name)
		}
		// Keep the value out of the stored Compose model. Compose interpolates
		// it from the short-lived env-file handed to `compose up`.
		environment[key] = "${" + key + "}"
	}
	service["environment"] = environment
	return nil
}

func normalizeService(root, realRoot, projectSlug, commitSHA, name string, service map[string]any, configured ServiceConfig, managed bool) error {
	if _, exists := service["container_name"]; exists {
		return fmt.Errorf("service %s sets container_name; fixed container names are not allowed", name)
	}
	for _, key := range []string{"network_mode", "pid", "ipc", "uts", "userns_mode", "volumes_from", "links", "external_links", "extra_hosts", "dns", "dns_search", "dns_opt", "sysctls", "devices", "device_cgroup_rules"} {
		if _, exists := service[key]; exists {
			return fmt.Errorf("service %s uses unsupported option %s", name, key)
		}
	}
	if privileged, _ := service["privileged"].(bool); privileged {
		return fmt.Errorf("service %s is privileged", name)
	}
	if capAdd, exists := service["cap_add"]; exists && capAdd != nil {
		return fmt.Errorf("service %s adds Linux capabilities", name)
	}
	if securityOpt, exists := service["security_opt"]; exists {
		if list, ok := securityOpt.([]any); ok && len(list) > 0 {
			return fmt.Errorf("service %s sets security_opt; the deployer controls the container security profile", name)
		}
	}
	if deploy, ok := service["deploy"].(map[string]any); ok {
		if replicas, ok := deploy["replicas"]; ok {
			if count, ok := integer(replicas); !ok || count > 1 {
				return fmt.Errorf("service %s sets deploy.replicas; only one instance per service is supported", name)
			}
		}
		if mode, _ := deploy["mode"].(string); mode == "global" {
			return fmt.Errorf("service %s uses deploy.mode=global", name)
		}
	}
	if _, exists := service["ports"]; exists {
		if managed && configured.Type == "database" {
			return fmt.Errorf("database service %s must not publish ports", name)
		}
		delete(service, "ports")
	}
	// Compose `expose` only documents container ports inside the project
	// network; it never publishes them on the host. Databases can use it, so
	// the normalized model simply drops it. Host publishing is `ports`, which
	// is still rejected for databases above.
	if _, exists := service["expose"]; exists {
		delete(service, "expose")
	}

	delete(service, "env_file")
	// The resolved model includes every profile; TinyCloud manages the full
	// project and must not silently skip a profiled service at `up` time.
	delete(service, "profiles")
	if err := normalizeVolumes(service, name); err != nil {
		return err
	}
	if err := normalizeBuild(root, realRoot, service, name); err != nil {
		return err
	}
	if build, ok := service["build"].(map[string]any); ok && build != nil {
		service["image"] = ImageTag(projectSlug, name, commitSHA)
	}
	if err := normalizeConfigs(service, name, realRoot); err != nil {
		return err
	}
	return nil
}

func normalizeVolumes(service map[string]any, name string) error {
	raw, exists := service["volumes"]
	if !exists {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("service %s volumes must be an array", name)
	}
	for _, item := range list {
		switch value := item.(type) {
		case string:
			parts := strings.Split(value, ":")
			if len(parts) < 2 {
				return fmt.Errorf("service %s has an anonymous volume at %q; use a named volume instead", name, value)
			}
			source := parts[0]
			if !composeNamePattern.MatchString(source) || strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~") {
				return fmt.Errorf("service %s bind-mounts host path %q; only named volumes and tmpfs are allowed. Use a named volume and copy the data into it", name, source)
			}
		case map[string]any:
			kind, _ := value["type"].(string)
			source, _ := value["source"].(string)
			if kind == "tmpfs" {
				continue
			}
			if kind == "bind" {
				return fmt.Errorf("service %s bind-mounts host path %q; only named volumes and tmpfs are allowed. Use a named volume and copy the data into it", name, source)
			}
			if kind != "" && kind != "volume" {
				return fmt.Errorf("service %s uses a %s mount; only named volumes and tmpfs are allowed", name, kind)
			}
			if _, exists := value["bind"]; exists {
				return fmt.Errorf("service %s bind-mounts host path %q; only named volumes and tmpfs are allowed. Use a named volume and copy the data into it", name, source)
			}
			if source == "" || !composeNamePattern.MatchString(source) {
				return fmt.Errorf("service %s has an anonymous or invalid volume source; use a named volume instead", name)
			}
			if _, exists := value["volume"]; !exists {
				return fmt.Errorf("service %s volume %s must be declared as a named volume", name, source)
			}
		default:
			return fmt.Errorf("service %s has an invalid volume entry", name)
		}
	}
	return nil
}

func normalizeBuild(root, realRoot string, service map[string]any, name string) error {
	raw, exists := service["build"]
	if !exists {
		return nil
	}
	build, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("service %s build must be an object", name)
	}
	contextValue, _ := build["context"].(string)
	if contextValue == "" {
		contextValue = "."
	}
	if isRemotePath(contextValue) {
		return fmt.Errorf("service %s build context is remote; only paths inside the repository are allowed", name)
	}
	if !isSafeContextPath(contextValue) {
		return fmt.Errorf("service %s build context %q must be relative and inside the repository", name, contextValue)
	}
	contextPath := filepath.Join(root, filepath.FromSlash(contextValue))
	if !isInside(realRoot, contextPath) {
		return fmt.Errorf("service %s build context is outside the repository", name)
	}
	if realContext, err := filepath.EvalSymlinks(contextPath); err == nil && !isInside(realRoot, realContext) {
		return fmt.Errorf("service %s build context resolves outside the repository", name)
	}
	if info, err := os.Stat(contextPath); err != nil || !info.IsDir() {
		return fmt.Errorf("service %s build context %q does not exist", name, contextValue)
	}
	if dockerfile, _ := build["dockerfile"].(string); dockerfile != "" {
		if !isSafeRelativePath(dockerfile) {
			return fmt.Errorf("service %s dockerfile must be a relative path inside the build context", name)
		}
		filePath := filepath.Join(contextPath, filepath.FromSlash(dockerfile))
		if !isInside(realRoot, filePath) {
			return fmt.Errorf("service %s dockerfile is outside the repository", name)
		}
	}
	if additional, exists := build["additional_contexts"]; exists && additional != nil {
		switch values := additional.(type) {
		case []any:
			for _, item := range values {
				text, _ := item.(string)
				_, value, _ := strings.Cut(text, "=")
				if value == "" {
					value = text
				}
				if isRemotePath(value) || !isSafeContextPath(value) {
					return fmt.Errorf("service %s additional build context %q is external", name, text)
				}
			}
		case map[string]any:
			for key, rawValue := range values {
				text, _ := rawValue.(string)
				if isRemotePath(text) || !isSafeContextPath(text) {
					return fmt.Errorf("service %s additional build context %q is external", name, key)
				}
			}
		}
	}
	if ssh, exists := build["ssh"]; exists && ssh != nil {
		return fmt.Errorf("service %s requests SSH build forwarding", name)
	}
	if secrets, exists := build["secrets"]; exists && secrets != nil {
		return fmt.Errorf("service %s requests build secrets", name)
	}
	return nil
}

func normalizeConfigs(service map[string]any, name string, realRoot string) error {
	for _, key := range []string{"configs", "secrets"} {
		raw, exists := service[key]
		if !exists {
			continue
		}
		list, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("service %s %s must be an array", name, key)
		}
		for _, item := range list {
			switch value := item.(type) {
			case string:
				continue
			case map[string]any:
				if external, _ := value["external"].(bool); external {
					return fmt.Errorf("service %s uses an external %s", name, key)
				}
				if source, _ := value["source"].(string); source != "" && !composeNamePattern.MatchString(source) {
					return fmt.Errorf("service %s has an invalid %s source", name, key)
				}
			}
		}
	}
	return nil
}

func validateVolumes(model map[string]any, projectSlug string) error {
	rawVolumes, _ := model["volumes"].(map[string]any)
	for name, raw := range rawVolumes {
		volume, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("compose volume %q is not an object", name)
		}
		if external, _ := volume["external"].(bool); external {
			return fmt.Errorf("compose volume %q is external", name)
		}
		if driver, _ := volume["driver"].(string); driver != "" && driver != "local" {
			return fmt.Errorf("compose volume %q uses unsupported driver %q", name, driver)
		}
		if rawOpts, exists := volume["driver_opts"]; exists {
			device := ""
			if opts, ok := rawOpts.(map[string]any); ok {
				device, _ = opts["device"].(string)
			}
			if device != "" {
				return fmt.Errorf("compose volume %q is a host path volume disguised as a named volume: driver_opts.device is %q. Host path volumes are not allowed. Use a named volume without driver_opts and copy the existing data into it", name, device)
			}
			return fmt.Errorf("compose volume %q sets driver_opts, so it is a custom volume and not a TinyCloud named volume. Custom volume options and host paths are not allowed; use a named volume without driver_opts", name)
		}
		// Compose config expands named volumes to include a project-derived
		// name. Drop it so the volume is scoped by the deployer's project name
		// and cannot point at another project's data.
		delete(volume, "name")
		volume["labels"] = map[string]any{"tinycloud.project": projectSlug}
	}
	return nil
}

func validateFileObjects(model map[string]any, realRoot string) error {
	for _, key := range []string{"configs", "secrets"} {
		raw, _ := model[key].(map[string]any)
		for name, rawObject := range raw {
			object, ok := rawObject.(map[string]any)
			if !ok {
				return fmt.Errorf("compose %s %q is not an object", key, name)
			}
			if external, _ := object["external"].(bool); external {
				return fmt.Errorf("compose %s %q is external", key, name)
			}
			file, _ := object["file"].(string)
			if file == "" {
				continue
			}
			if !isSafeRelativePath(file) || !isInside(realRoot, filepath.Join(realRoot, filepath.FromSlash(file))) {
				return fmt.Errorf("compose %s %q file is outside the repository", key, name)
			}
		}
	}
	return nil
}

func applyResources(service map[string]any, config ServiceConfig, managed bool) {
	if !managed || config.Resources == nil {
		return
	}
	if config.Resources.CPU > 0 {
		service["cpus"] = strconv.FormatFloat(config.Resources.CPU, 'f', -1, 64)
	}
	if config.Resources.Memory != "" {
		service["mem_limit"] = config.Resources.Memory
		service["mem_reservation"] = config.Resources.Memory
	}
	// resources.storage is declarative metadata. TinyCloud does not enforce
	// disk quotas, so nothing is applied here; the change plan tells the
	// operator that the policy is recorded but not enforced.
}

func addLabels(service map[string]any, projectID, projectSlug, deploymentID, name string) {
	labels := map[string]any{}
	switch existing := service["labels"].(type) {
	case map[string]any:
		for key, value := range existing {
			labels[key] = value
		}
	case []any:
		for _, item := range existing {
			text, _ := item.(string)
			key, value, _ := strings.Cut(text, "=")
			labels[key] = value
		}
	}
	labels["tinycloud.managed"] = "true"
	labels["tinycloud.project"] = projectSlug
	labels["tinycloud.project-id"] = projectID
	labels["tinycloud.deployment-id"] = deploymentID
	labels["tinycloud.service"] = name
	service["labels"] = labels
}

func applyLogging(service map[string]any) {
	service["logging"] = map[string]any{
		"driver": "json-file",
		"options": map[string]any{
			"max-size": "10m",
			"max-file": "3",
		},
	}
}

func routeAliases(projectSlug, service string, exposed bool) map[string]any {
	network := map[string]any{}
	if exposed {
		network["aliases"] = []any{"tc-" + projectSlug + "-" + service}
	}
	return network
}

func ProjectName(slug string) string           { return "tc-" + slug }
func ProjectNetwork(slug string) string        { return "tc-" + slug + "-net" }
func ServiceAlias(slug, service string) string { return "tc-" + slug + "-" + service }
func ImageTag(slug, service, sha string) string {
	short := sha
	if len(short) > 12 {
		short = short[:12]
	}
	if short == "" {
		short = "latest"
	}
	return "tinycloud/" + slug + "-" + service + ":" + short
}

func IsServiceAlias(value string) bool {
	return strings.HasPrefix(value, "tc-")
}

// Relabel rewrites deployment labels on a stored normalized model. Used by
// rollbacks so container samples and ownership point at the new deployment.
func Relabel(model map[string]any, projectID, projectSlug, deploymentID string) (map[string]any, error) {
	copy, err := deepCopyMap(model)
	if err != nil {
		return nil, err
	}
	services, err := composeServices(copy)
	if err != nil {
		return nil, err
	}
	for _, name := range sortedServiceNames(services) {
		addLabels(services[name], projectID, projectSlug, deploymentID, name)
	}
	copy["name"] = ProjectName(projectSlug)
	return copy, nil
}

func EncodeCompose(model map[string]any) ([]byte, error) {
	return yamlMarshal(model)
}

func sortedServiceNames(services map[string]map[string]any) []string {
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func deepCopyMap(input map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var output map[string]any
	if err := json.Unmarshal(raw, &output); err != nil {
		return nil, err
	}
	return output, nil
}

func isRemotePath(value string) bool {
	return strings.Contains(value, "://") || strings.HasPrefix(value, "git@")
}

func yamlUnmarshal(raw []byte, out any) error {
	return yaml.Unmarshal(raw, out)
}

func yamlMarshal(value any) ([]byte, error) {
	return yaml.Marshal(value)
}
