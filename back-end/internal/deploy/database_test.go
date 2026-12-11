package deploy

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestScanSQL(t *testing.T) {
	cases := []struct {
		name       string
		sql        string
		keyword    string
		statements int
	}{
		{"select", "select * from users", "select", 1},
		{"leading comment", "-- hello\n/* block */ SELECT 1", "select", 1},
		{"trailing semicolon", "select 1;", "select", 1},
		{"empty", "  ; ; ", "", 0},
		{"two statements", "select 1; select 2;", "select", 2},
		{"semicolon in string", "select ';' as value", "select", 1},
		{"semicolon in quoted identifier", `select 1 as "a;b"`, "select", 1},
		{"semicolon in dollar quote", "create function f() returns int as $$ begin; return 1; end; $$ language plpgsql", "create", 1},
		{"semicolon in comment", "select 1 -- ; not a separator\n", "select", 1},
		{"nested block comment", "/* a /* b */ c */ update users set x = 1", "update", 1},
		{"escaped quote", `select 'it''s fine'`, "select", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keyword, statements := scanSQL(tc.sql)
			if keyword != tc.keyword || statements != tc.statements {
				t.Fatalf("scanSQL(%q) = %q, %d; want %q, %d",
					tc.sql, keyword, statements, tc.keyword, tc.statements)
			}
		})
	}
}

func TestParseQueryOutputSelect(t *testing.T) {
	output := []byte("name,age,note\nana,30,\n,\u2400,\"multi\nline\"\n")
	result, err := parseQueryOutput(output, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Columns) != 3 || result.Columns[0] != "name" {
		t.Fatalf("columns = %v", result.Columns)
	}
	if result.RowCount != 2 {
		t.Fatalf("row count = %d, want 2", result.RowCount)
	}
	if result.Rows[0][0] == nil || *result.Rows[0][0] != "ana" {
		t.Fatalf("first value = %v", result.Rows[0][0])
	}
	if result.Rows[0][2] == nil || *result.Rows[0][2] != "" {
		t.Fatalf("empty string should stay an empty string, got %v", result.Rows[0][2])
	}
	if result.Rows[1][0] == nil || *result.Rows[1][0] != "" {
		t.Fatalf("empty field should stay an empty string, got %v", result.Rows[1][0])
	}
	if result.Rows[1][1] != nil {
		t.Fatal("sentinel field should become NULL")
	}
	if result.Rows[1][2] == nil || *result.Rows[1][2] != "multi\nline" {
		t.Fatalf("multiline value = %v", result.Rows[1][2])
	}
}

func TestParseQueryOutputDML(t *testing.T) {
	output := []byte("id,name\n1,ana\nINSERT 0 1")
	result, err := parseQueryOutput(output, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Command != "INSERT 0 1" {
		t.Fatalf("command = %q", result.Command)
	}
	if result.RowCount != 1 || result.Columns[0] != "id" {
		t.Fatalf("unexpected result: %+v", result)
	}

	onlyTag, err := parseQueryOutput([]byte("UPDATE 3"), false)
	if err != nil {
		t.Fatal(err)
	}
	if onlyTag.Command != "UPDATE 3" || len(onlyTag.Columns) != 0 || len(onlyTag.Rows) != 0 {
		t.Fatalf("unexpected tag result: %+v", onlyTag)
	}

	empty, err := parseQueryOutput(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Columns == nil || empty.Rows == nil {
		t.Fatal("empty results must encode as arrays, not null")
	}
}

func TestParseQueryOutputLimitsRows(t *testing.T) {
	var builder strings.Builder
	builder.WriteString("id\n")
	for i := 0; i < 1001; i++ {
		builder.WriteString("1\n")
	}
	result, err := parseQueryOutput([]byte(builder.String()), true)
	if err != nil {
		t.Fatal(err)
	}
	if result.RowCount != 1000 || !result.Truncated {
		t.Fatalf("row count = %d, truncated = %v", result.RowCount, result.Truncated)
	}
}

func TestTrimTrailingSemicolons(t *testing.T) {
	if got := trimTrailingSemicolons(" select 1; ; "); got != "select 1" {
		t.Fatalf("trimTrailingSemicolons = %q", got)
	}
}

func TestCleanDatabaseError(t *testing.T) {
	err := errors.New("docker failed: psql:<stdin>:2: ERROR:  relation \"nope\" does not exist")
	if got := cleanDatabaseError(err); got != `ERROR:  relation "nope" does not exist` {
		t.Fatalf("cleanDatabaseError = %q", got)
	}
}

func TestParseJSONOutput(t *testing.T) {
	// Tuples-only psql output: the JSON value arrives bare, on one line.
	got, err := parseJSONOutput([]byte("{\"a\": 1, \"b\": \"x,y\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"a": 1, "b": "x,y"}` {
		t.Fatalf("bare JSON = %s", got)
	}

	// CSV output from the old path: header row plus one quoted field.
	got, err = parseJSONOutput([]byte("jsonb_build_object\n\"{\"\"a\"\": 1}\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"a": 1}` {
		t.Fatalf("csv JSON = %s", got)
	}

	got, err = parseJSONOutput([]byte(nullSentinel + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "null" {
		t.Fatalf("null sentinel = %s", got)
	}

	if _, err := parseJSONOutput([]byte("coalesce\nnot json\n")); err == nil {
		t.Fatal("expected invalid output to be rejected")
	}
	if _, err := parseJSONOutput(nil); err == nil {
		t.Fatal("expected empty output to be rejected")
	}
}

func TestQueryResultJSONUsesNull(t *testing.T) {
	output := []byte("id\n\u2400\n")
	result, err := parseQueryOutput(output, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"rows":[[null]]`) {
		t.Fatalf("unexpected JSON: %s", raw)
	}
}
