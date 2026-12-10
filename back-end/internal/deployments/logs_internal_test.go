package deployments

import (
	"strings"
	"testing"
)

func TestCleanLogMessage(t *testing.T) {
	if got := cleanLogMessage("line\r\n"); got != "line" {
		t.Fatalf("cleanLogMessage = %q, want %q", got, "line")
	}
	if got := cleanLogMessage(" \t\r\n"); got != "" {
		t.Fatalf("blank message = %q, want empty", got)
	}
	long := strings.Repeat("x", maxLogMessage+100)
	if got := cleanLogMessage(long); len(got) != maxLogMessage {
		t.Fatalf("long message length = %d, want %d", len(got), maxLogMessage)
	}
}
