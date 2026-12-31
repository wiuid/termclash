package tui

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/textutil"
)

// proxyNodeLess orders measured nodes by ascending latency. Unmeasured/failed
// nodes stay after measured ones and sort.SliceStable preserves their original
// relative order.
func proxyNodeLess(a, b model.ProxyNode) bool {
	aMeasured, bMeasured := a.Latency >= 0, b.Latency >= 0
	if aMeasured != bMeasured {
		return aMeasured
	}
	if aMeasured && a.Latency != b.Latency {
		return a.Latency < b.Latency
	}
	return false
}

func (a *app) selectedProxyNames() (groupName, nodeName string) {
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		return "", ""
	}
	gi := clampInt(a.groupIdx, 0, len(a.proxy.Groups)-1)
	g := a.proxy.Groups[gi]
	groupName = g.Name
	if len(g.Nodes) > 0 {
		ni := clampInt(a.nodeIdx, 0, len(g.Nodes)-1)
		nodeName = g.Nodes[ni].Name
	}
	return groupName, nodeName
}

func (a *app) restoreProxySelection(groupName, nodeName string) {
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		return
	}
	gi := -1
	if groupName != "" {
		for i, g := range a.proxy.Groups {
			if g.Name == groupName {
				gi = i
				break
			}
		}
	}
	if gi < 0 {
		gi = clampInt(a.groupIdx, 0, len(a.proxy.Groups)-1)
	}
	a.groupIdx = gi
	nodes := a.proxy.Groups[gi].Nodes
	if len(nodes) == 0 {
		a.nodeIdx, a.nodeOffset = 0, 0
		return
	}
	ni := -1
	if nodeName != "" {
		for i, n := range nodes {
			if n.Name == nodeName {
				ni = i
				break
			}
		}
	}
	if ni < 0 {
		ni = proxyNodeIndexByName(nodes, a.proxy.Groups[gi].Now)
	}
	if ni < 0 {
		ni = clampInt(a.nodeIdx, 0, len(nodes)-1)
	}
	a.nodeIdx = ni
}

func proxyNodeIndexByName(nodes []model.ProxyNode, name string) int {
	if name == "" {
		return -1
	}
	for i, n := range nodes {
		if n.Name == name {
			return i
		}
	}
	return -1
}

// initialProxyNodeIndex starts the cursor on the core's currently selected
// node when it is present, so the cursor does not suggest a different node is
// active when a group is first opened.
func initialProxyNodeIndex(g model.ProxyGroup) int {
	if idx := proxyNodeIndexByName(g.Nodes, g.Now); idx >= 0 {
		return idx
	}
	return 0
}

// sortProxyNodesPreservingSelection sorts every group's nodes by latency while
// keeping the currently selected group/node selected. It is called after each
// render/refresh so new latency results never jump the selection to a
// different proxy.
func (a *app) sortProxyNodesPreservingSelection() {
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		return
	}
	groupName, nodeName := a.selectedProxyNames()
	for gi := range a.proxy.Groups {
		nodes := a.proxy.Groups[gi].Nodes
		sort.SliceStable(nodes, func(i, j int) bool {
			return proxyNodeLess(nodes[i], nodes[j])
		})
		a.proxy.Groups[gi].Nodes = nodes
	}
	a.restoreProxySelection(groupName, nodeName)
}

func uniqueProxyNodeNames(g model.ProxyGroup) []string {
	seen := make(map[string]bool, len(g.Nodes))
	out := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.Name == "" || seen[n.Name] {
			continue
		}
		seen[n.Name] = true
		out = append(out, n.Name)
	}
	return out
}

// proxyTestTargets collects every unique real proxy across all groups. Group
// names that merely appear as nodes of GLOBAL/other selector groups are
// skipped; if a group lists only group entries, its nodes are still used as a
// fallback so a test-all action never becomes a silent no-op.
func proxyTestTargets(groups []model.ProxyGroup) []string {
	seen := make(map[string]bool)
	var targets []string
	for _, g := range groups {
		for _, n := range g.Nodes {
			if n.Name == "" || seen[n.Name] || model.IsProxyGroupType(n.Type) {
				continue
			}
			seen[n.Name] = true
			targets = append(targets, n.Name)
		}
	}
	if len(targets) > 0 {
		return targets
	}
	for _, g := range groups {
		for _, n := range g.Nodes {
			if n.Name != "" && !seen[n.Name] {
				seen[n.Name] = true
				targets = append(targets, n.Name)
			}
		}
	}
	return targets
}

func fullLatencyTimeout(nodeCount int) time.Duration {
	// proxy.test uses a 5s delay-test timeout and at most 8 calls run at once.
	// Leave enough time for several slow waves plus RPC overhead; cap at 6 min.
	timeout := time.Duration((nodeCount+7)/8)*6*time.Second + 20*time.Second
	if timeout < 30*time.Second {
		timeout = 30 * time.Second
	}
	if timeout > 6*time.Minute {
		timeout = 6 * time.Minute
	}
	return timeout
}

