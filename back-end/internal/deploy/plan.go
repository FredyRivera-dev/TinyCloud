package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
)

type ChangePlan struct {
	BaselineID           string       `json:"baseline_id,omitempty"`
	BaselineSHA          string       `json:"baseline_sha,omitempty"`
	Changes              []Change     `json:"changes"`
	Counts               ChangeCounts `json:"change_counts"`
	Blocked              bool         `json:"blocked"`
	RequiresConfirmation bool         `json:"requires_confirmation"`
	Notes                []string     `json:"notes,omitempty"`
}

type Change struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
}

type ChangeCounts struct {
	Safe    int `json:"safe"`
	Confirm int `json:"confirm"`
	Blocked int `json:"blocked"`
}

type Baseline struct {
	ID               string
	SHA              string
	Config           *Config
	Plan             []PlanService
	PlanComplete     bool
	ComposeSpecified bool
	Notes            []string
}

type PlanService struct {
	Name      string
	Managed   bool
	Type      string
	Engine    string
	Image     string
	Build     *PlanBuild
	Expose    []Expose
	Resources *Resources
	Volumes   []PlanVolume
}

type PlanBuild struct {
	Context    string
	Dockerfile string
	Target     string
}

type PlanVolume struct {
	Name   string
	Size   string
	Backup bool
}

func (p *ChangePlan) Normalize() {
	if p.Changes == nil {
		p.Changes = []Change{}
	}
	if p.Notes == nil {
		p.Notes = []string{}
	}
	p.Counts = ChangeCounts{}
	for _, change := range p.Changes {
		switch change.Severity {
		case "safe":
			p.Counts.Safe++
		case "confirm":
			p.Counts.Confirm++
		case "blocked":
			p.Counts.Blocked++
		}
	}
	p.Blocked = p.Counts.Blocked > 0
	p.RequiresConfirmation = p.Counts.Confirm > 0
}

func EmptyPlan() ChangePlan {
	plan := ChangePlan{Changes: []Change{}, Notes: []string{}}
	plan.Normalize()
	return plan
}

