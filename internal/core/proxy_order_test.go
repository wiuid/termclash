package core

import (
	"testing"

	"github.com/termclash/termclash/internal/model"
)

func TestReorderProxyGroupsUsesSubscriptionOrderAndPutsGlobalLast(t *testing.T) {
	groups := []model.ProxyGroup{
		{Name: "GLOBAL", Type: "Selector", Selectable: true},
		{Name: "YouTube", Type: "Selector", Selectable: true},
		{Name: "Proxies", Type: "Selector", Selectable: true},
		{Name: "Auto", Type: "URLTest"},
		{Name: "Extra", Type: "Fallback"},
	}
	got := reorderProxyGroups(groups, []string{"Proxies", "YouTube", "MissingInResponse"})
	want := []string{"Proxies", "YouTube", "Auto", "Extra", "GLOBAL"}
	if len(got) != len(want) {
		t.Fatalf("reorderProxyGroups returned %d groups, want %d: %#v", len(got), len(want), got)
	}
	for i, name := range want {
		if got[i].Name != name {
			t.Fatalf("group %d = %q, want %q (all: %#v)", i, got[i].Name, name, got)
		}
	}
	// Nil/unknown order still moves GLOBAL last without dropping groups.
	got = reorderProxyGroups(groups, nil)
	if got[len(got)-1].Name != "GLOBAL" || len(got) != len(groups) {
		t.Fatalf("nil order should only move GLOBAL last: %#v", got)
	}
	if reorderProxyGroups(nil, []string{"Proxies"}) != nil {
		t.Fatal("nil groups should remain nil")
	}
}