func (a *app) applyLatencyResults(results map[string]int, failed map[string]bool) {
	if a.proxy == nil {
		return
	}
	for gi := range a.proxy.Groups {
		g := &a.proxy.Groups[gi]
		for ni := range g.Nodes {
			name := g.Nodes[ni].Name
			if latency, ok := results[name]; ok {
				g.Nodes[ni].Latency = latency
				g.Nodes[ni].Alive = true
				g.Nodes[ni].Status = model.ProxyNodeAlive
			} else if failed[name] {
				g.Nodes[ni].Latency = -1
				g.Nodes[ni].Alive = false
				g.Nodes[ni].Status = model.ProxyNodeFailed
			}
		}
	}
	a.sortProxyNodesPreservingSelection()
}

// testAllNodes tests every unique node of the current group with bounded
// concurrency, then updates latencies, re-sorts by latency and shows a summary.
func (a *app) testAllNodes() {
	if a.busy || a.proxy == nil || len(a.proxy.Groups) == 0 {
		return
	}
	gi := clampInt(a.groupIdx, 0, len(a.proxy.Groups)-1)
	g := a.proxy.Groups[gi]
	groups := a.proxy.Groups
	if a.allNodes != nil {
		groups = a.allNodes.Groups
	}
	names := proxyTestTargets(groups)
	if len(names) == 0 {
		a.setNotice(a.tr("当前没有可测试的节点。", "There are no nodes to test."), false)
		return
	}
	groupName := g.Name
	results := make(map[string]int, len(names))
	failed := make(map[string]bool)
	label := fmt.Sprintf("Testing latency for all %d unique proxy nodes across all groups...", len(names))
	if a.lang == "zh" {
		label = fmt.Sprintf("正在全量测试所有策略组的 %d 个节点...", len(names))
	}
	if a.client == nil {
		a.setNotice(a.tr("守护进程不可用", "Daemon unavailable"), true)
		return
	}
	batch, stop := context.WithCancel(context.Background())
	a.cancelTest = stop
	a.testsTotal = len(names)
	a.testsDone.Store(0)
	a.startAction(label, "", fullLatencyTimeout(len(names)), func(ctx context.Context) error {
		defer stop()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		detach := context.AfterFunc(batch, cancel)
		defer detach()
		const workers = 8
		sem := make(chan struct{}, workers)
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, rawName := range names {
			name := rawName
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer a.testsDone.Add(1)
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					mu.Lock()
					failed[name] = true
					mu.Unlock()
					return
				}
				var res rpc.TestResult
				err := a.client.Call(ctx, rpc.MethodProxyTest, rpc.ProxyTestParams{Group: groupName, Node: name}, &res)
				mu.Lock()
				if err != nil || res.LatencyMS <= 0 {
					failed[name] = true
				} else {
					results[name] = res.LatencyMS
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		if batch.Err() != nil {
			return context.Canceled
		}
		return ctx.Err()
	}, func(app *app) {
		app.applyLatencyResults(results, failed)
		msg := fmt.Sprintf(app.tr("全量测延迟完成：%d 成功，%d 失败；已按延迟升序排列。", "Full latency test: %d succeeded, %d failed; sorted by latency."), len(results), len(failed))
		app.setNotice(msg, len(results) == 0)
	})
}

func proxyNodeStatusLabel(a *app, n model.ProxyNode) string {
	if model.IsProxyGroupType(n.Type) {
		return a.tr("策略组", "group")
	}
	switch n.EffectiveStatus() {
	case model.ProxyNodeAlive:
		return a.tr("可用", "alive")
	case model.ProxyNodeFailed:
		return a.tr("失败或不可用", "failed")
	default:
		return a.tr("未测", "unknown")
	}
}

func (a *app) openSelectedNodeDetail() {
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		return
	}
	gi := clampInt(a.groupIdx, 0, len(a.proxy.Groups)-1)
	g := a.proxy.Groups[gi]
	if len(g.Nodes) == 0 {
		return
	}
	ni := clampInt(a.nodeIdx, 0, len(g.Nodes)-1)
	n := g.Nodes[ni]
	latency := "-"
	if n.Latency >= 0 {
		latency = fmt.Sprintf("%d ms", n.Latency)
	}
	current := a.tr("否", "no")
	if n.Name == g.Now {
		current = a.tr("是", "yes")
	}
	message := fmt.Sprintf(a.tr("策略组：%s（%s）\n节点：%s\n类型：%s\n状态：%s\n延迟：%s\n当前节点：%s",
		"Group: %s (%s)\nNode: %s\nType: %s\nStatus: %s\nLatency: %s\nCurrent: %s"),
		textutil.Sanitize(g.Name), textutil.Sanitize(g.Type),
		textutil.Sanitize(n.Name), textutil.Sanitize(n.Type),
		proxyNodeStatusLabel(a, n), latency, current)
	a.modal = &modal{kind: "detail", title: a.tr("节点详情", "Node details"), message: message}
}
