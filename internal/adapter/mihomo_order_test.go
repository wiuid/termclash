package adapter

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMihomoProxyGroupOrderUsesConfigOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runtime.yaml")
	content := "mixed-port: 7890\nexternal-controller: 127.0.0.1:19090\nproxy-groups:\n  - name: Proxies\n    type: select\n  - name: YouTube\n    type: select\n  - name: GLOBAL\n    type: select\nproxies: []\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewMihomo().ProxyGroupOrder(path)
	if err != nil {
		t.Fatalf("ProxyGroupOrder: %v", err)
	}
	want := []string{"Proxies", "YouTube", "GLOBAL"}
	if len(got) != len(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
	if _, err := NewMihomo().ProxyGroupOrder(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("missing runtime file should error")
	}
}
