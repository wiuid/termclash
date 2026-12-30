package tui

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/textutil"
)

var ansiSGR = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func plainFrame(frame string) []string {
	return strings.Split(ansiSGR.ReplaceAllString(frame, ""), "\r\n")
}

var tuiNow = time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)

func sampleStatus() *model.Status {
	started := tuiNow.Add(-3 * time.Minute)
	last := tuiNow.Add(-2 * time.Hour)
	return &model.Status{
		Version:      "0.1.0-test",
		StartedAt:    tuiNow.Add(-time.Hour),
		ProfileCount: 3,
		Active: &model.ActiveInfo{
			Core: model.CoreMihomo, ProfileID: "p_abc123", ProfileName: "home",
			PID: 4242, APIAddr: "127.0.0.1:19090", Version: "v1.19.35", StartedAt: started,
		},
		LastExit: &model.LastExit{Core: model.CoreMihomo, ProfileID: "p_old", At: last, Reason: "simulated crash (old fixture)", Abnormal: true},
		Cores: []model.CoreInfo{
			{Core: model.CoreMihomo, Installed: true, Versions: []string{"v1.19.35", "v1.19.30"}, ActiveVersion: "v1.19.35"},
			{Core: model.CoreSingBox, Installed: true, Versions: []string{"v1.14.10"}},
		},
		SupportedCores: []model.CoreType{model.CoreMihomo, model.CoreSingBox},
		LastProfileID:  "p_abc123",
		SystemProxy:    model.SystemProxyStatus{Enabled: false, Applied: false, Path: "/etc/profile.d/termclash-proxy.sh"},
	}
}

func sampleProfiles() []model.Profile {
	lastUpdated := tuiNow.Add(-20 * time.Minute)
	next := tuiNow.Add(23 * time.Hour)
	created := tuiNow.Add(-48 * time.Hour)
	return []model.Profile{
		{
			ID: "p_abc123", Name: "home", SourceType: model.SourceURL, SourceURL: "https://sub.example.test/link?token=TOPSECRET",
			CoreType: model.CoreMihomo, CreatedAt: created, UpdatedAt: tuiNow.Add(-20 * time.Minute), LastUpdatedAt: &lastUpdated,
			LastUpdateStatus: "ok", AutoUpdate: true, UpdateIntervalMinutes: 1440, NextUpdateAt: &next,
			SubscriptionUpload: 1 * 1024 * 1024 * 1024, SubscriptionDownload: 9300 * 1024 * 1024,
			SubscriptionTotal: 150 * 1024 * 1024 * 1024, SubscriptionExpire: tuiNow.Add(363 * 24 * time.Hour).Unix(),
		},
		{
			ID: "p_def456", Name: "work", SourceType: model.SourceFile, CoreType: model.CoreSingBox,
			CreatedAt: created.Add(time.Minute), UpdatedAt: created.Add(10 * time.Minute), LastUpdateStatus: "local",
		},
		{
			ID: "p_ghi789", Name: "backup", SourceType: model.SourceURL, SourceURL: "https://backup.example.test/sub?token=ANOTHER",
			CoreType: model.CoreMihomo, CreatedAt: created.Add(2 * time.Minute), UpdatedAt: tuiNow.Add(-time.Hour),
			LastUpdatedAt: &lastUpdated, LastUpdateStatus: "failed", LastUpdateError: "subscription server returned HTTP 502",
			AutoUpdate: true, UpdateIntervalMinutes: 360, NextUpdateAt: &next,
		},
	}
}

func sampleProxy() *model.ProxySnapshot {
	return &model.ProxySnapshot{
		Available: true,
		Groups: []model.ProxyGroup{
			{
				Name: "Proxies", Type: "Selector", Now: "HK 01", Selectable: true,
				Nodes: []model.ProxyNode{
					{Name: "HK 01", Type: "Vmess", Latency: 88, Alive: true},
					{Name: "US 01", Type: "Trojan", Latency: -1},
					{Name: "JP Osaka Premium Long Name", Type: "Shadowsocks", Latency: 421, Alive: true},
				},
			},
			{
				Name: "Auto", Type: "URLTest", Now: "HK 01", Selectable: false,
				Nodes: []model.ProxyNode{{Name: "HK 01", Type: "Vmess", Latency: 88, Alive: true}},
			},
			{
				Name: "GLOBAL", Type: "Selector", Now: "Proxies", Selectable: true,
				Nodes: []model.ProxyNode{
					{Name: "Proxies", Type: "Selector", Latency: -1},
					{Name: "Auto", Type: "URLTest", Latency: -1},
				},
			},
		},
	}
}

