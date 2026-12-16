package projectconfig

import (
	"strings"
	"testing"
)

func TestParseComposeServicesAndSuggestions(t *testing.T) {
	raw := []byte(`
services:
  web:
    build: .
    ports:
      - "8080:3000"
    expose:
      - "3001"
    deploy:
      resources:
        limits:
          cpus: "0.5"
          memory: 512m
    storage_opt:
      size: 1g
    volumes:
      - uploads:/app/uploads
      - ./local:/local
      - /anonymous
    extends:
      service: base
  db:
    image: docker.io/library/postgres:16
    mem_limit: 1g
    ports:
      - "5432:5432"
    volumes:
      - data:/var/lib/postgresql/data
      - uploads:/shared
  redis:
    image: redis:7-alpine
    volumes:
      - cache:/data
  cloudflared:
    image: cloudflare/cloudflared:latest
  worker:
    image: ghcr.io/acme/worker:latest
  noop:
    image: busybox
volumes:
  uploads:
  data:
    driver: local
  cache:
`)

	doc, err := Parse("docker-compose.yml", raw)
	if err != nil {
		t.Fatal(err)
	}
	if doc.File != "docker-compose.yml" {
		t.Fatalf("file = %q", doc.File)
	}
	if len(doc.Services) != 6 {
		t.Fatalf("services = %d, want 6", len(doc.Services))
	}

	web := doc.Services[0]
	if web.Name != "web" || web.Type != "app" || web.Engine != "" {
		t.Fatalf("unexpected web detection: %+v", web)
	}
	if web.Source != "build: ." {
		t.Fatalf("web source = %q", web.Source)
	}
	if len(web.Ports) != 2 || web.Ports[0] != 3000 || web.Ports[1] != 3001 {
		t.Fatalf("web ports = %v", web.Ports)
	}
	if web.Resources == nil || web.Resources.CPU != 0.5 || web.Resources.Memory != "512MiB" || web.Resources.Storage != "1GiB" {
		t.Fatalf("web resources = %+v", web.Resources)
	}
	if len(web.Volumes) != 1 || web.Volumes[0].Name != "uploads" || web.Volumes[0].Size != "1GiB" || web.Volumes[0].Backup {
		t.Fatalf("web volumes = %+v", web.Volumes)
	}
	joinedWebWarnings := strings.Join(web.Warnings, "\n")
	for _, want := range []string{"publishes host port(s) 8080", "TinyCloud ignores host ports", "bind mount", "anonymous volume", "extends"} {
		if !strings.Contains(joinedWebWarnings, want) {
			t.Fatalf("web warnings missing %q: %v", want, web.Warnings)
		}
	}

	db := doc.Services[1]
	if db.Type != "database" || db.Engine != "postgres" {
		t.Fatalf("unexpected db detection: %+v", db)
	}
	if db.Resources == nil || db.Resources.Memory != "1GiB" {
		t.Fatalf("db resources = %+v", db.Resources)
	}
	if len(db.Volumes) != 1 || db.Volumes[0].Name != "data" || db.Volumes[0].Size != "10GiB" || !db.Volumes[0].Backup {
		t.Fatalf("db volumes = %+v", db.Volumes)
	}
	if !strings.Contains(strings.Join(db.Warnings, "\n"), "database services are internal") {
		t.Fatalf("db warnings = %v", db.Warnings)
	}

	redis := doc.Services[2]
	if redis.Type != "database" || redis.Engine != "redis" {
		t.Fatalf("unexpected redis detection: %+v", redis)
	}
	if len(redis.Volumes) != 1 || redis.Volumes[0].Name != "cache" || redis.Volumes[0].Size != "1GiB" || !redis.Volumes[0].Backup {
		t.Fatalf("redis volumes = %+v", redis.Volumes)
	}

	cloudflared := doc.Services[3]
	if cloudflared.Type != "skip" {
		t.Fatalf("cloudflared type = %q, want skip", cloudflared.Type)
	}
	worker := doc.Services[4]
	if worker.Type != "skip" {
		t.Fatalf("worker type = %q, want skip", worker.Type)
	}
}

