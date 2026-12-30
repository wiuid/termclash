package tui

import (
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/model"
)

func dashboardControlKinds(a *app) []string {
	var out []string
	for _, c := range a.dashboardControls() {
		if c.kind == "mode" {
			out = append(out, "mode:"+c.mode)
		} else {
			out = append(out, c.kind)
		}
	}
	return out
}

func TestDashboardPowerToggleIsDirectAndUnconfirmed(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabDashboard
	a.render()
	if a.dashFocus != 0 || a.dashboardControls()[0].kind != "power" {
		t.Fatalf("initial dashboard focus should be power: focus=%d controls=%v", a.dashFocus, dashboardControlKinds(a))
	}
	// Cores only talk RPC through startAction. With the nil test client the
	// action reports an error notice but must NOT open any confirmation modal.
	a.handleKey(keyEvent{kind: keyRune, r: ' '})
	if a.modal != nil {
		t.Fatalf("Space on the power control opened a modal: %#v", a.modal)
	}
	if a.notice == nil || !a.notice.isErr {
		t.Fatalf("running power toggle did not attempt the stop RPC: %#v", a.notice)
	}
	// x/r on the dashboard are direct too.
	a.notice = nil
	a.handleKey(keyEvent{kind: keyRune, r: 'x'})
	if a.modal != nil || a.notice == nil || !a.notice.isErr {
		t.Fatalf("x must stop directly without a confirmation: modal=%#v notice=%#v", a.modal, a.notice)
	}
	a.notice = nil
	a.handleKey(keyEvent{kind: keyRune, r: 'r'})
	if a.modal != nil || a.notice == nil || !a.notice.isErr {
		t.Fatalf("r must restart directly without a confirmation: modal=%#v notice=%#v", a.modal, a.notice)
	}
	// Stopped + known last profile: Space starts that profile directly.
	a.status.Active = nil
	a.status.LastProfileID = "p_abc123"
	a.dashboard = nil
	a.dashFocus = 0
	a.notice = nil
	a.handleKey(keyEvent{kind: keyRune, r: ' '})
	if a.modal != nil {
		t.Fatalf("starting the last profile must not open a confirmation/picker: %#v", a.modal)
	}
	if a.notice == nil || !a.notice.isErr {
		t.Fatalf("start toggle did not attempt the start RPC: %#v", a.notice)
	}
	// Stopped with no last profile and multiple profiles: a profile picker is
	// a selection, not a confirmation, and is therefore expected.
	a.status.LastProfileID = ""
	a.notice = nil
	a.handleKey(keyEvent{kind: keyRune, r: ' '})
	if a.modal == nil || a.modal.kind != "picker" {
		t.Fatalf("starting without a known profile should open the profile picker: %#v", a.modal)
	}
}

func TestDashboardKeyboardFocusModesAndSystemProxy(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabDashboard
	a.render()
	want := []string{"power", "mode:rule", "mode:global", "mode:direct", "sysproxy", "connections", "groups"}
	got := dashboardControlKinds(a)
	if len(got) != len(want) {
		t.Fatalf("dashboard controls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dashboard controls = %v, want %v", got, want)
		}
	}
	a.handleKey(keyEvent{kind: keyRight})
	a.handleKey(keyEvent{kind: keyRight})
	if a.dashFocus != 2 || !a.dashControlFocused("mode", "global") {
		t.Fatalf("right arrows did not focus Global: focus=%d", a.dashFocus)
	}
	a.handleKey(keyEvent{kind: keyEnter})
	if a.modal != nil || a.notice == nil || !a.notice.isErr {
		t.Fatalf("Enter on a mode control should run a direct RPC, not open a modal: modal=%#v notice=%#v", a.modal, a.notice)
	}
	// A mouse click on a mode button focuses and activates it directly.
	a.notice = nil
	a.render()
	clickHitbox(t, a, "dash-mode-direct")
	if a.dashFocus != a.dashControlIndex("mode", "direct") {
		t.Fatalf("mode click focus=%d, want %d", a.dashFocus, a.dashControlIndex("mode", "direct"))
	}
	if a.modal != nil || a.notice == nil || !a.notice.isErr {
		t.Fatalf("mode click should attempt direct RPC: modal=%#v notice=%#v", a.modal, a.notice)
	}
	// System proxy toggle also runs directly.
	a.notice = nil
	a.render()
	clickHitbox(t, a, "dash-sysproxy")
	if a.dashFocus != a.dashControlIndex("sysproxy", "") {
		t.Fatalf("sysproxy click did not focus the control: %d", a.dashFocus)
	}
	if a.modal != nil || a.notice == nil || !a.notice.isErr {
		t.Fatalf("sysproxy click should attempt direct RPC: modal=%#v notice=%#v", a.modal, a.notice)
	}
	// Up/Down also cycle focus; Enter on connections/groups opens that page.
	a.dashFocus = a.dashControlIndex("connections", "")
	a.handleKey(keyEvent{kind: keyEnter})
	if a.tab != tabRequests {
		t.Fatalf("Enter on connections control went to tab %d", a.tab)
	}
	a.tab = tabDashboard
	a.dashFocus = a.dashControlIndex("groups", "")
	a.handleKey(keyEvent{kind: keyEnter})
	if a.tab != tabProxies {
		t.Fatalf("Enter on groups control went to tab %d", a.tab)
	}
}

