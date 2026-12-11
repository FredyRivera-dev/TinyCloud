package dbstudio

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPostgresServices(t *testing.T) {
	config := []byte(`{
		"services": {
			"web": {"type": "app"},
			"db": {"type": "database", "engine": "postgres"},
			"cache": {"type": "database", "engine": "valkey"},
			"analytics": {"type": "database", "engine": "postgres"}
		}
	}`)
	got := PostgresServices(config)
	want := []string{"analytics", "db"}
	if len(got) != len(want) {
		t.Fatalf("PostgresServices = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PostgresServices = %v, want %v", got, want)
		}
	}
	if services := PostgresServices(nil); len(services) != 0 {
		t.Fatalf("nil config returned %v", services)
	}
	if services := PostgresServices([]byte(`not json`)); len(services) != 0 {
		t.Fatalf("invalid config returned %v", services)
	}
}

func TestInfoFromConfig(t *testing.T) {
	config := []byte(`{"services":{"db":{"type":"database","engine":"postgres"}}}`)
	info := InfoFromConfig(config, false, true, map[string]ContainerState{
		"db": {State: "running", Running: true},
	})
	if !info.Available || !info.CanWrite || info.Paused {
		t.Fatalf("unexpected info: %+v", info)
	}
	if len(info.Services) != 1 || !info.Services[0].Running || info.Services[0].Name != "db" {
		t.Fatalf("unexpected services: %+v", info.Services)
	}
}

func TestValidIdentifier(t *testing.T) {
	for _, value := range []string{"users", "public", "_private", "table_1", "user$1"} {
		if !ValidIdentifier(value) {
			t.Fatalf("ValidIdentifier(%q) = false", value)
		}
	}
	for _, value := range []string{"", "1table", "two words", "a-b", `a"b`, "a;b"} {
		if ValidIdentifier(value) {
			t.Fatalf("ValidIdentifier(%q) = true", value)
		}
	}
}

func TestQuoteLiteral(t *testing.T) {
	cases := []struct {
		value any
		want  string
	}{
		{nil, "NULL"},
		{true, "TRUE"},
		{false, "FALSE"},
		{"hello", "'hello'"},
		{"it's", "'it''s'"},
		{json.Number("12.5"), "12.5"},
		{float64(3.5), "3.5"},
		{int64(7), "7"},
		{map[string]any{"a": 1}, `'{"a":1}'`},
	}
	for _, tc := range cases {
		got, err := QuoteLiteral(tc.value)
		if err != nil {
			t.Fatalf("QuoteLiteral(%v) error: %v", tc.value, err)
		}
		if got != tc.want {
			t.Fatalf("QuoteLiteral(%v) = %q, want %q", tc.value, got, tc.want)
		}
	}
	if _, err := QuoteLiteral(json.Number("nope")); err == nil {
		t.Fatal("QuoteLiteral accepted an invalid number")
	}
}

func TestRowsSQL(t *testing.T) {
	query, err := RowsSQL("public", "users", "id", "desc", "email", "a%_b", 100, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		`"public"."users"`,
		`"email"::text ILIKE '%a\%\_b%' ESCAPE '\'`,
		`ORDER BY "id" DESC`,
		`LIMIT 101 OFFSET 200`,
	} {
		if !strings.Contains(query, part) {
			t.Fatalf("RowsSQL missing %q:\n%s", part, query)
		}
	}
	if _, err := RowsSQL("public", "users", "id; drop table users", "", "", "", 10, 0); err == nil {
		t.Fatal("RowsSQL accepted an invalid order column")
	}
	if _, err := RowsSQL("public", "users", "", "", "", "", 501, 0); err == nil {
		t.Fatal("RowsSQL accepted an oversized limit")
	}
}

func TestMutationSQL(t *testing.T) {
	insert, err := InsertSQL("public", "users", map[string]any{"email": "a@b.co", "id": json.Number("1")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(insert, `INSERT INTO "public"."users" ("email", "id") VALUES ('a@b.co', 1)`) {
		t.Fatalf("unexpected insert:\n%s", insert)
	}

	if _, err := UpdateSQL("public", "users", map[string]any{"email": "x"}, nil); err == nil {
		t.Fatal("UpdateSQL accepted an empty where")
	}
	update, err := UpdateSQL("public", "users", map[string]any{"email": nil}, map[string]any{"id": json.Number("1")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(update, `SET "email" = NULL`) || !strings.Contains(update, `WHERE "id" = 1`) {
		t.Fatalf("unexpected update:\n%s", update)
	}

	deleted, err := DeleteSQL("public", "users", map[string]any{"email": nil})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(deleted, `WHERE "email" IS NULL`) {
		t.Fatalf("unexpected delete:\n%s", deleted)
	}
}