func TestParseIncludeAndVolumeWarnings(t *testing.T) {
	raw := []byte(`
include:
  - other.yml
services:
  app:
    image: nginx
  db:
    image: mysql:8
volumes:
  external_data:
    external: true
  custom:
    driver: nfs
    driver_opts:
      type: nfs
`)
	doc, err := Parse("compose.yaml", raw)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Include {
		t.Fatal("expected include to be detected")
	}
	warnings := strings.Join(doc.Warnings, "\n")
	for _, want := range []string{"include is not supported", "external", "unsupported driver", "driver_opts"} {
		if !strings.Contains(warnings, want) {
			t.Fatalf("warnings missing %q: %v", want, doc.Warnings)
		}
	}
	if doc.Services[0].Type != "skip" {
		t.Fatalf("nginx with no ports/build should default to skip per policy, got %+v", doc.Services[0])
	}
}

func TestParseAppWithPortsAndImageAliases(t *testing.T) {
	raw := []byte(`
services:
  web:
    image: nginx:alpine
    ports:
      - "80:8080"
    cpus: 0.25
  mariadb:
    image: mariadb:11
  mongo:
    image: mongo:7
  valkey:
    image: valkey/valkey:8
  api:
    build:
      context: ./api
      dockerfile: Dockerfile
`)
	doc, err := Parse("docker-compose.yml", raw)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Services[0].Type != "app" || doc.Services[0].Ports[0] != 8080 {
		t.Fatalf("unexpected web: %+v", doc.Services[0])
	}
	if doc.Services[0].Resources == nil || doc.Services[0].Resources.CPU != 0.25 {
		t.Fatalf("unexpected web resources: %+v", doc.Services[0].Resources)
	}
	if doc.Services[0].Source != "nginx:alpine" {
		t.Fatalf("unexpected web source: %q", doc.Services[0].Source)
	}
	for index, want := range []string{"mariadb", "mongodb", "valkey"} {
		service := doc.Services[index+1]
		if service.Type != "database" || service.Engine != want {
			t.Fatalf("service %s = %+v, want engine %s", service.Name, service, want)
		}
	}
	api := doc.Services[4]
	if api.Type != "app" || api.Source != "build: ./api" {
		t.Fatalf("unexpected api: %+v", api)
	}
}

func TestParseRejectsMissingServicesAndInvalidYAML(t *testing.T) {
	if _, err := Parse("compose.yaml", []byte("version: '3'\n")); err == nil {
		t.Fatal("expected an error when services are missing")
	}
	if _, err := Parse("compose.yaml", []byte("services: [\n")); err == nil {
		t.Fatal("expected an error for invalid YAML")
	}
	if _, err := Parse("compose.yaml", []byte("")); err == nil {
		t.Fatal("expected an error for an empty file")
	}
}