func Compare(current Config, currentPlan []PlanService, baseline Baseline) ChangePlan {
	plan := ChangePlan{
		BaselineID:  baseline.ID,
		BaselineSHA: baseline.SHA,
		Changes:     []Change{},
		Notes:       append([]string{}, baseline.Notes...),
	}
	add := func(severity, code, path, message, from, to string) {
		plan.Changes = append(plan.Changes, Change{
			Severity: severity, Code: code, Path: path, Message: message, From: from, To: to,
		})
	}

	presenceHandled := map[string]bool{}
	if baseline.Config != nil {
		before := *baseline.Config
		if baseline.ComposeSpecified && before.Compose != current.Compose {
			add("safe", "compose.changed", "compose",
				"changes from "+before.Compose+" to "+current.Compose+". The new file is revalidated.",
				before.Compose, current.Compose)
		}
		if before.Version != current.Version {
			add("safe", "config.version_changed", "version",
				"changes from version "+strconv.Itoa(before.Version)+" to "+strconv.Itoa(current.Version)+".",
				strconv.Itoa(before.Version), strconv.Itoa(current.Version))
		}

		currentVolumes := volumeOwners(current)
		baselineDomains := domainOwners(before)
		names := map[string]bool{}
		for name := range before.Services {
			names[name] = true
		}
		for name := range current.Services {
			names[name] = true
		}
		sorted := make([]string, 0, len(names))
		for name := range names {
			sorted = append(sorted, name)
		}
		sort.Strings(sorted)

		for _, name := range sorted {
			oldService, hadOld := before.Services[name]
			newService, hasNew := current.Services[name]
			path := "services." + name
			if !hadOld && hasNew {
				presenceHandled[name] = true
				add("safe", "service.added", path, "is now managed as "+describeService(newService)+".", "", describeService(newService))
				if newService.Type == "app" {
					for _, entry := range newService.Expose {
						if owner, ok := baselineDomains[entry.Domain]; ok && owner != name {
							add("confirm", "expose.moved", "services."+name+".expose",
								"moves "+entry.Domain+" from "+owner+" to this service; traffic switches after the deploy.",
								owner, name)
						}
					}
				}
				continue
			}
			if hadOld && !hasNew {
				presenceHandled[name] = true
				inCompose := false
				for _, service := range currentPlan {
					if service.Name == name {
						inCompose = true
						break
					}
				}
				volumeNote := ""
				if len(oldService.Volumes) > 0 {
					volumeNote = " Named volumes are preserved; TinyCloud does not back them up."
				}
				switch {
				case inCompose:
					add("confirm", "service.removed", path,
						"is no longer described in tinycloud.json. It keeps running as unmanaged, without a public route or resource policy."+volumeNote,
						describeService(oldService), "unmanaged")
				case baseline.PlanComplete:
					add("confirm", "service.removed", path,
						"is removed from the deployment; its containers are stopped and its public routes are removed."+volumeNote,
						describeService(oldService), "")
				default:
					add("confirm", "service.removed", path,
						"is no longer described in tinycloud.json and loses its public route and resource policy. Review the compose model to confirm whether the containers remain."+volumeNote,
						describeService(oldService), "")
				}
				continue
			}
			if !hadOld || !hasNew {
				continue
			}
			if oldService.Type != newService.Type {
				add("blocked", "service.type_changed", path,
					"changes from "+describeService(oldService)+" to "+describeService(newService)+". TinyCloud cannot convert a service in place.",
					oldService.Type, newService.Type)
			} else if oldService.Type == "database" && oldService.Engine != newService.Engine {
				add("blocked", "service.engine_changed", path,
					"changes the database engine from "+oldService.Engine+" to "+newService.Engine+". The data is not compatible; migrate explicitly.",
					oldService.Engine, newService.Engine)
			} else if oldService.Type == "app" {
				compareExpose(&plan, name, oldService, newService, baselineDomains)
			}
			compareResources(&plan, name, oldService.Resources, newService.Resources)
			compareVolumes(&plan, name, oldService, newService, currentVolumes)
		}
	} else {
		plan.Notes = append(plan.Notes, "The baseline has no tinycloud.json; service policy changes cannot be compared.")
	}
	addUnenforcedPolicyNotes(&plan, current)

	if baseline.Plan != nil {
		if baseline.PlanComplete {
			comparePlans(&plan, currentPlan, baseline.Plan, presenceHandled)
		} else {
			plan.Notes = append(plan.Notes, "The baseline compose model is incomplete, so compose-level changes are not compared.")
		}
	}
	plan.Notes = uniqueStrings(plan.Notes)
	sort.SliceStable(plan.Changes, func(i, j int) bool {
		rank := map[string]int{"blocked": 0, "confirm": 1, "safe": 2}
		left, right := plan.Changes[i], plan.Changes[j]
		if rank[left.Severity] != rank[right.Severity] {
			return rank[left.Severity] < rank[right.Severity]
		}
		if left.Path != right.Path {
			return left.Path < right.Path
		}
		return left.Code < right.Code
	})
	plan.Normalize()
	return plan
}

func compareExpose(plan *ChangePlan, service string, before, after ServiceConfig, baselineDomains map[string]string) {
	oldDomains := map[string]int{}
	for _, entry := range before.Expose {
		oldDomains[entry.Domain] = entry.Port
	}
	newDomains := map[string]int{}
	for _, entry := range after.Expose {
		newDomains[entry.Domain] = entry.Port
	}
	for domain, oldPort := range oldDomains {
		newPort, ok := newDomains[domain]
		if !ok {
			plan.Changes = append(plan.Changes, Change{
				Severity: "confirm", Code: "expose.removed", Path: "services." + service + ".expose",
				Message: "removes " + domain + "; clients using it stop working after the deploy.",
				From:    domain,
			})
			continue
		}
		if newPort != oldPort {
			plan.Changes = append(plan.Changes, Change{
				Severity: "confirm", Code: "expose.port_changed", Path: "services." + service + ".expose",
				Message: domain + " changes from container port " + strconv.Itoa(oldPort) + " to " + strconv.Itoa(newPort) + "; the new port is checked before the route changes.",
				From:    strconv.Itoa(oldPort), To: strconv.Itoa(newPort),
			})
		}
	}
	for domain, newPort := range newDomains {
		if _, ok := oldDomains[domain]; ok {
			continue
		}
		if owner, ok := baselineDomains[domain]; ok && owner != service {
			plan.Changes = append(plan.Changes, Change{
				Severity: "confirm", Code: "expose.moved", Path: "services." + service + ".expose",
				Message: "moves " + domain + " from " + owner + " to this service; traffic switches after the deploy.",
				From:    owner, To: service,
			})
			continue
		}
		plan.Changes = append(plan.Changes, Change{
			Severity: "safe", Code: "expose.added", Path: "services." + service + ".expose",
			Message: "adds " + domain + " on container port " + strconv.Itoa(newPort) + ".",
			To:      domain,
		})
	}
}

