package adapter

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSingBoxProxyGroupOrderUsesRuntimeOutboundsOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.json")
	content := `{"outbounds":[
		{"type":"direct","tag":"DIRECT"},
		{"type":"selector","tag":"Proxy"},
		{"type":"urltest","tag":"Auto"},
		{"type":"shadowsocks","tag":"HK 01"},
		{"type":"fallback","tag":"Backup"},
		{"type":"direct","tag":"DIRECT-2"}
	]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewSingBox().ProxyGroupOrder(path)
	if err != nil {
		t.Fatalf("ProxyGroupOrder: %v", err)
	}
	want := []string{"Proxy", "Auto", "Backup"}
	if len(got) != len(want) {
		t.Fatalf("ProxyGroupOrder = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("group %d = %q, want %q (all: %#v)", i, got[i], want[i], got)
		}
	}
}

func TestSingBoxProxyGroupOrderRejectsMissingOrInvalidRuntime(t *testing.T) {
	sb := NewSingBox()
	if _, err := sb.ProxyGroupOrder(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing runtime config should fail")
	}
	path := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(path, []byte(`{"outbounds":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.ProxyGroupOrder(path); err == nil {
		t.Fatal("invalid runtime JSON should fail")
	}
}
