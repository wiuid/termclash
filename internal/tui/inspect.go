package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/textutil"
)

func (a *app) reportRequest() rpc.InspectParams {
	if a.tab == tabLogs {
		return rpc.InspectParams{Kind: "logs"}
	}
	if a.report.Kind == "" {
		return rpc.InspectParams{Kind: "doctor"}
	}
	return a.report
}

func (a *app) showReport(kind, arg string) {
	a.report = rpc.InspectParams{Kind: kind, Arg: arg}
	a.rows = nil
	a.offset = 0
	if a.tab != tabInspect {
		a.switchTab(tabInspect)
	} else {
		a.beginRefresh()
	}
}

func (a *app) reportBody(w, h int) []line {
	if len(a.rows) == 0 {
		return []line{styled(a.tr("暂无数据", "No data yet"), muted)}
	}
	end := max(0, len(a.rows)-max(1, h))
	a.offset = clampInt(a.offset, 0, end)
	start := a.offset
	if a.tab == tabLogs {
		start = end - a.offset
	}
	var lines []line
	for _, s := range a.rows[start:min(start+h, len(a.rows))] {
		st := style{}
		if strings.HasPrefix(s, "OK ") {
			st = good
		}
		if strings.HasPrefix(s, "WARN ") {
			st = bad
		}
		lines = append(lines, styled(textutil.Truncate(textutil.Sanitize(s), w), st))
	}
	return lines
}

func (a *app) reportKey(k keyEvent) {
	step := 1
	if a.tab == tabLogs {
		step = -1
	}
	switch k.kind {
	case keyUp:
		a.offset -= step
	case keyDown:
		a.offset += step
	case keyPgUp:
		a.offset -= step * 10
	case keyPgDn:
		a.offset += step * 10
	case keyEnd:
		a.offset = len(a.rows)
		if step < 0 {
			a.offset = 0
		}
	case keyHome:
		a.offset = 0
		if step < 0 {
			a.offset = len(a.rows)
		}
	case keyRune:
		switch k.r {
		case 'r':
			a.beginRefresh()
		case 'c':
			a.showReport("doctor", "")
		case 'g':
			a.showReport("rules", "")
		case 'd':
			a.queryDNS()
		case 'h':
			a.showReport("history", "day")
		case 'w':
			a.showReport("history", "week")
		case 'm':
			a.showReport("history", "month")
		}
	}
}

func (a *app) queryDNS() {
	a.modal = &modal{kind: "dns", title: "Mihomo DNS · A", fields: []formField{{key: "domain", label: a.tr("域名", "Domain")}}}
}
func (a *app) lookup(domain string) {
	a.modal = nil
	var rows []string
	a.startAction("DNS…", "", 12*time.Second, func(ctx context.Context) error {
		return a.client.Call(ctx, rpc.MethodInspect, rpc.InspectParams{Kind: "dns", Arg: domain}, &rows)
	}, func(b *app) {
		b.modal = &modal{kind: "message", title: "Mihomo DNS", message: strings.Join(rows, "\n")}
	})
}

func (a *app) connectionDetails() {
	if a.connections == nil || a.connIdx < 0 || a.connIdx >= len(a.connections.Connections) {
		return
	}
	c := a.connections.Connections[a.connIdx]
	msg := fmt.Sprintf("%s:%d → %s\n%s · %s\n%s %s\n%s\n↑ %s  ↓ %s", c.SourceIP, c.SourcePort, a.connectionTarget(c), c.Network, c.Process, c.Rule, c.RulePayload, strings.Join(c.Chains, " → "), humanBytes(c.Upload), humanBytes(c.Download))
	a.modal = &modal{kind: "message", title: a.tr("连接详情", "Connection details"), message: msg}
}

// Keep the raw groups intact so clearing a filter restores the full selection.
func (a *app) filterNodes() {
	if a.allNodes == nil {
		a.allNodes = a.proxy
	}
	if a.allNodes == nil {
		return
	}
	group, node := a.selectedProxyNames()
	snap := *a.allNodes
	snap.Groups = append([]model.ProxyGroup(nil), snap.Groups...)
	for i, g := range snap.Groups {
		snap.Groups[i].Nodes = nil
		for _, n := range g.Nodes {
			if a.onlyStars && !a.stars[n.Name] {
				continue
			}
			if strings.Contains(strings.ToLower(n.Name+" "+n.Type), strings.ToLower(a.query)) {
				snap.Groups[i].Nodes = append(snap.Groups[i].Nodes, n)
			}
		}
	}
	a.proxy = &snap
	if a.proxySortLatency {
		a.sortProxyNodesPreservingSelection()
	}
	a.restoreProxySelection(group, node)
}
func (a *app) toggleStar() {
	_, name := a.selectedProxyNames()
	if name == "" {
		return
	}
	if a.stars == nil {
		a.stars = map[string]bool{}
	}
	if a.stars[name] {
		delete(a.stars, name)
	} else {
		a.stars[name] = true
	}
	if a.prefs != nil {
		if err := a.prefs.save(preferences{Schema: 1, Lang: a.lang, Favorites: a.stars}); err != nil {
			a.setNotice(a.tr("收藏保存失败", "Cannot save favorites"), true)
		}
	}
	a.filterNodes()
}
