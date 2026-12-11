// Package dbstudio holds the pieces of the database studio that both the API
// and the deployer share: Postgres service detection, the SQL builders used to
// read metadata and rows, and the Postgres-backed job queue that keeps the API
// out of the Docker socket.
package dbstudio

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Service is one database service declared by a project deployment. Only
// Postgres services are returned today.
type Service struct {
	Name    string `json:"name"`
	Engine  string `json:"engine"`
	State   string `json:"state"`
	Running bool   `json:"running"`
}

// Info is the payload the sidebar and the database pages use to decide
// whether the module is available.
type Info struct {
	Available bool      `json:"available"`
	Paused    bool      `json:"paused"`
	CanWrite  bool      `json:"can_write"`
	Services  []Service `json:"services"`
}

type deploymentConfig struct {
	Services map[string]deploymentService `json:"services"`
}

type deploymentService struct {
	Type   string `json:"type"`
	Engine string `json:"engine"`
}

// PostgresServices reads the deployment config and returns the Postgres
// database services in a stable order. Business databases are declared as
// type "database" with engine "postgres"; anything else is ignored.
func PostgresServices(configJSON []byte) []string {
	if len(configJSON) == 0 || string(configJSON) == "null" {
		return []string{}
	}
	var cfg deploymentConfig
	if err := json.Unmarshal(configJSON, &cfg); err != nil {
		return []string{}
	}
	names := make([]string, 0)
	for name, service := range cfg.Services {
		if strings.EqualFold(service.Type, "database") && strings.EqualFold(service.Engine, "postgres") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// InfoFromConfig builds the module state from the deployment config and the
// latest container samples.
func InfoFromConfig(configJSON []byte, paused, canWrite bool, states map[string]ContainerState) Info {
	names := PostgresServices(configJSON)
	services := make([]Service, 0, len(names))
	for _, name := range names {
		state := states[name]
		services = append(services, Service{
			Name:    name,
			Engine:  "postgres",
			State:   state.State,
			Running: state.Running,
		})
	}
	return Info{
		Available: len(services) > 0,
		Paused:    paused,
		CanWrite:  canWrite,
		Services:  services,
	}
}

// ContainerState is the subset of a sampled container the module needs.
type ContainerState struct {
	State   string
	Running bool
}

// QuoteIdent quotes a Postgres identifier. Callers must still validate that
// user supplied names are plain identifiers with ValidIdentifier.
func QuoteIdent(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

// QualifiedTable renders a schema-qualified, quoted table name.
func QualifiedTable(schema, table string) string {
	return QuoteIdent(schema) + "." + QuoteIdent(table)
}

// ValidIdentifier accepts the names we are willing to place in generated SQL.
// The regex is deliberately strict: every identifier that reaches a builder
// comes from a URL or a JSON body, so rejecting unusual names is part of the
// injection defense.
func ValidIdentifier(value string) bool {
	if value == "" || len(value) > 63 {
		return false
	}
	for i, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r == '_':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		case r == '$':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// QuoteLiteral renders a value as a SQL literal. Values arrive from JSON, so
// strings are escaped, numbers are validated by encoding/json, and everything
// else is serialized as JSON text (which Postgres can assign to json/jsonb
// columns).
func QuoteLiteral(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "NULL", nil
	case bool:
		if v {
			return "TRUE", nil
		}
		return "FALSE", nil
	case string:
		return quoteString(v), nil
	case json.Number:
		if _, err := v.Float64(); err != nil {
			return "", fmt.Errorf("invalid number")
		}
		return v.String(), nil
	case float64:
		return fmt.Sprintf("%v", v), nil
	case int:
		return fmt.Sprintf("%d", v), nil
	case int64:
		return fmt.Sprintf("%d", v), nil
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return quoteString(string(raw)), nil
	}
}

func quoteString(value string) string {
	// Standard conforming strings treat backslashes literally, so doubling the
	// single quote is enough. NUL bytes cannot be stored in text columns.
	value = strings.ReplaceAll(value, "\x00", "")
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// SchemaSQL returns the metadata query used by the schema visualizer and the
// table editor. It is a single statement and returns one JSON value.
func SchemaSQL() string {
	return `SELECT jsonb_build_object(
  'schemas', COALESCE((
    SELECT jsonb_agg(nspname ORDER BY nspname)
    FROM pg_namespace
    WHERE nspname NOT IN ('pg_catalog','information_schema','pg_toast')
      AND nspname NOT LIKE 'pg_temp%'
      AND nspname NOT LIKE 'pg_toast_temp%'
  ), '[]'::jsonb),
  'tables', COALESCE((
    SELECT jsonb_agg(jsonb_build_object(
      'schema', n.nspname,
      'name', c.relname,
      'kind', CASE c.relkind WHEN 'p' THEN 'partitioned_table' ELSE 'table' END,
      'comment', COALESCE(obj_description(c.oid, 'pg_class'), ''),
      'columns', COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
          'name', a.attname,
          'type', format_type(a.atttypid, a.atttypmod),
          'nullable', NOT a.attnotnull,
          'default', pg_get_expr(ad.adbin, ad.adrelid),
          'identity', a.attidentity <> '',
          'primary', EXISTS (
            SELECT 1 FROM pg_constraint con
            WHERE con.conrelid = c.oid AND con.contype = 'p' AND a.attnum = ANY(con.conkey)
          ),
          'unique', EXISTS (
            SELECT 1 FROM pg_constraint con
            WHERE con.conrelid = c.oid AND con.contype = 'u' AND a.attnum = ANY(con.conkey)
          )
        ) ORDER BY a.attnum)
        FROM pg_attribute a
        LEFT JOIN pg_attrdef ad ON ad.adrelid = a.attrelid AND ad.adnum = a.attnum
        WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
      ), '[]'::jsonb)
    ) ORDER BY n.nspname, c.relname)
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.relkind IN ('r','p')
      AND n.nspname NOT IN ('pg_catalog','information_schema','pg_toast')
      AND n.nspname NOT LIKE 'pg_temp%'
      AND n.nspname NOT LIKE 'pg_toast_temp%'
  ), '[]'::jsonb),
  'relationships', COALESCE((
    SELECT jsonb_agg(jsonb_build_object(
      'name', con.conname,
      'source_schema', sn.nspname,
      'source_table', sc.relname,
      'source_column', sa.attname,
      'target_schema', tn.nspname,
      'target_table', tc.relname,
      'target_column', ta.attname
    ))
    FROM pg_constraint con
    JOIN pg_class sc ON sc.oid = con.conrelid
    JOIN pg_namespace sn ON sn.oid = sc.relnamespace
    JOIN pg_class tc ON tc.oid = con.confrelid
    JOIN pg_namespace tn ON tn.oid = tc.relnamespace
    CROSS JOIN LATERAL unnest(con.conkey, con.confkey) AS k(sa_num, ta_num)
    JOIN pg_attribute sa ON sa.attrelid = con.conrelid AND sa.attnum = k.sa_num
    JOIN pg_attribute ta ON ta.attrelid = con.confrelid AND ta.attnum = k.ta_num
    WHERE con.contype = 'f'
      AND sn.nspname NOT IN ('pg_catalog','information_schema','pg_toast')
      AND tn.nspname NOT IN ('pg_catalog','information_schema','pg_toast')
  ), '[]'::jsonb)
)`
}