func sampleConnections() *model.ConnectionSnapshot {
	return &model.ConnectionSnapshot{
		UploadTotal:   15*1024*1024 + 600*1024,
		DownloadTotal: 156*1024*1024 + 400*1024,
		Connections: []model.Connection{
			{
				ID: "conn-1", Network: "tcp", Type: "https", Host: "graph.microsoft.com",
				DestinationIP: "20.42.65.91", DestinationPort: 443, SourceIP: "192.168.1.10", SourcePort: 51000,
				Upload: 512 * 1024, Download: 2 * 1024 * 1024, Start: tuiNow.Add(-12 * time.Second),
				Chains: []string{"JP 东京 01", "GLOBAL"}, Rule: "DomainSuffix", RulePayload: "microsoft.com",
			},
			{
				ID: "conn-2", Network: "tcp", Type: "http", Host: "api.example.test",
				DestinationIP: "203.0.113.10", DestinationPort: 443, Upload: 1000, Download: 8192,
				Start: tuiNow.Add(-2 * time.Minute), Chains: []string{"DIRECT"}, Rule: "DOMAIN", RulePayload: "api.example.test",
			},
			{
				ID: "conn-3", Network: "udp", Host: "dns.example.test", DestinationIP: "203.0.113.53", DestinationPort: 53,
				Upload: 200, Download: 400, Start: tuiNow.Add(-41 * time.Second), Chains: []string{"US 01", "GLOBAL"},
				Rule: "MATCH",
			},
		},
	}
}

func sampleBackups() []model.Backup {
	return []model.Backup{
		{ID: "20261220T050000Z-aaaa.yaml", CreatedAt: tuiNow.Add(-2 * time.Hour), Size: 4096},
		{ID: "20261219T120000Z-bbbb.yaml", CreatedAt: tuiNow.Add(-24 * time.Hour), Size: 3800},
	}
}

func sampleDashboard() *model.DashboardSnapshot {
	samples := make([]model.TrafficSample, 0, 14)
	for i := 0; i < 14; i++ {
		up, down := int64(0), int64(0)
		if i > 6 {
			up = int64((i - 6) * 1536)
			down = int64((i - 5) * 850)
		}
		samples = append(samples, model.TrafficSample{Time: tuiNow.Add(-time.Duration(13-i) * time.Second), Up: up, Down: down})
	}
	return &model.DashboardSnapshot{
		Traffic: model.TrafficMonitor{
			Up: 0, Down: 0,
			UpPeak: 9 * 1024, DownPeak: 5 * 1024,
			UpTotal: 15*1024*1024 + 600*1024, DownTotal: 156*1024*1024 + 400*1024,
			Samples: samples,
		},
		Connections: *sampleConnections(),
		Mode:        model.ProxyMode{Supported: true, Mode: "rule", Modes: model.ProxyModes},
		SystemProxy: sampleStatus().SystemProxy,
	}
}

func sampleApp(lang string, w, h int) *app {
	t := &terminal{width: w, height: h}
	a := newApp(nil, t, lang)
	a.width, a.height = w, h
	a.now = func() time.Time { return tuiNow }
	a.status = sampleStatus()
	a.profiles = sampleProfiles()
	a.proxy = sampleProxy()
	a.connections = sampleConnections()
	a.dashboard = sampleDashboard()
	a.backups = sampleBackups()
	a.backupsFor = "p_abc123"
	return a
}

func TestAllTabsRenderExactlyWithinTerminalBounds(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		for _, size := range [][2]int{{80, 24}, {60, 18}, {100, 30}, {120, 36}} {
			w, h := size[0], size[1]
			a := sampleApp(lang, w, h)
			for tab := 0; tab < tabCount; tab++ {
				a.tab = tab
				a.proxy = sampleProxy()
				frame := a.render()
				lines := plainFrame(frame)
				if len(lines) != h {
					t.Errorf("%s %dx%d tab %d: rendered %d lines, want %d", lang, w, h, tab, len(lines), h)
				}
				for i, line := range lines {
					if got := textutil.Width(line); got != w {
						t.Errorf("%s %dx%d tab %d line %d: display width %d, want %d: %q", lang, w, h, tab, i, got, w, line)
					}
				}
				if strings.Contains(frame, "\x1b[2J") {
					t.Errorf("frame should not clear the whole screen every draw")
				}
			}
		}
	}
}

