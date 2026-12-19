package deploy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validConfig = `{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {
    "web": {
      "type": "app",
      "expose": [{"domain": "app.example.com", "port": 3000}],
      "resources": {"cpu": 0.5, "memory": "256MB"}
    },
    "db": {
      "type": "database",
      "engine": "postgres",
      "volumes": {"data": {"size": "1GB", "backup": true}}
    }
  }
}`

func mustConfig(t *testing.T, raw string) Config {
	t.Helper()
	cfg, diags := ParseConfig([]byte(raw))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	return cfg
}

func TestParseConfigValid(t *testing.T) {
	cfg := mustConfig(t, validConfig)
	if cfg.Version != 2 || cfg.Compose != "docker-compose.yml" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.Services["web"].Expose[0].Domain != "app.example.com" {
		t.Fatalf("missing expose: %+v", cfg.Services["web"])
	}
	if cfg.Services["db"].Engine != "postgres" {
		t.Fatalf("missing engine: %+v", cfg.Services["db"])
	}
}

func TestParseConfigRejectsDatabaseExposeAndTrailingData(t *testing.T) {
	raw := `{"version":2,"services":{"db":{"type":"database","engine":"postgres","expose":[{"domain":"db.example.com","port":5432}]}}}`
	_, diags := ParseConfig([]byte(raw))
	if len(diags) == 0 {
		t.Fatal("expected database expose to be rejected")
	}
	if _, diags := ParseConfig([]byte(validConfig + ` {}`)); len(diags) == 0 {
		t.Fatal("expected trailing data to be rejected")
	}
}

func TestCompareBlocksEngineAndVolumeRemoval(t *testing.T) {
	baselineConfig := mustConfig(t, validConfig)
	current := mustConfig(t, validConfig)
	db := current.Services["db"]
	db.Engine = "mariadb"
	delete(db.Volumes, "data")
	current.Services["db"] = db

	plan := Compare(current, PlanFromCompose(map[string]any{
		"services": map[string]any{
			"web": map[string]any{"image": "nginx"},
			"db":  map[string]any{"image": "mariadb:11"},
		},
	}, current), Baseline{ID: "base", SHA: "abc", Config: &baselineConfig, PlanComplete: true})
	if !plan.Blocked {
		t.Fatalf("expected blocked plan, got %+v", plan)
	}
	codes := map[string]bool{}
	for _, change := range plan.Changes {
		codes[change.Code] = true
	}
	if !codes["service.engine_changed"] || !codes["volume.removed"] {
		t.Fatalf("missing expected changes: %+v", plan.Changes)
	}
}

func TestCompareConfirmsServiceRemoval(t *testing.T) {
	baselineConfig := mustConfig(t, validConfig)
	current := mustConfig(t, validConfig)
	delete(current.Services, "web")
	plan := Compare(current, PlanFromCompose(map[string]any{
		"services": map[string]any{"db": map[string]any{"image": "postgres:17"}},
	}, current), Baseline{ID: "base", SHA: "abc", Config: &baselineConfig, PlanComplete: true})
	if plan.Blocked || !plan.RequiresConfirmation {
		t.Fatalf("expected confirmation plan, got %+v", plan)
	}
	found := false
	for _, change := range plan.Changes {
		if change.Code == "service.removed" {
			found = true
			if change.Severity != "confirm" {
				t.Fatalf("service removal must be confirm: %+v", change)
			}
		}
	}
	if !found {
		t.Fatalf("missing service.removed: %+v", plan.Changes)
	}
}