func compareResources(plan *ChangePlan, service string, before, after *Resources) {
	base := "services." + service + ".resources"
	if before == nil {
		before = &Resources{}
	}
	if after == nil {
		after = &Resources{}
	}
	compareNumber := func(oldValue, newValue float64, code, label string) {
		if oldValue == 0 && newValue == 0 {
			return
		}
		switch {
		case oldValue == 0:
			plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "resources." + code + ".added", Path: base + "." + code,
				Message: "sets a " + label + " limit of " + strconv.FormatFloat(newValue, 'f', -1, 64) + ".", To: strconv.FormatFloat(newValue, 'f', -1, 64)})
		case newValue == 0:
			plan.Changes = append(plan.Changes, Change{Severity: "confirm", Code: "resources." + code + ".removed", Path: base + "." + code,
				Message: "removes the " + label + " limit; the service can use more of the host.", From: strconv.FormatFloat(oldValue, 'f', -1, 64)})
		case oldValue != newValue:
			severity := "safe"
			verb := "raises"
			if newValue < oldValue {
				severity = "confirm"
				verb = "lowers"
			}
			plan.Changes = append(plan.Changes, Change{Severity: severity, Code: "resources." + code + ".changed", Path: base + "." + code,
				Message: verb + " the " + label + " limit from " + strconv.FormatFloat(oldValue, 'f', -1, 64) + " to " + strconv.FormatFloat(newValue, 'f', -1, 64) + ".",
				From:    strconv.FormatFloat(oldValue, 'f', -1, 64), To: strconv.FormatFloat(newValue, 'f', -1, 64)})
		}
	}
	compareNumber(before.CPU, after.CPU, "cpu", "CPU")
	compareSize := func(oldValue, newValue, field, label string) {
		if oldValue == "" && newValue == "" {
			return
		}
		if oldValue == "" {
			plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "resources." + field + ".added", Path: base + "." + field,
				Message: "sets a " + label + " limit of " + newValue + ".", To: newValue})
			return
		}
		if newValue == "" {
			plan.Changes = append(plan.Changes, Change{Severity: "confirm", Code: "resources." + field + ".removed", Path: base + "." + field,
				Message: "removes the " + label + " limit; the service can use more of the host.", From: oldValue})
			return
		}
		oldBytes, oldErr := ParseByteSize(oldValue)
		newBytes, newErr := ParseByteSize(newValue)
		if oldErr == nil && newErr == nil && oldBytes == newBytes {
			return
		}
		if oldErr == nil && newErr == nil && newBytes > oldBytes {
			plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "resources." + field + ".increased", Path: base + "." + field,
				Message: "raises the " + label + " limit from " + oldValue + " to " + newValue + ".", From: oldValue, To: newValue})
			return
		}
		plan.Changes = append(plan.Changes, Change{Severity: "confirm", Code: "resources." + field + ".decreased", Path: base + "." + field,
			Message: "lowers the " + label + " limit from " + oldValue + " to " + newValue + "; check current usage before deploying.", From: oldValue, To: newValue})
	}
	compareSize(before.Memory, after.Memory, "memory", "memory")
	// resources.storage is declarative metadata, not a limit. It is reported
	// through addUnenforcedPolicyNotes instead of being compared as if
	// TinyCloud enforced it.
}

