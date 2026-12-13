package deploy

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRequiredEnvNamesOnlyIncludesRequiredReferencesAndEnvFileNames(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	if err := os.WriteFile(filepath.Join(root, "web.env"), []byte("EXTRA=repository-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`
services:
  web:
    image: alpine
    environment:
      LITERAL: production
      EMPTY: ""
      BARE:
      FROM_REF: ${SECRET:-fallback}
      ESCAPED: "pa$$word"
      NESTED: ${OUTER:-${INNER}}
      REQUIRED_ERROR: ${MISSING:?define it}
      REQUIRED_QUESTION: ${QUESTION?define it}
      OPTIONAL_PLUS: ${PLUS:+alternate}
      OPTIONAL_DASH: ${DASH-default}
    env_file:
      - web.env
  worker:
    image: alpine
    environment:
      - LIST_LITERAL=value
      - LIST_BARE
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"BARE", "EXTRA", "INNER", "LIST_BARE", "MISSING", "QUESTION"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("required names = %v, want %v", names, want)
	}
}

func TestRequiredEnvNamesReadsLongEnvFileForm(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	if err := os.WriteFile(filepath.Join(root, "web.env"), []byte("FROM_LONG=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`
services:
  web:
    image: alpine
    env_file:
      - path: web.env
        required: true
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"FROM_LONG"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("required names = %v, want %v", names, want)
	}
}

func TestRequiredEnvNamesFollowsExtendsFiles(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	if err := os.WriteFile(filepath.Join(root, "base.yml"), []byte(`
services:
  base:
    image: alpine
    environment:
      FROM_BASE: ${BASE_SECRET}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`
services:
  web:
    extends:
      file: base.yml
      service: base
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"BASE_SECRET"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("required names = %v, want %v", names, want)
	}
}

func TestRequiredEnvNamesRejectsUnescapedPasswordHashes(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	raw := []byte(`
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    content: |
      basic_auth {
        fredy $2a$14$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB.
      }
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err == nil {
		t.Fatalf("expected an unescaped hash error, got names %v", names)
	}
	if !strings.Contains(err.Error(), "password hash") || !strings.Contains(err.Error(), "configs.caddyfile.content") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRequiredEnvNamesRejectsPartiallyEscapedPasswordHashes(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	raw := []byte(`
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    content: |
      fredy $$2a$14$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB.
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err == nil {
		t.Fatalf("expected a partially escaped hash error, got names %v", names)
	}
	if !strings.Contains(err.Error(), "password hash") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRequiredEnvNamesRejectsUnescapedArgon2Hashes(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	raw := []byte(`
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    content: |
      fredy $argon2id$v=19$m=65536,t=3,p=4$c29tZXNhbHQ$RdescudvJCsgt3ub+b+dWRWJTmaaJObG
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err == nil {
		t.Fatalf("expected an argon2 hash error, got names %v", names)
	}
	if !strings.Contains(err.Error(), "password hash") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRequiredEnvNamesAcceptsEscapedPasswordHashes(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yml")
	raw := []byte(`
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    content: |
      basic_auth {
        fredy $$2a$$14$$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB.
      }
`)
	names, err := RequiredEnvNames(root, composePath, raw)
	if err != nil {
		t.Fatalf("escaped hash must be accepted: %v", err)
	}
	if len(names) != 0 {
		t.Fatalf("escaped hash produced requirements: %v", names)
	}
}
