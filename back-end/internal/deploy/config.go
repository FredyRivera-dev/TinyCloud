package deploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	ConfigFilename = "tinycloud.json"
	ConfigVersion  = 2
	DefaultCompose = "docker-compose.yml"
)

var (
	serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	domainPattern      = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	envNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	byteSizePattern    = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(B|KB|MB|GB|TB|KIB|MIB|GIB|TIB)$`)
	bcryptHashPattern  = regexp.MustCompile(`\$2[abxy]\$\d{2}\$[./A-Za-z0-9]{53}`)
	argon2HashPattern  = regexp.MustCompile(`\$argon2(?:id|i|d)\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+`)
)

type Diagnostic struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}

type Config struct {
	Schema   string                   `json:"$schema,omitempty"`
	Version  int                      `json:"version"`
	Compose  string                   `json:"compose"`
	Services map[string]ServiceConfig `json:"services"`
}

type ServiceConfig struct {
	Type      string                  `json:"type"`
	Engine    string                  `json:"engine,omitempty"`
	Expose    []Expose                `json:"expose,omitempty"`
	Resources *Resources              `json:"resources,omitempty"`
	Volumes   map[string]VolumePolicy `json:"volumes,omitempty"`
}

type Expose struct {
	Domain string `json:"domain"`
	Port   int    `json:"port"`
}

type Resources struct {
	CPU     float64 `json:"cpu,omitempty"`
	Memory  string  `json:"memory,omitempty"`
	Storage string  `json:"storage,omitempty"`
}

type VolumePolicy struct {
	Size   string `json:"size"`
	Backup bool   `json:"backup,omitempty"`
}

type Analysis struct {
	Root        string
	ConfigPath  string
	ComposePath string
	Config      *Config
	Diagnostics []Diagnostic
	Errors      []Diagnostic
	Warnings    []Diagnostic
}

func (a Analysis) Valid() bool { return len(a.Errors) == 0 }

func (a *Analysis) add(level, code, message, path string) {
	a.Diagnostics = append(a.Diagnostics, Diagnostic{Level: level, Code: code, Message: message, Path: path})
}

func AnalyzeProject(root string) Analysis {
	analysis := Analysis{
		Root:        root,
		ConfigPath:  filepath.Join(root, ConfigFilename),
		Diagnostics: make([]Diagnostic, 0),
	}
	raw, err := os.ReadFile(analysis.ConfigPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			analysis.add("error", "config.missing", ConfigFilename+" not found at the target commit.", "")
		} else {
			analysis.add("error", "config.read", "Could not read "+ConfigFilename+": "+err.Error(), "")
		}
		analysis.finish()
		return analysis
	}
	config, diags := ParseConfig(raw)
	analysis.Diagnostics = append(analysis.Diagnostics, diags...)
	if len(diags) > 0 {
		analysis.finish()
		return analysis
	}
	analysis.Config = &config

	composeName := config.Compose
	if composeName == "" {
		composeName = detectCompose(root)
		if composeName == "" {
			analysis.add("error", "compose.missing", "No Compose file was found. Set compose in tinycloud.json.", "compose")
			analysis.finish()
			return analysis
		}
	}
	if !isSafeRelativePath(composeName) {
		analysis.add("error", "compose.path", fmt.Sprintf("%q must be a relative path inside the repository.", composeName), "compose")
		analysis.finish()
		return analysis
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	composePath := filepath.Join(root, filepath.FromSlash(composeName))
	if !isInside(realRoot, composePath) {
		analysis.add("error", "compose.outside", fmt.Sprintf("%q is outside the repository.", composeName), "compose")
		analysis.finish()
		return analysis
	}
	realCompose, err := filepath.EvalSymlinks(composePath)
	if err == nil && !isInside(realRoot, realCompose) {
		analysis.add("error", "compose.outside", fmt.Sprintf("%q resolves outside the repository.", composeName), "compose")
		analysis.finish()
		return analysis
	}
	if info, err := os.Stat(composePath); err != nil || info.IsDir() {
		analysis.add("error", "compose.missing", fmt.Sprintf("Compose file %q does not exist.", composeName), "compose")
		analysis.finish()
		return analysis
	}
	analysis.ComposePath = composePath
	analysis.finish()
	return analysis
}

func (a *Analysis) finish() {
	sort.SliceStable(a.Diagnostics, func(i, j int) bool {
		rank := func(level string) int {
			switch level {
			case "error":
				return 0
			case "warning":
				return 1
			default:
				return 2
			}
		}
		return rank(a.Diagnostics[i].Level) < rank(a.Diagnostics[j].Level)
	})
	for _, d := range a.Diagnostics {
		switch d.Level {
		case "error":
			a.Errors = append(a.Errors, d)
		case "warning":
			a.Warnings = append(a.Warnings, d)
		}
	}
}

func ParseConfig(raw []byte) (Config, []Diagnostic) {
	var object map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&object); err != nil {
		return Config{}, []Diagnostic{{Level: "error", Code: "config.json", Message: "Invalid " + ConfigFilename + ": " + err.Error()}}
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Config{}, []Diagnostic{{Level: "error", Code: "config.json", Message: "Invalid " + ConfigFilename + ": trailing data"}}
	}

	var out []Diagnostic
	add := func(code, message, path string) {
		out = append(out, Diagnostic{Level: "error", Code: code, Message: message, Path: path})
	}
	if object == nil {
		add("config.schema", ConfigFilename+" must contain a JSON object.", "")
		return Config{}, out
	}
	allowed := map[string]bool{"$schema": true, "version": true, "compose": true, "services": true}
	for key := range object {
		if !allowed[key] {
			add("config.schema", fmt.Sprintf("Unknown field %q.", key), key)
		}
	}

	cfg := Config{Version: ConfigVersion, Compose: DefaultCompose, Services: map[string]ServiceConfig{}}
	if rawSchema, ok := object["$schema"]; ok {
		value, ok := rawSchema.(string)
		if !ok {
			add("config.schema", "$schema must be a string.", "$schema")
		} else {
			cfg.Schema = value
		}
	}
	if rawVersion, ok := object["version"]; ok {
		version, ok := integer(rawVersion)
		if !ok || (version != 1 && version != 2) {
			add("config.schema", "version must be 1 or 2.", "version")
		} else {
			cfg.Version = version
		}
	}
	if rawCompose, ok := object["compose"]; ok {
		value, ok := rawCompose.(string)
		if !ok || strings.TrimSpace(value) == "" {
			add("config.schema", "compose must be a non-empty string.", "compose")
		} else {
			cfg.Compose = value
		}
	}

	rawServices, ok := object["services"]
	if !ok {
		rawServices = map[string]any{}
	}
	services, ok := rawServices.(map[string]any)
	if !ok {
		add("config.schema", "services must be an object.", "services")
		return cfg, out
	}
	domainOwners := make(map[string]string)
	for name, rawService := range services {
		path := "services." + name
		if !serviceNamePattern.MatchString(name) {
			add("config.schema", "service name: letters, digits, '_', '.', '-'", path)
			continue
		}
		serviceMap, ok := rawService.(map[string]any)
		if !ok {
			add("config.schema", "service must be an object.", path)
			continue
		}
		service := ServiceConfig{Volumes: map[string]VolumePolicy{}}
		typeValue, ok := serviceMap["type"].(string)
		if !ok || (typeValue != "app" && typeValue != "database") {
			add("config.schema", "type must be app or database.", path+".type")
			continue
		}
		service.Type = typeValue

		serviceAllowed := map[string]bool{"type": true, "expose": true, "resources": true, "volumes": true}
		if typeValue == "database" {
			serviceAllowed["engine"] = true
			serviceAllowed["expose"] = false
		}
		for key := range serviceMap {
			if !serviceAllowed[key] {
				add("config.schema", fmt.Sprintf("Unknown field %q for a %s service.", key, typeValue), path+"."+key)
			}
		}

		if typeValue == "database" {
			engine, ok := serviceMap["engine"].(string)
			if !ok || !validEngine(engine) {
				add("config.schema", "engine must be one of postgres, mysql, mariadb, mongodb, valkey, redis.", path+".engine")
			} else {
				service.Engine = engine
			}
		}

		if rawExpose, exists := serviceMap["expose"]; exists {
			items, ok := rawExpose.([]any)
			if !ok {
				add("config.schema", "expose must be an array.", path+".expose")
			} else {
				for i, item := range items {
					entry, ok := item.(map[string]any)
					itemPath := fmt.Sprintf("%s.expose[%d]", path, i)
					if !ok {
						add("config.schema", "expose entry must be an object.", itemPath)
						continue
					}
					for key := range entry {
						if key != "domain" && key != "port" {
							add("config.schema", fmt.Sprintf("Unknown field %q.", key), itemPath+"."+key)
						}
					}
					domain, _ := entry["domain"].(string)
					port, portOK := integer(entry["port"])
					if len(domain) > 253 || !domainPattern.MatchString(domain) {
						add("config.schema", "invalid lowercase domain.", itemPath+".domain")
						continue
					}
					if !portOK || port < 1 || port > 65535 {
						add("config.schema", "port must be an integer between 1 and 65535.", itemPath+".port")
						continue
					}
					if owner, exists := domainOwners[domain]; exists {
						add("config.schema", fmt.Sprintf("domain %s is already used by %s.", domain, owner), itemPath+".domain")
						continue
					}
					domainOwners[domain] = name
					service.Expose = append(service.Expose, Expose{Domain: domain, Port: port})
				}
			}
		}

		if rawResources, exists := serviceMap["resources"]; exists {
			resources, diags := parseResources(rawResources, path+".resources")
			out = append(out, diags...)
			service.Resources = resources
		}
		if rawVolumes, exists := serviceMap["volumes"]; exists {
			volumes, diags := parseVolumes(rawVolumes, path+".volumes")
			out = append(out, diags...)
			service.Volumes = volumes
		}
		if cfg.Version == 1 {
			if service.Resources != nil {
				add("config.schema", "resources requires version 2.", path+".resources")
			}
			if len(service.Volumes) > 0 {
				add("config.schema", "volumes requires version 2.", path+".volumes")
			}
		}
		cfg.Services[name] = service
	}
	return cfg, out
}

func parseResources(raw any, path string) (*Resources, []Diagnostic) {
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, []Diagnostic{{Level: "error", Code: "config.schema", Message: "resources must be an object.", Path: path}}
	}
	var out []Diagnostic
	resources := &Resources{}
	for key, value := range object {
		switch key {
		case "cpu":
			cpu, ok := number(value)
			if !ok || cpu <= 0 || math.IsInf(cpu, 0) || math.IsNaN(cpu) {
				out = append(out, Diagnostic{Level: "error", Code: "config.schema", Message: "cpu must be a positive number.", Path: path + ".cpu"})
			} else {
				resources.CPU = cpu
			}
		case "memory", "storage":
			text, ok := value.(string)
			if !ok {
				out = append(out, Diagnostic{Level: "error", Code: "config.schema", Message: key + " must be a size string such as 512MiB.", Path: path + "." + key})
				continue
			}
			if _, err := ParseByteSize(text); err != nil {
				out = append(out, Diagnostic{Level: "error", Code: "config.schema", Message: err.Error(), Path: path + "." + key})
				continue
			}
			if key == "memory" {
				resources.Memory = text
			} else {
				resources.Storage = text
			}
		default:
			out = append(out, Diagnostic{Level: "error", Code: "config.schema", Message: fmt.Sprintf("Unknown field %q.", key), Path: path + "." + key})
		}
	}
	if resources.CPU == 0 && resources.Memory == "" && resources.Storage == "" {
		out = append(out, Diagnostic{Level: "error", Code: "config.schema", Message: "resources must set at least one of cpu, memory or storage.", Path: path})
	}
	return resources, out
}

func parseVolumes(raw any, path string) (map[string]VolumePolicy, []Diagnostic) {
	object, ok := raw.(map[string]any)
	if !ok {
		return map[string]VolumePolicy{}, []Diagnostic{{Level: "error", Code: "config.schema", Message: "volumes must be an object.", Path: path}}
	}
	out := make(map[string]VolumePolicy)
	var diags []Diagnostic
	for name, rawPolicy := range object {
		policyPath := path + "." + name
		if !serviceNamePattern.MatchString(name) {
			diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: "volume name: letters, digits, '_', '.', '-'", Path: policyPath})
			continue
		}
		policyMap, ok := rawPolicy.(map[string]any)
		if !ok {
			diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: "volume policy must be an object.", Path: policyPath})
			continue
		}
		policy := VolumePolicy{}
		for key, value := range policyMap {
			switch key {
			case "size":
				text, ok := value.(string)
				if !ok {
					diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: "size must be a size string such as 1GiB.", Path: policyPath + ".size"})
					continue
				}
				if _, err := ParseByteSize(text); err != nil {
					diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: err.Error(), Path: policyPath + ".size"})
					continue
				}
				policy.Size = text
			case "backup":
				value, ok := value.(bool)
				if !ok {
					diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: "backup must be a boolean.", Path: policyPath + ".backup"})
					continue
				}
				policy.Backup = value
			default:
				diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: fmt.Sprintf("Unknown field %q.", key), Path: policyPath + "." + key})
			}
		}
		if policy.Size == "" {
			diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: "size is required.", Path: policyPath + ".size"})
			continue
		}
		out[name] = policy
	}
	if len(out) == 0 {
		diags = append(diags, Diagnostic{Level: "error", Code: "config.schema", Message: "volumes must set at least one volume.", Path: path})
	}
	return out, diags
}

func ParseByteSize(value string) (int64, error) {
	match := byteSizePattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return 0, fmt.Errorf("size %q must look like 512MiB or 1GiB", value)
	}
	amount, err := strconv.ParseFloat(match[1], 64)
	if err != nil || amount <= 0 {
		return 0, fmt.Errorf("size %q must be greater than zero", value)
	}
	unit := strings.ToUpper(match[2])
	multipliers := map[string]float64{
		"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
		"KIB": 1 << 10, "MIB": 1 << 20, "GIB": 1 << 30, "TIB": 1 << 40,
	}
	bytes := amount * multipliers[unit]
	if bytes > math.MaxInt64 {
		return 0, fmt.Errorf("size %q is too large", value)
	}
	return int64(bytes), nil
}

func detectCompose(root string) string {
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"} {
		if info, err := os.Stat(filepath.Join(root, name)); err == nil && !info.IsDir() {
			return name
		}
	}
	return ""
}

func validEngine(value string) bool {
	switch value {
	case "postgres", "mysql", "mariadb", "mongodb", "valkey", "redis":
		return true
	}
	return false
}

func isSafeContextPath(value string) bool {
	if value == "" || filepath.IsAbs(value) {
		return false
	}
	cleaned := filepath.Clean(filepath.FromSlash(value))
	if cleaned == "." {
		return true
	}
	return isSafeRelativePath(cleaned)
}

func isSafeRelativePath(value string) bool {
	if value == "" || filepath.IsAbs(value) {
		return false
	}
	cleaned := filepath.Clean(filepath.FromSlash(value))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return false
	}
	for _, part := range strings.Split(cleaned, string(filepath.Separator)) {
		if part == ".." {
			return false
		}
	}
	return true
}

func isInside(root, candidate string) bool {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	candidateAbs, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(rootAbs, candidateAbs)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

func integer(value any) (int, bool) {
	switch v := value.(type) {
	case json.Number:
		i, err := v.Int64()
		return int(i), err == nil
	case float64:
		if v != math.Trunc(v) {
			return 0, false
		}
		return int(v), true
	default:
		return 0, false
	}
}

func number(value any) (float64, bool) {
	switch v := value.(type) {
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case float64:
		return v, true
	default:
		return 0, false
	}
}

// RequiredEnvNames scans a raw Compose file for variable references and
// env_file entries. Values are never read from the repository at deploy time;
// only the names are used to check that the UI has supplied a value.
func RequiredEnvNames(root, composePath string, raw []byte) ([]string, error) {
	names := make(map[string]bool)

	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err == nil {
		if err := detectUnescapedHashes(document, ""); err != nil {
			return nil, err
		}
		collectEnvReferences(document, names)
	} else {
		// Compose would reject invalid YAML before this point; scanning the
		// raw text keeps the check conservative if the decoder changes.
		scanEnvReferences(string(raw), names)
	}
	if services, ok := document["services"].(map[string]any); ok {
		collectServiceRequirements(root, composePath, services, names)
	}
	if err := collectExtendedRequirements(root, composePath, document, names); err != nil {
		return nil, err
	}

	// Compose auto-loads .env from the project directory. The deployer never
	// passes those values through, but the names are still requirements.
	if info, err := os.Stat(filepath.Join(root, ".env")); err == nil && !info.IsDir() {
		readEnvNames(filepath.Join(root, ".env"), names)
	}

	out := make([]string, 0, len(names))
	for name := range names {
		if envNamePattern.MatchString(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// collectServiceRequirements adds env_file keys and pass-through environment
// names for every service in one compose document. env_file accepts both the
// short string form and the long {path, required} form.
func collectServiceRequirements(root, composePath string, services map[string]any, names map[string]bool) {
	for _, rawService := range services {
		service, _ := rawService.(map[string]any)
		if service == nil {
			continue
		}
		switch envFiles := service["env_file"].(type) {
		case string:
			addEnvFileNames(root, composePath, envFiles, names)
		case []any:
			for _, item := range envFiles {
				switch entry := item.(type) {
				case string:
					addEnvFileNames(root, composePath, entry, names)
				case map[string]any:
					if file, ok := entry["path"].(string); ok {
						addEnvFileNames(root, composePath, file, names)
					}
				}
			}
		}
		switch environment := service["environment"].(type) {
		case []any:
			for _, item := range environment {
				text, ok := item.(string)
				if !ok {
					continue
				}
				// KEY=value is a literal; only a bare KEY passes the value
				// through from the environment.
				if strings.Contains(text, "=") {
					continue
				}
				name := strings.TrimSpace(text)
				if envNamePattern.MatchString(name) {
					names[name] = true
				}
			}
		case map[string]any:
			for name, value := range environment {
				// A null value passes through from the environment. Any
				// literal value is resolved from the Compose file, and
				// ${VAR} references were already collected above.
				if value != nil {
					continue
				}
				if envNamePattern.MatchString(name) {
					names[name] = true
				}
			}
		}
	}
}

// collectExtendedRequirements follows extends.file references so requirements
// inherited from another file are checked before deployment. The file must stay
// inside the repository, matching the rest of the compose policy.
func collectExtendedRequirements(root, composePath string, document map[string]any, names map[string]bool) error {
	return scanExtendedCompose(root, composePath, document, names, map[string]bool{})
}

func scanExtendedCompose(root, composePath string, document map[string]any, names map[string]bool, seen map[string]bool) error {
	services, _ := document["services"].(map[string]any)
	for _, rawService := range services {
		service, _ := rawService.(map[string]any)
		if service == nil {
			continue
		}
		extends, _ := service["extends"].(map[string]any)
		file, _ := extends["file"].(string)
		if file == "" || filepath.IsAbs(file) {
			continue
		}
		candidate := filepath.Join(filepath.Dir(composePath), filepath.FromSlash(file))
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			realRoot = root
		}
		realCandidate, err := filepath.EvalSymlinks(candidate)
		if err != nil || !isInside(realRoot, realCandidate) {
			continue
		}
		if seen[realCandidate] {
			continue
		}
		seen[realCandidate] = true
		raw, err := os.ReadFile(realCandidate)
		if err != nil {
			continue
		}
		var extended map[string]any
		if err := yaml.Unmarshal(raw, &extended); err != nil {
			continue
		}
		if err := detectUnescapedHashes(extended, ""); err != nil {
			return fmt.Errorf("extends %s: %w", file, err)
		}
		collectEnvReferences(extended, names)
		if services, ok := extended["services"].(map[string]any); ok {
			collectServiceRequirements(root, realCandidate, services, names)
		}
		if err := scanExtendedCompose(root, realCandidate, extended, names, seen); err != nil {
			return err
		}
	}
	return nil
}

// collectEnvReferences walks decoded YAML/Compose values. Parsing first avoids
// comments and handles Compose's $$ escape correctly.
func collectEnvReferences(value any, names map[string]bool) {
	switch typed := value.(type) {
	case string:
		scanEnvReferences(typed, names)
	case []any:
		for _, item := range typed {
			collectEnvReferences(item, names)
		}
	case map[string]any:
		for _, item := range typed {
			collectEnvReferences(item, names)
		}
	}
}

// scanEnvReferences implements the Compose forms ${VAR}, ${VAR:-default},
// ${VAR:?message}, ${VAR:+alternate}, bare $VAR and nested references. A
// doubled $$ is an escaped dollar and never starts a reference. Variables with
// a default or alternate branch are not requirements; error branches and bare
// references are.
func scanEnvReferences(value string, names map[string]bool) {
	for index := 0; index < len(value); index++ {
		if value[index] != '$' {
			continue
		}
		if index+1 < len(value) && value[index+1] == '$' {
			index++
			continue
		}
		if index+1 < len(value) && value[index+1] == '{' {
			end := matchingBrace(value, index+1)
			if end < 0 {
				return
			}
			inner := value[index+2 : end]
			nameEnd := 0
			for nameEnd < len(inner) && envNameChar(inner[nameEnd], nameEnd == 0) {
				nameEnd++
			}
			if nameEnd > 0 && envReferenceRequired(inner[nameEnd:]) {
				names[inner[:nameEnd]] = true
			}
			if argument := envReferenceArgument(inner[nameEnd:]); argument != "" {
				scanEnvReferences(argument, names)
			}
			index = end
			continue
		}
		end := index + 1
		for end < len(value) && envNameChar(value[end], end == index+1) {
			end++
		}
		if end > index+1 {
			names[value[index+1:end]] = true
		}
		index = end - 1
	}
}

// detectUnescapedHashes walks the raw compose document and rejects literal
// password hashes whose dollar signs were not doubled for Compose. Compose
// would treat part of the hash as an environment variable and blank it before
// the container starts, so the deployment must fail with this actionable
// message instead of a missing environment variable for a hash fragment.
func detectUnescapedHashes(value any, location string) error {
	switch typed := value.(type) {
	case string:
		if containsUnescapedHash(typed) {
			if location == "" {
				location = "compose"
			}
			return fmt.Errorf("compose value %q contains a password hash with an unescaped $; escape every $ as $$ or pass the hash through an environment variable", location)
		}
	case []any:
		for index, item := range typed {
			if err := detectUnescapedHashes(item, fmt.Sprintf("%s[%d]", location, index)); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, item := range typed {
			child := key
			if location != "" {
				child = location + "." + key
			}
			if err := detectUnescapedHashes(item, child); err != nil {
				return err
			}
		}
	}
	return nil
}

func containsUnescapedHash(value string) bool {
	normalized, escaped := normalizeEscapedDollars(value)
	for _, pattern := range []*regexp.Regexp{bcryptHashPattern, argon2HashPattern} {
		for _, location := range pattern.FindAllStringIndex(normalized, -1) {
			for index := location[0]; index < location[1]; index++ {
				if normalized[index] == '$' && !escaped[index] {
					return true
				}
			}
		}
	}
	return false
}

// normalizeEscapedDollars collapses every $$ pair into one literal dollar and
// records whether that dollar was escaped. Hashes are matched against this
// normalized form, so a partially escaped hash is still rejected.
func normalizeEscapedDollars(value string) (string, []bool) {
	var builder strings.Builder
	builder.Grow(len(value))
	escaped := make([]bool, 0, len(value))
	for index := 0; index < len(value); index++ {
		if value[index] == '$' && index+1 < len(value) && value[index+1] == '$' {
			builder.WriteByte('$')
			escaped = append(escaped, true)
			index++
			continue
		}
		builder.WriteByte(value[index])
		escaped = append(escaped, false)
	}
	return builder.String(), escaped
}

// envReferenceRequired reports whether Compose needs a UI value for the
// reference. Defaults and alternate branches resolve without one.
func envReferenceRequired(suffix string) bool {
	for _, operator := range []string{":-", "-", ":+", "+"} {
		if strings.HasPrefix(suffix, operator) {
			return false
		}
	}
	return true
}

func matchingBrace(value string, open int) int {
	depth := 1
	for index := open + 1; index < len(value); index++ {
		switch value[index] {
		case '$':
			if index+1 < len(value) && value[index+1] == '$' {
				index++
				continue
			}
			if index+1 < len(value) && value[index+1] == '{' {
				depth++
				index++
			}
		case '}':
			depth--
			if depth == 0 {
				return index
			}
		}
	}
	return -1
}

func envReferenceArgument(suffix string) string {
	for _, operator := range []string{":-", ":?", ":+", "-", "?", "+"} {
		if strings.HasPrefix(suffix, operator) {
			return suffix[len(operator):]
		}
	}
	return ""
}

func envNameChar(char byte, first bool) bool {
	if char == '_' || (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') {
		return true
	}
	return !first && char >= '0' && char <= '9'
}

func addEnvFileNames(root, composePath, value string, names map[string]bool) {
	value = strings.TrimSpace(value)
	if value == "" || filepath.IsAbs(value) {
		return
	}
	candidate := filepath.Join(filepath.Dir(composePath), filepath.FromSlash(value))
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	realCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil || !isInside(realRoot, realCandidate) {
		return
	}
	readEnvNames(realCandidate, names)
}

func readEnvNames(path string, names map[string]bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		name := strings.TrimSpace(strings.SplitN(line, "=", 2)[0])
		if envNamePattern.MatchString(name) {
			names[name] = true
		}
	}
}