// addUnenforcedPolicyNotes makes storage and volume policies visible in every
// plan. TinyCloud records them in tinycloud.json but does not enforce disk
// quotas or run backups, so the operator must know they are metadata only.
func addUnenforcedPolicyNotes(plan *ChangePlan, config Config) {
	names := make([]string, 0, len(config.Services))
	for name := range config.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		service := config.Services[name]
		if service.Resources != nil && service.Resources.Storage != "" {
			plan.Notes = append(plan.Notes,
				"Service "+name+" requests resources.storage "+service.Resources.Storage+". TinyCloud records this policy but does not enforce disk quotas.")
		}
		volumes := make([]string, 0, len(service.Volumes))
		for volume := range service.Volumes {
			volumes = append(volumes, volume)
		}
		sort.Strings(volumes)
		for _, volume := range volumes {
			policy := service.Volumes[volume]
			note := "Service " + name + " declares a size policy of " + policy.Size + " for volume " + volume + ". TinyCloud records it but does not enforce volume size limits."
			if policy.Backup {
				note += " Backups are requested but TinyCloud does not run them; keep your own backups."
			}
			plan.Notes = append(plan.Notes, note)
		}
	}
}

func compareVolumes(plan *ChangePlan, service string, before, after ServiceConfig, currentOwners map[string]string) {
	names := map[string]bool{}
	for name := range before.Volumes {
		names[name] = true
	}
	for name := range after.Volumes {
		names[name] = true
	}
	for name := range names {
		oldPolicy, hadOld := before.Volumes[name]
		newPolicy, hasNew := after.Volumes[name]
		path := "services." + service + ".volumes." + name
		switch {
		case !hadOld && hasNew:
			note := ""
			if newPolicy.Backup {
				note = " and requests backups, which TinyCloud does not run"
			}
			plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "volume.added", Path: path,
				Message: "records a " + newPolicy.Size + " size policy for the volume" + note + ". The size limit is not enforced.", To: newPolicy.Size})
		case hadOld && !hasNew:
			if owner, ok := currentOwners[name]; ok && owner != service {
				plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "volume.moved", Path: path,
					Message: "moves the volume policy to service " + owner + "; the data is preserved.", From: service, To: owner})
				continue
			}
			plan.Changes = append(plan.Changes, Change{Severity: "blocked", Code: "volume.removed", Path: path,
				Message: "removes the policy for volume " + name + ". TinyCloud cannot guarantee the data is preserved; back it up and confirm separately.", From: oldPolicy.Size})
		case hadOld && hasNew:
			if !oldPolicy.Backup && newPolicy.Backup {
				plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "volume.backup_enabled", Path: path,
					Message: "records backup=true for the volume. TinyCloud does not run backups; keep your own.", From: "off", To: "on"})
			} else if oldPolicy.Backup && !newPolicy.Backup {
				plan.Changes = append(plan.Changes, Change{Severity: "confirm", Code: "volume.backup_disabled", Path: path,
					Message: "records backup=false for the volume. TinyCloud never ran these backups.", From: "on", To: "off"})
			}
			if oldPolicy.Size != newPolicy.Size {
				oldBytes, oldErr := ParseByteSize(oldPolicy.Size)
				newBytes, newErr := ParseByteSize(newPolicy.Size)
				if oldErr == nil && newErr == nil && oldBytes == newBytes {
					continue
				}
				if oldErr == nil && newErr == nil && newBytes > oldBytes {
					plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "volume.size_increased", Path: path,
						Message: "records a larger size policy for the volume, from " + oldPolicy.Size + " to " + newPolicy.Size + ". The size limit is not enforced.", From: oldPolicy.Size, To: newPolicy.Size})
				} else {
					plan.Changes = append(plan.Changes, Change{Severity: "confirm", Code: "volume.size_decreased", Path: path,
						Message: "records a smaller size policy for the volume, from " + oldPolicy.Size + " to " + newPolicy.Size + ". The size limit is not enforced.", From: oldPolicy.Size, To: newPolicy.Size})
				}
			}
		}
	}
}

