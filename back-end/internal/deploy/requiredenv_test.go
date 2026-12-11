package deploy

import (
	"os"
	"path/filepath"
	"reflect"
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