func TestFramesUseAbsoluteRowsWithoutWholeScreenClear(t *testing.T) {
	a := sampleApp("zh", 80, 24)
	a.tab = tabProxies
	frame := a.render()
	for row := 1; row <= 24; row++ {
		want := fmt.Sprintf("\x1b[%d;1H\x1b[2K", row)
		if !strings.Contains(frame, want) {
			t.Fatalf("frame is missing row positioning sequence %q", want)
		}
	}
	if strings.Contains(frame, "\x1b[2J") {
		t.Fatal("frame must not clear the whole screen and reset scroll state")
	}
	if got := strings.Count(frame, "\r\n"); got != 23 {
		t.Fatalf("frame contains %d newlines, want 23", got)
	}
}

func TestDashboardIsFlClashInspiredBentoButOnlyRealData(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabDashboard
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"总览", "TermClash", "控制中心", "运行中", "home", "mihomo", "已用", "规则", "全局", "直连", "系统代理", "下载", "上传", "峰", "累", "最近连接", "策略组", "graph.micr", "0 B/s", "9.0K/s", "5.0K/s", "15.6M", "156.4M"} {
		if !strings.Contains(plain, want) {
			t.Errorf("zh dashboard missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "TOPSECRET") || strings.Contains(plain, "ANOTHER") {
		t.Error("dashboard leaked subscription tokens")
	}
	en := sampleApp("en", 90, 28)
	en.tab = tabDashboard
	enPlain := strings.Join(plainFrame(en.render()), "\n")
	for _, want := range []string{"Overview", "Control center", "Running", "Profile", "used", "Rule", "Global", "Direct", "System proxy", "Upload", "Download", "peak", "total", "Recent connections", "Groups", "0 B/s", "9.0K/s", "5.0K/s"} {
		if !strings.Contains(enPlain, want) {
			t.Errorf("en dashboard missing %q:\n%s", want, enPlain)
		}
	}
}

func TestProfilesRenderStatusAndRedactSourceURL(t *testing.T) {
	a := sampleApp("zh", 90, 26)
	a.tab = tabProfiles
	a.profileIdx = 0
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"配置", "home", "已同步", "r 1440m", "sub.example.test"} {
		if !strings.Contains(plain, want) {
			t.Errorf("profiles page missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "TOPSECRET") || strings.Contains(plain, "ANOTHER") {
		t.Error("profiles page leaked a subscription token")
	}
	a.profileIdx = 2
	plain = strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"backup", "更新失败", "HTTP 502"} {
		if !strings.Contains(plain, want) {
			t.Errorf("failed profile details missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "TOPSECRET") {
		t.Error("failed profile card leaked the URL token")
	}
}

func TestProxiesRespectCoreCapabilitiesAndLatencyChips(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabProxies
	a.groupIdx = 0
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"代理", "Proxies", "Selector", "当前节点", "HK 01", "88 ms", "可手动切换"} {
		if !strings.Contains(plain, want) {
			t.Errorf("selector group page missing %q:\n%s", want, plain)
		}
	}
	// The second real group is a URLTest; the TUI must not claim it can be
	// switched manually.
	a.groupIdx = 1
	a.nodeIdx = 0
	plain = strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"Auto", "URLTest", "由核心自动选择", "不能手动切换"} {
		if !strings.Contains(plain, want) {
			t.Errorf("automatic group page missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "可手动切换") {
		t.Errorf("automatic URLTest group is presented as manually selectable:\n%s", plain)
	}
	a.lang = "en"
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "selected automatically by the core") {
		t.Errorf("English automatic-group explanation missing:\n%s", plain)
	}
}

func TestProxiesUnavailableWithoutActiveCore(t *testing.T) {
	a := sampleApp("zh", 80, 24)
	a.status.Active = nil
	a.proxy = nil
	a.tab = tabProxies
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"代理不可用", "没有运行中的核心", "选择配置并启动"} {
		if !strings.Contains(plain, want) {
			t.Errorf("no-active state missing %q:\n%s", want, plain)
		}
	}
}

func TestCoresPageShowsSingleCoreAndInstalledVersions(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabCores
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"内核", "内核运行状态", "mihomo", "sing-box", "v1.19.35", "v1.14.10", "单核心约束", "x 停止"} {
		if !strings.Contains(plain, want) {
			t.Errorf("cores page missing %q:\n%s", want, plain)
		}
	}
}

