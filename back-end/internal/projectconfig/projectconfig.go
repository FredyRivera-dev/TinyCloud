// Package projectconfig detects TinyCloud policy suggestions from a static
// Docker Compose file and validates tinycloud.json against that Compose file.
// It never executes Docker or Docker Compose.
package projectconfig

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"tinycloud/backend/internal/deploy"
)

const (
	MaxComposeBytes = 256 * 1024
	MaxConfigBytes  = 64 * 1024
)

// ComposeCandidates matches Docker Compose default file precedence.
var ComposeCandidates = []string{
	"compose.yaml",
	"compose.yml",
	"docker-compose.yml",
	"docker-compose.yaml",
}

var (
	engineByImage = map[string]string{
		"postgres":                  "postgres",
		"postgresql":                "postgres",
		"postgis":                   "postgres",
		"pgvector":                  "postgres",
		"mysql":                     "mysql",
		"mysql-server":              "mysql",
		"mariadb":                   "mariadb",
		"mariadb-server":            "mariadb",
		"mongo":                     "mongodb",
		"mongodb":                   "mongodb",
		"mongodb-community-server":  "mongodb",
		"mongodb-enterprise-server": "mongodb",
		"valkey":                    "valkey",
		"valkey-server":             "valkey",
		"valkey-bundle":             "valkey",
		"redis":                     "redis",
		"redis-stack":               "redis",
		"redis-stack-server":        "redis",
	}
	infraImageBases = map[string]bool{
		"autoheal":            true,
		"certbot":             true,
		"cloudflared":         true,
		"docker-socket-proxy": true,
		"tailscale":           true,
		"traefik":             true,
		"watchtower":          true,
	}
	serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	byteSizeString     = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*([a-zA-Z]*)$`)
	portRangeString    = regexp.MustCompile(`^(\d+)-(\d+)$`)

	byteSizeUnits = map[string]string{
		"":    "B",
		"B":   "B",
		"K":   "KiB",
		"KB":  "KiB",
		"KIB": "KiB",
		"KI":  "KiB",
		"M":   "MiB",
		"MB":  "MiB",
		"MIB": "MiB",
		"MI":  "MiB",
		"G":   "GiB",
		"GB":  "GiB",
		"GIB": "GiB",
		"GI":  "GiB",
		"T":   "TiB",
		"TB":  "TiB",
		"TIB": "TiB",
		"TI":  "TiB",
	}
)

// Preview is the response shape for GET .../source/compose-preview.
type Preview struct {
	Repo        string    `json:"repo"`
	Branch      string    `json:"branch"`
	ComposeFile string    `json:"compose_file"`
	Services    []Service `json:"services"`
	Zones       []string  `json:"zones"`
	Warnings    []string  `json:"warnings"`
}

// Service is one detected Compose service and its suggested TinyCloud policy.
type Service struct {
	Name      string            `json:"name"`
	Source    string            `json:"source"`
	Type      string            `json:"type"`
	Engine    string            `json:"engine"`
	Ports     []int             `json:"ports"`
	Resources *Resources        `json:"resources,omitempty"`
	Volumes   []SuggestedVolume `json:"volumes"`
	Warnings  []string          `json:"warnings"`
}

// Resources mirrors the optional resource limits in tinycloud.json.
type Resources struct {
	CPU     float64 `json:"cpu,omitempty"`
	Memory  string  `json:"memory,omitempty"`
	Storage string  `json:"storage,omitempty"`
}

// SuggestedVolume is a named volume with the default TinyCloud policy.
type SuggestedVolume struct {
	Name   string `json:"name"`
	Size   string `json:"size"`
	Backup bool   `json:"backup"`
}

// Issue is a validation error or warning returned to the UI.
type Issue struct {
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// ValidationResult is the response shape for POST .../source/config/validate.
type ValidationResult struct {
	Valid    bool    `json:"valid"`
	Errors   []Issue `json:"errors"`
	Warnings []Issue `json:"warnings"`
}

// Document is the statically parsed Compose file used for previews and
// validation. It keeps the service list in Compose file order.
type Document struct {
	File         string
	Include      bool
	Services     []Service
	Warnings     []string
	serviceNames map[string]bool
}

func (d *Document) HasService(name string) bool {
	if d == nil {
		return false
	}
	return d.serviceNames[name]
}

type volumeDefinition struct {
	external      bool
	driver        string
	hasDriverOpts bool
}

type mountInfo struct {
	kind   string
	source string
	target string
}

type portSets struct {
	targets   []int
	published []int
	random    []int
}

// Parse analyzes a Compose file statically. Detection follows the same rules
// as the CLI wizard, including image aliases, ports, limits and named volumes.
func Parse(composeFile string, raw []byte) (*Document, error) {
	if len(raw) > MaxComposeBytes {
		return nil, fmt.Errorf("compose file is larger than 256 KiB")
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("compose file is not valid YAML: %w", err)
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		return nil, fmt.Errorf("compose file is empty")
	}
	docNode := resolveNode(root.Content[0])
	if docNode == nil || docNode.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("compose file is not a YAML mapping")
	}
	var document map[string]any
	if err := docNode.Decode(&document); err != nil {
		return nil, fmt.Errorf("compose file is not valid YAML: %w", err)
	}
	if document == nil {
		return nil, fmt.Errorf("compose file is not a YAML mapping")
	}

	_, include := document["include"]
	rawServices, hasServices := document["services"]
	var servicesMap map[string]any
	if hasServices && rawServices != nil {
		var ok bool
		servicesMap, ok = rawServices.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("compose file services must be a mapping")
		}
	} else if !include {
		return nil, fmt.Errorf("compose file has no services")
	}
	if servicesMap == nil {
		servicesMap = map[string]any{}
	}

	declaredVolumes := map[string]bool{}
	volumeDefs := map[string]volumeDefinition{}
	if rawVolumes, ok := document["volumes"].(map[string]any); ok {
		for name, value := range rawVolumes {
			declaredVolumes[name] = true
			def := volumeDefinition{}
			if record := asRecord(value); record != nil {
				def.external = isExternal(record["external"])
				def.driver, _ = record["driver"].(string)
				_, def.hasDriverOpts = record["driver_opts"]
			}
			volumeDefs[name] = def
		}
	}

	doc := &Document{
		File:         composeFile,
		Include:      include,
		Services:     make([]Service, 0, len(servicesMap)),
		Warnings:     []string{},
		serviceNames: make(map[string]bool, len(servicesMap)),
	}
	if include {
		doc.Warnings = append(doc.Warnings, "compose include is not supported; keep one declarative compose file in the repository.")
	}
	volumeNames := sortedKeys(volumeDefs)
	for _, name := range volumeNames {
		def := volumeDefs[name]
		if def.external {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("compose volume %q is external; TinyCloud only supports project-managed named volumes.", name))
		}
		if def.driver != "" && def.driver != "local" {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("compose volume %q uses unsupported driver %q; TinyCloud supports the local driver.", name, def.driver))
		}
		if def.hasDriverOpts {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("compose volume %q sets driver_opts; custom volume options and host paths are not allowed.", name))
		}
	}

	order := serviceOrder(docNode, servicesMap)
	suggestedVolumes := map[string]bool{}
	for _, name := range order {
		doc.serviceNames[name] = true
		definition := asRecord(servicesMap[name])
		if definition == nil {
			definition = map[string]any{}
		}
		doc.Services = append(doc.Services, buildService(name, definition, declaredVolumes, suggestedVolumes))
	}
	for name := range servicesMap {
		if !doc.serviceNames[name] {
			doc.serviceNames[name] = true
			definition := asRecord(servicesMap[name])
			if definition == nil {
				definition = map[string]any{}
			}
			doc.Services = append(doc.Services, buildService(name, definition, declaredVolumes, suggestedVolumes))
		}
	}
	return doc, nil
}

// BuildPreview wraps a parsed Compose document with the repository metadata and
// linked Cloudflare zone names.
func BuildPreview(doc *Document, repo, branch string, zones []string) Preview {
	services := make([]Service, len(doc.Services))
	copy(services, doc.Services)
	warnings := append([]string{}, doc.Warnings...)
	if warnings == nil {
		warnings = []string{}
	}
	zoneList := append([]string{}, zones...)
	if zoneList == nil {
		zoneList = []string{}
	}
	return Preview{
		Repo:        repo,
		Branch:      branch,
		ComposeFile: doc.File,
		Services:    services,
		Zones:       zoneList,
		Warnings:    warnings,
	}
}

// ValidateConfig validates tinycloud.json with the deployer schema and against
// the detected Compose file and linked Cloudflare zones.
func ValidateConfig(raw []byte, doc *Document, zones []string) ValidationResult {
	result := ValidationResult{
		Valid:    false,
		Errors:   []Issue{},
		Warnings: []Issue{},
	}
	addError := func(path, message string) {
		result.Errors = append(result.Errors, Issue{Path: path, Message: message})
	}
	addWarning := func(path, message string) {
		result.Warnings = append(result.Warnings, Issue{Path: path, Message: message})
	}

	if doc == nil {
		addError("compose", "Compose file could not be analyzed.")
		return result
	}
	if len(raw) > MaxConfigBytes {
		addError("", "tinycloud.json must be 64 KiB or smaller.")
		return result
	}
	if doc.Include {
		addError("compose", "compose include is not supported; keep one declarative compose file in the repository.")
	}

	cfg, diagnostics := deploy.ParseConfig(raw)
	hasSchemaErrors := false
	for _, diagnostic := range diagnostics {
		switch diagnostic.Level {
		case "error":
			hasSchemaErrors = true
			addError(diagnostic.Path, diagnostic.Message)
		case "warning":
			addWarning(diagnostic.Path, diagnostic.Message)
		}
	}
	if hasSchemaErrors {
		return result
	}

	if cfg.Compose != doc.File {
		addError("compose", fmt.Sprintf("compose must be %q to match the detected Compose file.", doc.File))
	}
	if len(cfg.Services) == 0 {
		addError("services", "at least one service must be configured.")
	}

	names := make([]string, 0, len(cfg.Services))
	for name := range cfg.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	normalizedZones := normalizeZones(zones)
	for _, name := range names {
		service := cfg.Services[name]
		if !doc.HasService(name) {
			addError("services."+name, "service is not defined in the Compose file.")
		}
		for index, expose := range service.Expose {
			if !domainInZones(expose.Domain, normalizedZones) {
				addError(
					fmt.Sprintf("services.%s.expose[%d].domain", name, index),
					fmt.Sprintf("domain %s must belong to a linked Cloudflare zone.", expose.Domain),
				)
			}
		}
	}

	composeNames := make([]string, 0, len(doc.serviceNames))
	for name := range doc.serviceNames {
		composeNames = append(composeNames, name)
	}
	sort.Strings(composeNames)
	for _, name := range composeNames {
		if _, configured := cfg.Services[name]; !configured {
			addWarning("services."+name, "is not described in tinycloud.json")
		}
	}

	result.Valid = len(result.Errors) == 0
	return result
}

func buildService(name string, definition map[string]any, declaredVolumes map[string]bool, suggestedVolumes map[string]bool) Service {
	image, _ := definition["image"].(string)
	base := ""
	engine := ""
	isInfra := false
	if image != "" {
		base = imageBaseName(image)
		engine = engineByImage[base]
		isInfra = infraImageBases[base]
	}

	hasBuild := false
	if build, exists := definition["build"]; exists && build != nil {
		switch build.(type) {
		case string, map[string]any:
			hasBuild = true
		}
	}
	rawPorts, _ := definition["ports"].([]any)
	publishesHostPorts := len(rawPorts) > 0

	suggestedType := "skip"
	switch {
	case isInfra:
		suggestedType = "skip"
	case engine != "":
		suggestedType = "database"
	case hasBuild || publishesHostPorts:
		suggestedType = "app"
	}

	ports := extractPorts(definition)
	mounts := extractMounts(definition, declaredVolumes)

	warnings := []string{}
	if !serviceNamePattern.MatchString(name) {
		warnings = append(warnings, "service name is invalid for tinycloud.json; rename it in the Compose file.")
	}
	if _, hasExtends := definition["extends"]; hasExtends && definition["extends"] != nil {
		warnings = append(warnings, "extends is not resolved statically; detected settings may be incomplete.")
	}
	if publishesHostPorts {
		description := describeHostPorts(ports)
		if engine != "" {
			warnings = append(warnings, fmt.Sprintf("publishes %s to the host; TinyCloud ignores host ports and database services are internal, so remove the ports mapping.", description))
		} else {
			warnings = append(warnings, fmt.Sprintf("publishes %s to the host; TinyCloud ignores host ports and routes public traffic through expose.", description))
		}
	}
	for _, mount := range mounts {
		switch mount.kind {
		case "bind":
			source := mount.source
			if source == "" {
				source = "(unknown)"
			}
			warnings = append(warnings, fmt.Sprintf("uses the bind mount %q. TinyCloud cannot size or back up bind mounts. Prefer a named volume.", source))
		case "anonymous":
			target := mount.target
			if target == "" {
				target = "(unknown)"
			}
			warnings = append(warnings, fmt.Sprintf("uses the anonymous volume %q. Use a named volume so TinyCloud can apply size and backup policy.", target))
		case "other":
			warnings = append(warnings, fmt.Sprintf("uses the volume %q, which is not declared in the top-level volumes. Declare it as a named volume.", mount.source))
		}
	}

	volumes := []SuggestedVolume{}
	for _, mount := range mounts {
		if mount.kind != "volume" || mount.source == "" {
			continue
		}
		if suggestedVolumes[mount.source] {
			continue
		}
		suggestedVolumes[mount.source] = true
		size := "1GiB"
		switch engine {
		case "postgres", "mysql", "mariadb", "mongodb":
			size = "10GiB"
		}
		volumes = append(volumes, SuggestedVolume{
			Name:   mount.source,
			Size:   size,
			Backup: engine != "",
		})
	}

	if ports.targets == nil {
		ports.targets = []int{}
	}
	return Service{
		Name:      name,
		Source:    serviceSource(image, definition),
		Type:      suggestedType,
		Engine:    engine,
		Ports:     ports.targets,
		Resources: extractResources(definition),
		Volumes:   volumes,
		Warnings:  warnings,
	}
}

func serviceOrder(docNode *yaml.Node, servicesMap map[string]any) []string {
	order := make([]string, 0, len(servicesMap))
	seen := make(map[string]bool, len(servicesMap))
	node := mappingValue(docNode, "services")
	node = resolveNode(node)
	if node != nil && node.Kind == yaml.MappingNode {
		for index := 0; index+1 < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Value == "<<" {
				continue
			}
			name := key.Value
			if _, exists := servicesMap[name]; !exists || seen[name] {
				continue
			}
			seen[name] = true
			order = append(order, name)
		}
	}
	remaining := make([]string, 0)
	for name := range servicesMap {
		if !seen[name] {
			remaining = append(remaining, name)
		}
	}
	sort.Strings(remaining)
	return append(order, remaining...)
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if resolveNode(mapping.Content[index]).Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func resolveNode(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

func serviceSource(image string, definition map[string]any) string {
	if image != "" {
		return image
	}
	build, exists := definition["build"]
	if !exists || build == nil {
		return "no image"
	}
	contextValue := "."
	switch typed := build.(type) {
	case string:
		if typed != "" {
			contextValue = typed
		}
	case map[string]any:
		if value, ok := typed["context"].(string); ok && value != "" {
			contextValue = value
		}
	}
	return "build: " + contextValue
}

func imageBaseName(image string) string {
	withoutDigest := image
	if index := strings.IndexByte(image, '@'); index >= 0 {
		withoutDigest = image[:index]
	}
	lastSegment := withoutDigest
	if index := strings.LastIndexByte(withoutDigest, '/'); index >= 0 {
		lastSegment = withoutDigest[index+1:]
	}
	if index := strings.IndexByte(lastSegment, ':'); index >= 0 {
		lastSegment = lastSegment[:index]
	}
	return strings.ToLower(lastSegment)
}

func extractResources(definition map[string]any) *Resources {
	resources := &Resources{}
	if deployMap := asRecord(definition["deploy"]); deployMap != nil {
		if deployResources := asRecord(deployMap["resources"]); deployResources != nil {
			if limits := asRecord(deployResources["limits"]); limits != nil {
				if cpu, ok := positiveNumber(limits["cpus"]); ok {
					resources.CPU = cpu
				}
				if memory, ok := normalizeByteSize(limits["memory"]); ok {
					resources.Memory = memory
				}
			}
		}
	}
	if resources.CPU == 0 {
		if cpu, ok := positiveNumber(definition["cpus"]); ok {
			resources.CPU = cpu
		}
	}
	if resources.Memory == "" {
		if memory, ok := normalizeByteSize(definition["mem_limit"]); ok {
			resources.Memory = memory
		}
	}
	if storageOpt := asRecord(definition["storage_opt"]); storageOpt != nil {
		if storage, ok := normalizeByteSize(storageOpt["size"]); ok {
			resources.Storage = storage
		}
	}
	if resources.CPU == 0 && resources.Memory == "" && resources.Storage == "" {
		return nil
	}
	return resources
}

func extractPorts(definition map[string]any) portSets {
	mapped := extractPortSets(definition["ports"], "ports")
	exposed := extractPortSets(definition["expose"], "expose")
	targets := make([]int, 0, len(mapped.targets)+len(exposed.targets))
	seen := map[int]bool{}
	for _, port := range append(append([]int{}, mapped.targets...), exposed.targets...) {
		if seen[port] {
			continue
		}
		seen[port] = true
		targets = append(targets, port)
	}
	return portSets{
		targets:   targets,
		published: uniqueInts(mapped.published),
		random:    uniqueInts(mapped.random),
	}
}

func extractPortSets(entries any, kind string) portSets {
	result := portSets{}
	list, _ := entries.([]any)
	for _, entry := range list {
		parsed := parsePortEntry(entry, kind)
		result.targets = append(result.targets, parsed.targets...)
		result.published = append(result.published, parsed.published...)
		result.random = append(result.random, parsed.random...)
	}
	result.targets = uniqueInts(result.targets)
	result.published = uniqueInts(result.published)
	result.random = uniqueInts(result.random)
	return result
}

func parsePortEntry(entry any, kind string) portSets {
	empty := portSets{}
	if record := asRecord(entry); record != nil {
		targets := parsePortList(record["target"])
		if kind == "expose" {
			return portSets{targets: targets}
		}
		published := parsePortList(record["published"])
		random := []int(nil)
		if len(published) == 0 {
			random = targets
		}
		return portSets{targets: targets, published: published, random: random}
	}
	if number, ok := parsePortNumber(entry); ok {
		if kind == "expose" {
			return portSets{targets: []int{number}}
		}
		return portSets{targets: []int{number}, random: []int{number}}
	}
	text, ok := entry.(string)
	if !ok {
		return empty
	}
	host, container := splitPortSpec(text)
	targets := expandPortRange(container)
	if kind == "expose" {
		return portSets{targets: targets}
	}
	if host == "" {
		return portSets{targets: targets, random: targets}
	}
	return portSets{targets: targets, published: expandPortRange(host)}
}

func parsePortList(value any) []int {
	if number, ok := parsePortNumber(value); ok {
		return []int{number}
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	return expandPortRange(text)
}

func parsePortNumber(value any) (int, bool) {
	var parsed int
	switch typed := value.(type) {
	case int:
		parsed = typed
	case int8:
		parsed = int(typed)
	case int16:
		parsed = int(typed)
	case int32:
		parsed = int(typed)
	case int64:
		parsed = int(typed)
	case uint:
		parsed = int(typed)
	case uint8:
		parsed = int(typed)
	case uint16:
		parsed = int(typed)
	case uint32:
		parsed = int(typed)
	case uint64:
		if typed > 65535 {
			return 0, false
		}
		parsed = int(typed)
	case float32:
		f := float64(typed)
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < 1 || f > 65535 {
			return 0, false
		}
		parsed = int(f)
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || typed != math.Trunc(typed) || typed < 1 || typed > 65535 {
			return 0, false
		}
		parsed = int(typed)
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0, false
		}
		parsed = number
	default:
		return 0, false
	}
	if parsed < 1 || parsed > 65535 {
		return 0, false
	}
	return parsed, true
}

func expandPortRange(value string) []int {
	trimmed := strings.TrimSpace(value)
	if number, ok := parsePortNumber(trimmed); ok {
		return []int{number}
	}
	match := portRangeString.FindStringSubmatch(trimmed)
	if match == nil {
		return nil
	}
	start, errStart := strconv.Atoi(match[1])
	end, errEnd := strconv.Atoi(match[2])
	if errStart != nil || errEnd != nil || start < 1 || end > 65535 || end < start {
		return nil
	}
	if end-start+1 > 1000 {
		return []int{start, end}
	}
	ports := make([]int, 0, end-start+1)
	for port := start; port <= end; port++ {
		ports = append(ports, port)
	}
	return ports
}

func splitPortSpec(value string) (string, string) {
	withoutProtocol := value
	if index := strings.IndexByte(withoutProtocol, '/'); index >= 0 {
		withoutProtocol = withoutProtocol[:index]
	}
	spec := strings.TrimSpace(withoutProtocol)
	if strings.HasPrefix(spec, "[") {
		closeIndex := strings.IndexByte(spec, ']')
		if closeIndex < 0 {
			return "", ""
		}
		rest := strings.TrimPrefix(spec[closeIndex+1:], ":")
		parts := strings.Split(rest, ":")
		if len(parts) >= 2 {
			return parts[len(parts)-2], parts[len(parts)-1]
		}
		return "", parts[0]
	}
	parts := strings.Split(spec, ":")
	container := parts[len(parts)-1]
	if len(parts) >= 2 {
		return parts[len(parts)-2], container
	}
	return "", container
}

func describeHostPorts(ports portSets) string {
	parts := []string{}
	if len(ports.published) > 0 {
		parts = append(parts, "host port(s) "+joinInts(ports.published))
	}
	if len(ports.random) > 0 {
		parts = append(parts, "container port(s) "+joinInts(ports.random)+" on a random host port")
	}
	if len(parts) == 0 {
		return "host port mappings"
	}
	return strings.Join(parts, " and ")
}

func extractMounts(definition map[string]any, declaredVolumes map[string]bool) []mountInfo {
	entries, _ := definition["volumes"].([]any)
	mounts := make([]mountInfo, 0, len(entries))
	for _, entry := range entries {
		if text, ok := entry.(string); ok {
			mounts = append(mounts, shortMount(text, declaredVolumes))
			continue
		}
		record := asRecord(entry)
		if record == nil {
			continue
		}
		mountType, _ := record["type"].(string)
		if mountType == "" {
			mountType = "volume"
		}
		source, _ := record["source"].(string)
		target, _ := record["target"].(string)
		switch mountType {
		case "bind":
			mounts = append(mounts, mountInfo{kind: "bind", source: source, target: target})
		case "tmpfs":
			mounts = append(mounts, mountInfo{kind: "tmpfs", source: source, target: target})
		case "volume":
			switch {
			case source == "":
				mounts = append(mounts, mountInfo{kind: "anonymous", target: target})
			case isPathLikeSource(source):
				mounts = append(mounts, mountInfo{kind: "bind", source: source, target: target})
			case declaredVolumes[source]:
				mounts = append(mounts, mountInfo{kind: "volume", source: source, target: target})
			default:
				mounts = append(mounts, mountInfo{kind: "other", source: source, target: target})
			}
		default:
			mounts = append(mounts, mountInfo{kind: "other", source: source, target: target})
		}
	}
	return mounts
}

func shortMount(entry string, declaredVolumes map[string]bool) mountInfo {
	trimmed := strings.TrimSpace(entry)
	parts := strings.Split(trimmed, ":")
	target := ""
	if len(parts) == 1 {
		return mountInfo{kind: "anonymous", target: parts[0]}
	}
	target = parts[1]
	source := parts[0]
	if source == "" {
		return mountInfo{kind: "anonymous", target: target}
	}
	if isPathLikeSource(source) {
		return mountInfo{kind: "bind", source: source, target: target}
	}
	if declaredVolumes[source] {
		return mountInfo{kind: "volume", source: source, target: target}
	}
	return mountInfo{kind: "other", source: source, target: target}
}

func isPathLikeSource(source string) bool {
	return strings.HasPrefix(source, ".") ||
		strings.HasPrefix(source, "/") ||
		strings.HasPrefix(source, "~") ||
		strings.HasPrefix(source, "$") ||
		strings.Contains(source, "/") ||
		strings.Contains(source, "\\")
}

func positiveNumber(value any) (float64, bool) {
	var parsed float64
	switch typed := value.(type) {
	case int:
		parsed = float64(typed)
	case int8:
		parsed = float64(typed)
	case int16:
		parsed = float64(typed)
	case int32:
		parsed = float64(typed)
	case int64:
		parsed = float64(typed)
	case uint:
		parsed = float64(typed)
	case uint8:
		parsed = float64(typed)
	case uint16:
		parsed = float64(typed)
	case uint32:
		parsed = float64(typed)
	case uint64:
		parsed = float64(typed)
	case float32:
		parsed = float64(typed)
	case float64:
		parsed = typed
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, false
		}
		parsed = number
	default:
		return 0, false
	}
	if math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
		return 0, false
	}
	return parsed, true
}

func normalizeByteSize(value any) (string, bool) {
	switch typed := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		number, ok := positiveNumber(typed)
		if !ok {
			return "", false
		}
		if math.Trunc(number) == number {
			return strconv.FormatInt(int64(number), 10) + "B", true
		}
		return strconv.FormatFloat(number, 'f', -1, 64) + "B", true
	case string:
		match := byteSizeString.FindStringSubmatch(strings.TrimSpace(typed))
		if match == nil {
			return "", false
		}
		amount, err := strconv.ParseFloat(match[1], 64)
		if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
			return "", false
		}
		unit, ok := byteSizeUnits[strings.ToUpper(match[2])]
		if !ok {
			return "", false
		}
		return match[1] + unit, true
	default:
		return "", false
	}
}

func asRecord(value any) map[string]any {
	if value == nil {
		return nil
	}
	record, _ := value.(map[string]any)
	return record
}

func isExternal(value any) bool {
	if flag, ok := value.(bool); ok {
		return flag
	}
	_, ok := value.(map[string]any)
	return ok
}

func uniqueInts(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(values))
	out := make([]int, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func joinInts(values []int) string {
	parts := make([]string, len(values))
	for index, value := range values {
		parts[index] = strconv.Itoa(value)
	}
	return strings.Join(parts, ", ")
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func normalizeZones(zones []string) []string {
	out := make([]string, 0, len(zones))
	for _, zone := range zones {
		normalized := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(zone)), ".")
		if normalized != "" {
			out = append(out, normalized)
		}
	}
	return out
}

func domainInZones(domain string, zones []string) bool {
	normalized := strings.ToLower(strings.TrimSpace(domain))
	for _, zone := range zones {
		if normalized == zone || strings.HasSuffix(normalized, "."+zone) {
			return true
		}
	}
	return false
}
