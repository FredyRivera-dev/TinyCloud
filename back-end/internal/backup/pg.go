package backup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

const (
	stderrLimit = 64 << 10
	pgAppName   = "tinycloud-backup"
)

// pgEnvironment turns DATABASE_URL into libpq PG* variables so the password
// never appears in the process argument list.
func pgEnvironment(databaseURL string) ([]string, error) {
	u, err := url.Parse(strings.TrimSpace(databaseURL))
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, fmt.Errorf("DATABASE_URL must use postgres:// or postgresql://")
	}
	overrides := map[string]string{}
	set := func(key, value string) {
		if value != "" {
			overrides[key] = value
		}
	}
	set("PGHOST", u.Hostname())
	set("PGPORT", u.Port())
	if u.User != nil {
		set("PGUSER", u.User.Username())
		if password, ok := u.User.Password(); ok {
			set("PGPASSWORD", password)
		}
	}
	if database := strings.TrimPrefix(u.Path, "/"); database != "" {
		if unescaped, err := url.PathUnescape(database); err == nil {
			database = unescaped
		}
		set("PGDATABASE", database)
	}
	query := u.Query()
	queryMap := map[string]string{
		"sslmode":          "PGSSLMODE",
		"sslrootcert":      "PGSSLROOTCERT",
		"sslcert":          "PGSSLCERT",
		"sslkey":           "PGSSLKEY",
		"connect_timeout":  "PGCONNECT_TIMEOUT",
		"application_name": "PGAPPNAME",
	}
	for queryKey, pgKey := range queryMap {
		if value := query.Get(queryKey); value != "" {
			set(pgKey, value)
		}
	}
	if overrides["PGAPPNAME"] == "" {
		overrides["PGAPPNAME"] = pgAppName
	}

	controlled := make(map[string]struct{}, len(overrides)+1)
	for key := range overrides {
		controlled[key] = struct{}{}
	}
	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if _, replace := controlled[key]; replace {
			continue
		}
		env = append(env, entry)
	}
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}
	return env, nil
}

type limitedBuffer struct {
	buf bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := stderrLimit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return strings.TrimSpace(b.buf.String())
}

func runCommand(ctx context.Context, name string, args []string, env []string, stdout io.Writer) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Stdout = stdout
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := stderr.String()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("%w: %s", ctxErr, message)
		}
		if message == "" {
			return fmt.Errorf("%s: %w", name, err)
		}
		return fmt.Errorf("%s: %w: %s", name, err, message)
	}
	return nil
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, prefix); ok {
			return value
		}
	}
	return ""
}

// binaryAvailable reports whether a command can be resolved in PATH.
func binaryAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
