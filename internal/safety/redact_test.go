package safety

import (
	"strings"
	"testing"
)

func TestRedactTextStripsTerminalControls(t *testing.T) {
	got := RedactText("\x1b[31mpassword=secret\x1b[0m")
	if !strings.Contains(got, "password=[REDACTED]") {
		t.Fatalf("secret was not redacted: %q", got)
	}
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("terminal control leaked through RedactText: %q", got)
	}

	obfuscated := RedactText("pass\x1b[31mword=secret")
	if !strings.Contains(obfuscated, "password=[REDACTED]") || strings.Contains(obfuscated, "secret") {
		t.Fatalf("control characters bypassed redaction: %q", obfuscated)
	}
}