func TestFormTypingToggleAndHelpModals(t *testing.T) {
	a := sampleApp("zh", 90, 26)
	a.tab = tabProfiles
	a.handleKey(keyEvent{kind: keyRune, r: 'a'})
	if a.modal == nil || a.modal.kind != "add_url" {
		t.Fatalf("pressing a did not open add-url form: %#v", a.modal)
	}
	for _, r := range "home" {
		a.handleKey(keyEvent{kind: keyRune, r: r})
	}
	a.handleKey(keyEvent{kind: keyTab})
	for _, r := range "https://sub.example.test/link" {
		a.handleKey(keyEvent{kind: keyRune, r: r})
	}
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"添加订阅", "home", "https://sub.example.test/link", "mihomo", "Tab 下一项"} {
		if !strings.Contains(plain, want) {
			t.Errorf("add-url modal missing %q:\n%s", want, plain)
		}
	}
	a.handleKey(keyEvent{kind: keyTab})
	if a.modal.focus != 2 || a.modal.fields[2].value != "mihomo" {
		t.Fatalf("focus did not reach core toggle: %#v", a.modal)
	}
	a.handleKey(keyEvent{kind: keyRune, r: ' '})
	if a.modal.fields[2].value != "sing-box" {
		t.Fatalf("space did not toggle core: %#v", a.modal.fields[2])
	}
	a.handleKey(keyEvent{kind: keyEsc})
	if a.modal != nil {
		t.Fatal("Esc did not close the form")
	}
	a.handleKey(keyEvent{kind: keyRune, r: '?'})
	if a.modal == nil || a.modal.kind != "help" {
		t.Fatal("? did not open help")
	}
	plain = strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"帮助", "FlClash", "仅显示真实能力", "profile edit"} {
		if !strings.Contains(plain, want) {
			t.Errorf("help modal missing %q:\n%s", want, plain)
		}
	}
	a.handleKey(keyEvent{kind: keyRune, r: 'x'})
	if a.modal != nil {
		t.Fatal("any key should close help")
	}
}

func TestPickerConfirmAndLanguageToggle(t *testing.T) {
	a := sampleApp("en", 90, 26)
	a.openCorePicker(model.CoreMihomo)
	if a.modal == nil || a.modal.kind != "picker" || len(a.modal.items) != 2 {
		t.Fatalf("unexpected picker: %#v", a.modal)
	}
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"Choose a mihomo profile", "home", "backup", "Enter confirm"} {
		if !strings.Contains(plain, want) {
			t.Errorf("picker modal missing %q:\n%s", want, plain)
		}
	}
	before := a.modal.selected
	a.handleKey(keyEvent{kind: keyDown})
	if a.modal.selected != before+1 {
		t.Fatalf("picker selection did not move")
	}
	a.handleKey(keyEvent{kind: keyEsc})
	if a.modal != nil {
		t.Fatal("Esc did not close picker")
	}
	a.openConfirm("stop")
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "Stop core") || !strings.Contains(plain, "Enter / y confirm") {
		t.Errorf("confirm modal content missing:\n%s", plain)
	}
	a.handleKey(keyEvent{kind: keyRune, r: 'n'})
	if a.modal != nil {
		t.Fatal("n did not cancel confirmation")
	}
	a.handleKey(keyEvent{kind: keyRune, r: 'l'})
	if a.lang != "zh" {
		t.Fatalf("language toggle did not switch to zh: %s", a.lang)
	}
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "总览") {
		t.Errorf("rail/header did not switch language:\n%s", plain)
	}
}

func TestConnectionErrorAndTooSmallStates(t *testing.T) {
	a := sampleApp("en", 80, 24)
	a.loadErr = "termclashd is not reachable at /run/termclash.sock"
	a.tab = tabDashboard
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"Cannot reach termclashd", "daemon offline", "systemctl start termclashd", "retries every 2 seconds"} {
		if !strings.Contains(plain, want) {
			t.Errorf("connection error page missing %q:\n%s", want, plain)
		}
	}
	a.width, a.height = 40, 10
	frame := a.render()
	lines := plainFrame(frame)
	if len(lines) != 10 {
		t.Fatalf("too-small frame has %d lines, want 10", len(lines))
	}
	for i, line := range lines {
		if got := textutil.Width(line); got != 40 {
			t.Errorf("too-small line %d width=%d: %q", i, got, line)
		}
	}
	if !strings.Contains(strings.Join(lines, "\n"), "Terminal too small") || !strings.Contains(strings.Join(lines, "\n"), "Need at least") {
		t.Errorf("too-small message missing:\n%s", strings.Join(lines, "\n"))
	}
}

func TestPreviewForManualReview(t *testing.T) {
	if os.Getenv("TERMCLASH_PREVIEW") == "" {
		t.Skip("set TERMCLASH_PREVIEW=zh|en to print a plain-text preview")
	}
	lang := os.Getenv("TERMCLASH_PREVIEW")
	if lang != "en" {
		lang = "zh"
	}
	a := sampleApp(lang, 90, 28)
	for tab := 0; tab < tabCount; tab++ {
		a.tab = tab
		a.proxy = sampleProxy()
		t.Logf("\n%s", strings.Join(plainFrame(a.render()), "\n"))
	}
}