func TestDashboardUnsupportedModeAndSystemProxyStates(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabDashboard
	a.dashboard.Mode = model.ProxyMode{Supported: false, Reason: "sing-box does not expose Clash mode switching"}
	plain := strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "当前核心不支持模式切换") {
		t.Errorf("unsupported mode reason missing:\n%s", plain)
	}
	if strings.Contains(plain, "规则") && strings.Contains(plain, "直连") {
		t.Errorf("unsupported mode still rendered clickable mode labels:\n%s", plain)
	}
	if a.hitboxByID("dash-mode-rule") != nil {
		t.Error("unsupported mode must not register a mode hitbox")
	}
	// Enabled+applied and enabled+pending have distinct, honest labels.
	a.status.SystemProxy = model.SystemProxyStatus{Enabled: true, Applied: true, Path: "/etc/profile.d/termclash-proxy.sh"}
	a.dashboard.SystemProxy = a.status.SystemProxy
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "系统代理") || !strings.Contains(plain, "开") {
		t.Errorf("enabled system proxy label missing:\n%s", plain)
	}
	a.status.SystemProxy.Applied = false
	a.status.SystemProxy.Reason = "no active core"
	a.dashboard.SystemProxy = a.status.SystemProxy
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "开(待生效)") {
		t.Errorf("pending system proxy label missing:\n%s", plain)
	}
}

func TestDashboardRecentAndGroupCardsOpenPages(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabDashboard
	plain := strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "graph.micr") || !strings.Contains(plain, "GLOBAL") || !strings.Contains(plain, "HK 01") {
		t.Errorf("dashboard previews missing real connection/group data:\n%s", plain)
	}
	clickHitbox(t, a, "dash-connections")
	if a.tab != tabRequests {
		t.Fatalf("connections card click went to tab %d, want Requests", a.tab)
	}
	a.tab = tabDashboard
	a.render()
	clickHitbox(t, a, "dash-groups")
	if a.tab != tabProxies {
		t.Fatalf("groups card click went to tab %d, want Proxies", a.tab)
	}
}

func TestDashboardStoppedStateOffersDirectStart(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabDashboard
	a.status.Active = nil
	a.status.LastProfileID = "p_abc123"
	a.dashboard = nil
	a.status.SystemProxy = model.SystemProxyStatus{Enabled: false, Path: "/etc/profile.d/termclash-proxy.sh"}
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"已停止", "home", "启动", "无活动核心", "没有运行中的核心"} {
		if !strings.Contains(plain, want) {
			t.Errorf("stopped dashboard missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "规则") || strings.Contains(plain, "全局") {
		t.Errorf("stopped dashboard should not show active routing modes:\n%s", plain)
	}
	if strings.Contains(plain, "KB/s") || strings.Contains(plain, "MB/s") {
		t.Errorf("stopped dashboard shows speed units without data:\n%s", plain)
	}
}

func TestDashboardNarrowTerminalUsesCompactQuota(t *testing.T) {
	a := sampleApp("zh", 80, 24)
	a.tab = tabDashboard
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"home", "10.1G/150.0G", "剩363天"} {
		if !strings.Contains(plain, want) {
			t.Errorf("80-col dashboard missing compact quota %q:\n%s", want, plain)
		}
	}
}