func TestNormalizeAppliesPolicyAndEnvFileValues(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "tinycloud.json"), []byte(validConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docker-compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "web.env"), []byte("# ignored value\nBAR=repository-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := mustConfig(t, validConfig)
	resolved := &ResolvedCompose{
		ComposePath: filepath.Join(root, "docker-compose.yml"),
		Model: map[string]any{
			"services": map[string]any{
				"web": map[string]any{
					"image":       "nginx:alpine",
					"env_file":    []any{map[string]any{"path": "web.env", "required": true}},
					"environment": map[string]any{"FOO": "${FOO}"},
					"ports":       []any{map[string]any{"target": 80, "published": "8080"}},
					"volumes":     []any{map[string]any{"type": "volume", "source": "data", "target": "/data", "volume": map[string]any{}}},
				},
				"db": map[string]any{
					"image":   "postgres:17",
					"volumes": []any{map[string]any{"type": "volume", "source": "data", "target": "/var/lib/postgresql/data", "volume": map[string]any{}}},
				},
			},
			"volumes": map[string]any{"data": map[string]any{"name": "repo_data"}},
		},
	}
	normalized, err := Normalize(context.Background(), root, "project-id", "demo", "deployment-id", "0123456789abcdef", cfg, resolved, map[string]string{
		"FOO": "foo-value",
		"BAR": "ui-value",
	})
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	if normalized.Digest == "" {
		t.Fatal("missing digest")
	}
	services := normalized.Model["services"].(map[string]any)
	web := services["web"].(map[string]any)
	if _, exists := web["ports"]; exists {
		t.Fatal("ports were not removed")
	}
	environment := web["environment"].(map[string]any)
	if environment["BAR"] != "${BAR}" || environment["FOO"] != "${FOO}" {
		t.Fatalf("env_file values were not referenced: %+v", environment)
	}
	labels := web["labels"].(map[string]any)
	if labels["tinycloud.project"] != "demo" || labels["tinycloud.deployment-id"] != "deployment-id" {
		t.Fatalf("missing labels: %+v", labels)
	}
	networks := normalized.Model["networks"].(map[string]any)
	defaultNetwork := networks["default"].(map[string]any)
	if defaultNetwork["name"] != "tc-demo-net" {
		t.Fatalf("unexpected network: %+v", defaultNetwork)
	}
	webNetworks := web["networks"].(map[string]any)
	aliases := webNetworks["default"].(map[string]any)["aliases"].([]any)
	if len(aliases) != 1 || aliases[0] != "tc-demo-web" {
		t.Fatalf("missing service alias: %+v", aliases)
	}
	volumes := normalized.Model["volumes"].(map[string]any)
	if _, exists := volumes["data"].(map[string]any)["name"]; exists {
		t.Fatal("fixed compose volume name was kept")
	}
	if _, err := json.Marshal(normalized.Model); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeRejectsDatabasePortsAndFixedContainerName(t *testing.T) {
	root := t.TempDir()
	cfg := mustConfig(t, validConfig)
	resolved := &ResolvedCompose{
		ComposePath: filepath.Join(root, "docker-compose.yml"),
		Model: map[string]any{
			"services": map[string]any{
				"web": map[string]any{"image": "nginx"},
				"db":  map[string]any{"image": "postgres:17", "ports": []any{"5432:5432"}},
			},
		},
	}
	if _, err := Normalize(context.Background(), root, "project-id", "demo", "deployment-id", "abc", cfg, resolved, nil); err == nil {
		t.Fatal("expected database ports to be rejected")
	}
	resolved.Model["services"].(map[string]any)["db"] = map[string]any{"image": "postgres:17"}
	resolved.Model["services"].(map[string]any)["web"] = map[string]any{"image": "nginx", "container_name": "fixed"}
	if _, err := Normalize(context.Background(), root, "project-id", "demo", "deployment-id", "abc", cfg, resolved, nil); err == nil || !strings.Contains(err.Error(), "container_name") {
		t.Fatalf("expected container_name rejection, got %v", err)
	}
}

func TestNormalizeAllowsDatabaseExpose(t *testing.T) {
	root := t.TempDir()
	cfg := mustConfig(t, validConfig)
	resolved := &ResolvedCompose{
		ComposePath: filepath.Join(root, "docker-compose.yml"),
		Model: map[string]any{
			"services": map[string]any{
				"web": map[string]any{"image": "nginx"},
				"db":  map[string]any{"image": "postgres:17", "expose": []any{"5432"}},
			},
		},
	}
	normalized, err := Normalize(context.Background(), root, "project-id", "demo", "deployment-id", "abc", cfg, resolved, nil)
	if err != nil {
		t.Fatalf("database expose must be allowed: %v", err)
	}
	db := normalized.Model["services"].(map[string]any)["db"].(map[string]any)
	if _, exists := db["expose"]; exists {
		t.Fatal("compose expose was not removed from the normalized model")
	}
}

func TestNormalizeRejectsHostPathVolumes(t *testing.T) {
	const webConfig = `{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {
    "web": {
      "type": "app",
      "expose": [{"domain": "app.example.com", "port": 3000}]
    }
  }
}`
	root := t.TempDir()
	cfg := mustConfig(t, webConfig)
	cases := []struct {
		name  string
		model map[string]any
		want  string
		extra string
	}{
		{
			name: "driver_opts bind",
			model: map[string]any{
				"services": map[string]any{
					"web": map[string]any{
						"image":   "nginx",
						"volumes": []any{map[string]any{"type": "volume", "source": "downloads", "target": "/downloads", "volume": map[string]any{}}},
					},
				},
				"volumes": map[string]any{
					"downloads": map[string]any{
						"driver": "local",
						"driver_opts": map[string]any{
							"type":   "none",
							"o":      "bind",
							"device": "/home/fredy/metube-data/downloads",
						},
					},
				},
			},
			want:  "/home/fredy/metube-data/downloads",
			extra: "disguised as a named volume",
		},
		{
			name: "long bind mount",
			model: map[string]any{
				"services": map[string]any{
					"web": map[string]any{
						"image":   "nginx",
						"volumes": []any{map[string]any{"type": "bind", "source": "/home/fredy/metube-data/downloads", "target": "/downloads"}},
					},
				},
			},
			want: "bind-mounts host path",
		},
		{
			name: "short bind mount",
			model: map[string]any{
				"services": map[string]any{
					"web": map[string]any{
						"image":   "nginx",
						"volumes": []any{"/home/fredy/metube-data/downloads:/downloads"},
					},
				},
			},
			want: "bind-mounts host path",
		},
		{
			name: "anonymous volume",
			model: map[string]any{
				"services": map[string]any{
					"web": map[string]any{
						"image":   "nginx",
						"volumes": []any{"/downloads"},
					},
				},
			},
			want: "anonymous volume",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolved := &ResolvedCompose{
				ComposePath: filepath.Join(root, "docker-compose.yml"),
				Model:       tc.model,
			}
			_, err := Normalize(context.Background(), root, "project-id", "demo", "deployment-id", "abc", cfg, resolved, nil)
			if err == nil {
				t.Fatalf("expected %s to be rejected", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err, tc.want)
			}
			if tc.extra != "" && !strings.Contains(err.Error(), tc.extra) {
				t.Fatalf("error %q does not contain %q", err, tc.extra)
			}
		})
	}
}