func TestValidateConfig(t *testing.T) {
	rawCompose := []byte(`
services:
  web:
    build: .
    ports:
      - "3000"
  db:
    image: postgres:16
  worker:
    image: busybox
`)
	doc, err := Parse("docker-compose.yml", rawCompose)
	if err != nil {
		t.Fatal(err)
	}
	zones := []string{"example.com"}

	valid := []byte(`{
		"version": 2,
		"compose": "docker-compose.yml",
		"services": {
			"web": {
				"type": "app",
				"expose": [{"domain": "app.example.com", "port": 3000}],
				"resources": {"cpu": 0.5, "memory": "512MiB"},
				"volumes": {"uploads": {"size": "1GiB", "backup": true}}
			},
			"db": {"type": "database", "engine": "postgres", "volumes": {"data": {"size": "10GiB", "backup": true}}}
		}
	}`)
	result := ValidateConfig(valid, doc, zones)
	if !result.Valid {
		t.Fatalf("expected valid config, got errors: %+v", result.Errors)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Path != "services.worker" ||
		result.Warnings[0].Message != "is not described in tinycloud.json" {
		t.Fatalf("unexpected warnings: %+v", result.Warnings)
	}

	tests := []struct {
		name      string
		config    string
		wantPath  string
		wantError bool
	}{
		{
			name:      "domain outside linked zone",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"web":{"type":"app","expose":[{"domain":"app.other.com","port":3000}]}}}`,
			wantPath:  "services.web.expose[0].domain",
			wantError: true,
		},
		{
			name:      "uppercase domain",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"web":{"type":"app","expose":[{"domain":"App.example.com","port":3000}]}}}`,
			wantPath:  "services.web.expose[0].domain",
			wantError: true,
		},
		{
			name:      "duplicate domain",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"web":{"type":"app","expose":[{"domain":"app.example.com","port":3000},{"domain":"app.example.com","port":3001}]}}}`,
			wantPath:  "services.web.expose[1].domain",
			wantError: true,
		},
		{
			name:      "invalid port",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"web":{"type":"app","expose":[{"domain":"app.example.com","port":70000}]}}}`,
			wantPath:  "services.web.expose[0].port",
			wantError: true,
		},
		{
			name:      "wrong compose file",
			config:    `{"version":2,"compose":"compose.yaml","services":{"web":{"type":"app"}}}`,
			wantPath:  "compose",
			wantError: true,
		},
		{
			name:      "unknown service",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"ghost":{"type":"app"}}}`,
			wantPath:  "services.ghost",
			wantError: true,
		},
		{
			name:      "no services",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{}}`,
			wantPath:  "services",
			wantError: true,
		},
		{
			name:      "database with expose",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"db":{"type":"database","engine":"postgres","expose":[{"domain":"db.example.com","port":5432}]}}}`,
			wantPath:  "services.db.expose",
			wantError: true,
		},
		{
			name:      "empty resources",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"web":{"type":"app","resources":{}}}}`,
			wantPath:  "services.web.resources",
			wantError: true,
		},
		{
			name:      "empty volumes",
			config:    `{"version":2,"compose":"docker-compose.yml","services":{"web":{"type":"app","volumes":{}}}}`,
			wantPath:  "services.web.volumes",
			wantError: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := ValidateConfig([]byte(test.config), doc, zones)
			if result.Valid != !test.wantError {
				t.Fatalf("valid = %v, want %v, errors: %+v", result.Valid, !test.wantError, result.Errors)
			}
			if !test.wantError {
				return
			}
			found := false
			for _, issue := range result.Errors {
				if issue.Path == test.wantPath || strings.HasPrefix(issue.Path, test.wantPath+".") {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("no error at %q in %+v", test.wantPath, result.Errors)
			}
		})
	}
}

func TestValidateConfigIncludeAndLimits(t *testing.T) {
	doc, err := Parse("compose.yaml", []byte(`
include:
  - base.yml
services:
  web:
    image: nginx
`))
	if err != nil {
		t.Fatal(err)
	}
	result := ValidateConfig([]byte(`{"version":2,"compose":"compose.yaml","services":{"web":{"type":"app"}}}`), doc, []string{"example.com"})
	if result.Valid {
		t.Fatal("expected include to be rejected")
	}
	found := false
	for _, issue := range result.Errors {
		if issue.Path == "compose" && strings.Contains(issue.Message, "include is not supported") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected include error, got %+v", result.Errors)
	}

	oversized := []byte(`{"version":2,"compose":"compose.yaml","services":{}}` + strings.Repeat(" ", MaxConfigBytes))
	result = ValidateConfig(oversized, doc, nil)
	if result.Valid || len(result.Errors) == 0 || !strings.Contains(result.Errors[0].Message, "64 KiB") {
		t.Fatalf("expected size error, got %+v", result)
	}
}