func comparePlans(plan *ChangePlan, current, baseline []PlanService, presenceHandled map[string]bool) {
	currentByName := map[string]PlanService{}
	baselineByName := map[string]PlanService{}
	for _, service := range current {
		currentByName[service.Name] = service
	}
	for _, service := range baseline {
		baselineByName[service.Name] = service
	}
	names := map[string]bool{}
	for name := range currentByName {
		names[name] = true
	}
	for name := range baselineByName {
		names[name] = true
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	for _, name := range ordered {
		before, hadBefore := baselineByName[name]
		after, hasAfter := currentByName[name]
		path := "compose.services." + name
		if !hadBefore && hasAfter && !presenceHandled[name] {
			plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "compose.service_added", Path: path,
				Message: "is added to the compose model. It is not described in tinycloud.json, so it runs as unmanaged."})
			continue
		}
		if hadBefore && !hasAfter && !presenceHandled[name] {
			plan.Changes = append(plan.Changes, Change{Severity: "confirm", Code: "compose.service_removed", Path: path,
				Message: "is removed from the compose model; its containers are stopped. Named volumes are preserved."})
			continue
		}
		if !hadBefore || !hasAfter {
			continue
		}
		if !sameBuild(before.Build, after.Build) {
			plan.Changes = append(plan.Changes, Change{Severity: "safe", Code: "build.changed", Path: path,
				Message: "build changes from " + describeBuild(before.Build) + " to " + describeBuild(after.Build) + ".",
				From:    describeBuild(before.Build), To: describeBuild(after.Build)})
		}
		if before.Image != after.Image {
			severity := "safe"
			message := "image changes from " + valueOr(before.Image, "(built)") + " to " + valueOr(after.Image, "(built)") + "."
			if before.Type == "database" || after.Type == "database" {
				severity = "confirm"
				message = "database image changes from " + valueOr(before.Image, "(built)") + " to " + valueOr(after.Image, "(built)") + "; verify the upgrade path and back up first."
			}
			plan.Changes = append(plan.Changes, Change{Severity: severity, Code: "image.changed", Path: path,
				Message: message, From: before.Image, To: after.Image})
		}
	}
}

func sameBuild(left, right *PlanBuild) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Context == right.Context &&
		valueOr(left.Dockerfile, "Dockerfile") == valueOr(right.Dockerfile, "Dockerfile") &&
		left.Target == right.Target
}

func describeBuild(build *PlanBuild) string {
	if build == nil {
		return "a pulled image"
	}
	target := ""
	if build.Target != "" {
		target = ", target " + build.Target
	}
	return "a build from " + build.Context + target
}

func describeService(service ServiceConfig) string {
	if service.Type == "database" {
		return "database (" + service.Engine + ")"
	}
	return "app"
}

func volumeOwners(config Config) map[string]string {
	owners := map[string]string{}
	for name, service := range config.Services {
		for volume := range service.Volumes {
			owners[volume] = name
		}
	}
	return owners
}

func domainOwners(config Config) map[string]string {
	owners := map[string]string{}
	for name, service := range config.Services {
		if service.Type != "app" {
			continue
		}
		for _, entry := range service.Expose {
			owners[entry.Domain] = name
		}
	}
	return owners
}

func PlanFromCompose(compose map[string]any, config Config) []PlanService {
	services, _ := compose["services"].(map[string]any)
	out := make([]PlanService, 0, len(services))
	for name, rawService := range services {
		serviceMap, _ := rawService.(map[string]any)
		if serviceMap == nil {
			continue
		}
		entry := PlanService{Name: name, Managed: false}
		if configured, ok := config.Services[name]; ok {
			entry.Managed = true
			entry.Type = configured.Type
			entry.Engine = configured.Engine
			entry.Expose = configured.Expose
			entry.Resources = configured.Resources
			for volumeName, policy := range configured.Volumes {
				entry.Volumes = append(entry.Volumes, PlanVolume{Name: volumeName, Size: policy.Size, Backup: policy.Backup})
			}
			sort.Slice(entry.Volumes, func(i, j int) bool { return entry.Volumes[i].Name < entry.Volumes[j].Name })
		}
		if image, ok := serviceMap["image"].(string); ok {
			entry.Image = image
		}
		if build, ok := serviceMap["build"].(map[string]any); ok {
			entry.Build = &PlanBuild{}
			entry.Build.Context, _ = build["context"].(string)
			entry.Build.Dockerfile, _ = build["dockerfile"].(string)
			entry.Build.Target, _ = build["target"].(string)
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func HashPlan(projectID, baseDeploymentID, commitSHA, composeDigest string, plan ChangePlan) string {
	payload := struct {
		Project string     `json:"project"`
		Base    string     `json:"base"`
		SHA     string     `json:"sha"`
		Digest  string     `json:"digest"`
		Plan    ChangePlan `json:"plan"`
	}{
		Project: projectID, Base: baseDeploymentID, SHA: commitSHA, Digest: composeDigest, Plan: plan,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
