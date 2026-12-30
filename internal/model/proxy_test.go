package model

import "testing"

func TestProxyNodeEffectiveStatusAndCounts(t *testing.T) {
	if got := (ProxyNode{Alive: true}).EffectiveStatus(); got != ProxyNodeAlive {
		t.Fatalf("legacy alive node status = %q", got)
	}
	if got := (ProxyNode{Status: ProxyNodeFailed}).EffectiveStatus(); got != ProxyNodeFailed {
		t.Fatalf("explicit failed node status = %q", got)
	}
	if got := (ProxyNode{}).EffectiveStatus(); got != ProxyNodeUnknown {
		t.Fatalf("default node status = %q", got)
	}
	nodes := []ProxyNode{
		{Name: "HK", Type: "Vmess"},
		{Name: "Auto", Type: "URLTest"},
		{Name: "Backup", Type: "fallback"},
	}
	nodeCount, groupCount := CountProxyNodes(nodes)
	if nodeCount != 1 || groupCount != 2 {
		t.Fatalf("CountProxyNodes = %d nodes, %d groups; want 1, 2", nodeCount, groupCount)
	}
}
