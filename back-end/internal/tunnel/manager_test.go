package tunnel

import (
	"strings"
	"testing"
)

func TestConnectorEnvDoesNotLeakAPISecrets(t *testing.T) {
	t.Setenv("HOME", "/tmp/connector-home")
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("JWT_SECRET", "super-secret-jwt")
	t.Setenv("DATABASE_URL", "postgres://user:pass@db/tinycloud")
	t.Setenv("ENCRYPTION_KEY", "super-secret-key")
	t.Setenv("ADMIN_PASSWORD", "super-secret-password")

	env := connectorEnv("tunnel-token")
	joined := strings.Join(env, "\n")

	for _, expected := range []string{
		"TUNNEL_TOKEN=tunnel-token",
		"HOME=/tmp/connector-home",
		"PATH=/usr/bin:/bin",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("environment is missing %q:\n%s", expected, joined)
		}
	}

	for _, forbidden := range []string{
		"JWT_SECRET=",
		"DATABASE_URL=",
		"ENCRYPTION_KEY=",
		"ADMIN_PASSWORD=",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("environment leaks %q:\n%s", forbidden, joined)
		}
	}
}