func TestCompareNotesDeclarativeStorageAndVolumePolicies(t *testing.T) {
	cfg := mustConfig(t, validConfig)
	web := cfg.Services["web"]
	web.Resources.Storage = "1GiB"
	cfg.Services["web"] = web

	// No baseline: a first deployment must still say that storage and volume
	// policies are recorded but not enforced.
	plan := Compare(cfg, PlanFromCompose(map[string]any{
		"services": map[string]any{
			"web": map[string]any{"image": "nginx"},
			"db":  map[string]any{"image": "postgres:17"},
		},
	}, cfg), Baseline{})
	if plan.Blocked || plan.RequiresConfirmation {
		t.Fatalf("declarative policies must not block or require confirmation: %+v", plan)
	}
	notes := strings.Join(plan.Notes, "\n")
	for _, want := range []string{
		"Service web requests resources.storage 1GiB",
		"does not enforce disk quotas",
		"Service db declares a size policy of 1GB for volume data",
		"does not enforce volume size limits",
		"Backups are requested but TinyCloud does not run them",
	} {
		if !strings.Contains(notes, want) {
			t.Fatalf("plan notes %q do not contain %q", notes, want)
		}
	}
}

func TestNormalizeAppliesCPUAndMemoryButNotStorage(t *testing.T) {
	root := t.TempDir()
	cfg := mustConfig(t, validConfig)
	web := cfg.Services["web"]
	web.Resources.Storage = "1GiB"
	cfg.Services["web"] = web
	resolved := &ResolvedCompose{
		ComposePath: filepath.Join(root, "docker-compose.yml"),
		Model: map[string]any{
			"services": map[string]any{
				"web": map[string]any{"image": "nginx"},
				"db":  map[string]any{"image": "postgres:17"},
			},
		},
	}
	normalized, err := Normalize(context.Background(), root, "project-id", "demo", "deployment-id", "abc", cfg, resolved, nil)
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	webModel := normalized.Model["services"].(map[string]any)["web"].(map[string]any)
	if webModel["cpus"] != "0.5" || webModel["mem_limit"] != "256MB" {
		t.Fatalf("cpu and memory limits were not applied: %+v", webModel)
	}
	for _, key := range []string{"storage", "storage_opt", "disk_quota"} {
		if _, exists := webModel[key]; exists {
			t.Fatalf("storage policy must not be applied as %s: %+v", key, webModel)
		}
	}
}

func TestRequiredEnvNamesDiscoversValuesWithoutReadingThem(t *testing.T) {
	root := t.TempDir()
	compose := filepath.Join(root, "docker-compose.yml")
	raw := []byte(`services:
  web:
    image: nginx
    env_file: web.env
    environment:
      - DIRECT=value
      - REF=${FROM_UI}
      - PASS_THROUGH
`)
	if err := os.WriteFile(compose, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "web.env"), []byte("FROM_FILE=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("FROM_DOTENV=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := RequiredEnvNames(root, compose, raw)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(names, ",")
	// env_file and .env entries contribute their names; ${FROM_UI} and the
	// bare pass-through variable also need a UI value. Literal entries do not.
	// Repository values are never read.
	if got != "FROM_DOTENV,FROM_FILE,FROM_UI,PASS_THROUGH" {
		t.Fatalf("required env names = %s", got)
	}
}
