package cli

import (
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/model"
)

func TestRenderTableSanitizesTerminalControls(t *testing.T) {
	out := renderTable([]string{"NODE"}, [][]string{{"\x1b[31mHK 01\x1b[0m"}})
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Fatalf("renderTable leaked a terminal control sequence: %q", out)
	}
	if !strings.Contains(out, "HK 01") {
		t.Fatalf("renderTable lost display text: %q", out)
	}
}

func TestSelectProxyOutputGroups(t *testing.T) {
	groups := []model.ProxyGroup{
		{Name: "Proxies", Nodes: []model.ProxyNode{{Name: "HK 01"}}},
		{Name: "Auto", Nodes: []model.ProxyNode{{Name: "HK 01"}}},
		{Name: "GLOBAL", Nodes: []model.ProxyNode{{Name: "DIRECT"}}},
	}
	selected, found := selectProxyOutputGroups(groups, "", false)
	if !found || len(selected) != 1 || selected[0].Name != "Proxies" {
		t.Fatalf("default selection = %#v, found=%v; want first group only", selected, found)
	}
	selected, found = selectProxyOutputGroups(groups, "", true)
	if !found || len(selected) != len(groups) {
		t.Fatalf("--all selection = %#v, found=%v; want every group", selected, found)
	}
	selected, found = selectProxyOutputGroups(groups, "Auto", false)
	if !found || len(selected) != 1 || selected[0].Name != "Auto" {
		t.Fatalf("--group selection = %#v, found=%v; want Auto", selected, found)
	}
	if _, found = selectProxyOutputGroups(groups, "missing", false); found {
		t.Fatal("missing group unexpectedly found")
	}
}
