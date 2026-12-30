package core

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestInspectionBoundaries(t *testing.T) {
	env := newCoreEnv(t)
	for _, q := range []string{"", "x&y", "a..b", "a/b", "-bad", "a:80"} {
		if validDomain(q) {
			t.Fatalf("accepted %q", q)
		}
	}
	if !validDomain("example.com.") {
		t.Fatal("invalid FQDN")
	}
	if _, err := env.m.Inspect(context.Background(), "other", ""); err == nil {
		t.Fatal("unexpected inspection")
	}
	if err := os.WriteFile(env.m.p.CoreLog, []byte("ok\nhttps://example.org/private\ntoken=value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lines, err := env.m.logLines()
	if err != nil || len(lines) != 3 || strings.Contains(strings.Join(lines, ""), "private") || strings.Contains(lines[2], "value") {
		t.Fatal("log redaction failed")
	}
}
func TestTrafficRollup(t *testing.T) {
	var l ledger
	d := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l.add(d, d, totals{20, 10})
	l.add(d, d, totals{20, 10})
	l.add(d, d, totals{25, 12})
	l.add(d, d.Add(time.Hour), totals{4, 1})
	if l.Days["2026-01-01"] != (totals{29, 13}) {
		t.Fatal(l)
	}
}
