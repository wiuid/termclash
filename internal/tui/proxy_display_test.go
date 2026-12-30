package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/textutil"
)

func displayCells(s string, start, width int) string {
	var b strings.Builder
	pos := 0
	for i := 0; i < len(s); {
		size, cells := textutil.NextCluster(s[i:])
		if size == 0 {
			break
		}
		if pos >= start && pos+cells <= start+width {
			b.WriteString(s[i : i+size])
		}
		pos += cells
		i += size
	}
	return b.String()
}

func TestProxyDisplayDistinguishesStatusGroupsAndCurrentNode(t *testing.T) {
	a := sampleApp("zh", 110, 32)
	a.tab = tabProxies
	a.groupIdx = 0
	a.proxy.Groups[0].Now = "US 01"
	a.proxy.Groups[0].Nodes = []model.ProxyNode{
		{Name: "HK 01", Type: "Vmess", Latency: 88, Alive: true, Status: model.ProxyNodeAlive},
		{Name: "US 01", Type: "Trojan", Latency: -1, Status: model.ProxyNodeUnknown},
		{Name: "DEAD 01", Type: "Trojan", Latency: -1, Status: model.ProxyNodeFailed},
		{Name: "Auto", Type: "URLTest", Latency: -1, Status: model.ProxyNodeUnknown},
	}
	a.nodeIdx, a.nodeOffset = 0, 0
	a.restoreProxySelection("", "")
	if a.nodeIdx != 1 {
		t.Fatalf("initial cursor = %d, want current node index 1", a.nodeIdx)
	}
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{">/*/+", "> * o", "US 01", "x", "失败", "G", "3 个节点 - 1 个策略组"} {
		if !strings.Contains(plain, want) {
			t.Errorf("proxy display missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "*o") {
		t.Errorf("current-node marker and status dot must be separated:\n%s", plain)
	}
	if !strings.Contains(plain, "> * o ") {
		t.Errorf("expected header legend and current-node marker:\n%s", plain)
	}
}

func TestProxyNodeRowsKeepColumnsAligned(t *testing.T) {
	a := sampleApp("zh", 110, 32)
	node := model.ProxyNode{Name: "HK 01", Type: "Vmess", Latency: 88, Alive: true, Status: model.ProxyNodeAlive}
	for _, tc := range []struct {
		name       string
		selected   bool
		current    bool
		prefixWant string
	}{
		{name: "selected-current", selected: true, current: true, prefixWant: "> * + "},
		{name: "current-only", current: true, prefixWant: "  * + "},
		{name: "selected-only", selected: true, prefixWant: ">   + "},
		{name: "plain", prefixWant: "    + "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := a.proxyNodeLine(node, tc.selected, tc.current, 100, 40, 10, 9)
			var text strings.Builder
			for _, sp := range row {
				text.WriteString(sp.text)
			}
			got := text.String()
			if !strings.HasPrefix(got, tc.prefixWant) {
				t.Fatalf("row prefix = %q, want %q", got, tc.prefixWant)
			}
			prefixWidth := textutil.Width(got[:strings.Index(got, node.Name)])
			if prefixWidth != 6 {
				t.Fatalf("node column starts at width %d, want 6: %q", prefixWidth, got)
			}
		})
	}
}

func TestProxyRowsAndDetailSanitizeUntrustedNames(t *testing.T) {
	a := sampleApp("zh", 110, 32)
	a.tab = tabProxies
	node := model.ProxyNode{
		Name:    "\x1b[31mHK 01\x1b[0m",
		Type:    "Vmess",
		Latency: -1,
		Status:  model.ProxyNodeUnknown,
	}
	row := a.proxyNodeLine(node, false, false, 100, 40, 10, 9)
	var rowText strings.Builder
	for _, sp := range row {
		rowText.WriteString(sp.text)
	}
	if strings.ContainsAny(rowText.String(), "\x1b\x07") || strings.Contains(rowText.String(), "[31m") {
		t.Fatalf("node row leaked terminal controls: %q", rowText.String())
	}
	if !strings.Contains(rowText.String(), "HK 01") {
		t.Fatalf("node row lost the display name: %q", rowText.String())
	}

	longName := "Hong Kong Premium IPLC 01 - Streaming / AI / Low Latency - Full Node Name"
	a.proxy.Groups[0].Nodes = []model.ProxyNode{{Name: longName, Type: "Trojan", Latency: 120, Alive: true, Status: model.ProxyNodeAlive}}
	a.nodeIdx = 0
	a.handleKey(keyEvent{kind: keyRune, r: 'i'})
	if a.modal == nil || a.modal.kind != "detail" {
		t.Fatalf("i key did not open node detail: %#v", a.modal)
	}
	if !strings.Contains(a.modal.message, longName) || !strings.Contains(a.modal.message, "可用") {
		t.Fatalf("node detail missing full name or status: %q", a.modal.message)
	}
	modalFrame := strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(modalFrame, "节点详情") {
		t.Fatalf("node detail modal did not render:\n%s", modalFrame)
	}
	a.handleKey(keyEvent{kind: keyEsc})
	if a.modal != nil {
		t.Fatalf("Esc did not close node detail: %#v", a.modal)
	}
}

func TestProxyPageKeepsChromeAndOneRowPerNodeWithFlags(t *testing.T) {
	nodes := []model.ProxyNode{
		{Name: "🇦🇱 官网：kitty.fo", Type: "Vless", Latency: -1, Status: model.ProxyNodeUnknown},
		{Name: "🇺🇸United States 01", Type: "Vless", Latency: 88, Alive: true, Status: model.ProxyNodeAlive},
		{Name: "🇸🇬Singapore 01", Type: "Vless", Latency: 145, Alive: true, Status: model.ProxyNodeAlive},
		{Name: "🇭🇰Hong Kong 03", Type: "Vless", Latency: 220, Alive: true, Status: model.ProxyNodeAlive},
		{Name: "🇯🇵Japan 01", Type: "Vless", Latency: 310, Alive: true, Status: model.ProxyNodeAlive},
	}
	for _, size := range [][2]int{{60, 18}, {80, 24}, {120, 36}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			w, h := size[0], size[1]
			a := sampleApp("zh", w, h)
			a.tab = tabProxies
			a.groupIdx = 0
			a.proxy.Groups = []model.ProxyGroup{{
				Name: "节点选择", Type: "Selector", Now: "🇺🇸United States 01",
				Selectable: true, Nodes: append([]model.ProxyNode(nil), nodes...),
			}}
			a.restoreProxySelection("", "")
			lines := plainFrame(a.render())
			if len(lines) != h {
				t.Fatalf("rendered %d rows, want %d", len(lines), h)
			}

			railW := clampInt(w/5+1, 14, 20)
			contentW := w - railW - 1
			prefixW, typeW, latencyW := 6, 10, 9
			if contentW < 56 {
				typeW, latencyW = 8, 8
			}
			nameW := contentW - prefixW - 2 - typeW - 2 - latencyW
			if nameW < 8 {
				nameW = 8
			}
			selectedRow := -1
			seenRows := map[int]bool{}
			for i, n := range a.proxy.Groups[0].Nodes {
				hb := a.hitboxByID(fmt.Sprintf("proxy-node-%d", i))
				if hb == nil {
					t.Fatalf("missing hitbox for node %d (%s)", i, n.Name)
				}
				if hb.y < 0 || hb.y >= h || hb.x != a.frameX || hb.w != contentW || hb.h != 1 {
					t.Fatalf("node %d hitbox is off-screen or not one row: %#v", i, hb)
				}
				if seenRows[hb.y] {
					t.Fatalf("node %d shares row %d with another node", i, hb.y)
				}
				seenRows[hb.y] = true
				row := lines[hb.y]
				if got := textutil.Width(row); got != w {
					t.Fatalf("node row %d width = %d, want %d: %q", hb.y, got, w, row)
				}
				if strings.TrimSpace(row) == "ms" {
					t.Fatalf("node %d latency unit wrapped onto its own row: %q", i, row)
				}
				if got := strings.TrimSpace(displayCells(row, railW+1+prefixW, nameW)); got != textutil.Truncate(n.Name, nameW) {
					t.Errorf("node %d name column = %q, want %q", i, got, textutil.Truncate(n.Name, nameW))
				}
				wantLatency := "-"
				if n.Latency >= 0 {
					wantLatency = fmt.Sprintf("%d ms", n.Latency)
				}
				if got := strings.TrimSpace(displayCells(row, w-latencyW, latencyW)); got != wantLatency {
					t.Errorf("node %d latency column = %q, want %q", i, got, wantLatency)
				}
				if a.proxy.Groups[0].Nodes[i].Name == a.proxy.Groups[0].Now {
					selectedRow = hb.y
				}
			}
			if selectedRow < 0 || !strings.Contains(lines[selectedRow], "> * + ") {
				t.Fatalf("current node row lacks selection/current/status prefix: row=%d %q", selectedRow, lines[selectedRow])
			}
			if !strings.Contains(lines[0], "代理") || !strings.Contains(lines[1], "节点选择") {
				t.Fatalf("fixed top chrome missing:\n%s", strings.Join(lines[:6], "\n"))
			}
			if !strings.Contains(lines[h-2], "?") || !strings.Contains(lines[h-1], "Enter") {
				t.Fatalf("fixed bottom hints missing:\n%s", strings.Join(lines[h-2:], "\n"))
			}

			// Clicking a node row must select exactly the row that was drawn.
			target := a.hitboxByID("proxy-node-2")
			if target == nil {
				t.Fatal("second node hitbox missing")
			}
			a.handleMouse(keyEvent{kind: keyMouse, mouseButton: 0, mouseX: target.x + 2, mouseY: target.y})
			if a.nodeIdx != 2 {
				t.Fatalf("mouse click selected node %d, want 2", a.nodeIdx)
			}
		})
	}
}
