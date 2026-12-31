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

type dashControl struct {
	kind string
	mode string
}

type dashPendingHit struct {
	id   string
	row  int
	relX int
	w    int
	fn   func(*app)
}

type dashInlineItem struct {
	text  string
	style style
	id    string
	fn    func(*app)
}

func (a *app) dashboardControls() []dashControl {
	items := []dashControl{{kind: "power"}}
	if a.dashboard != nil && a.dashboard.Mode.Supported {
		for _, mode := range a.dashboard.Mode.Modes {
			items = append(items, dashControl{kind: "mode", mode: mode})
		}
	}
	items = append(items,
		dashControl{kind: "sysproxy"},
		dashControl{kind: "connections"},
		dashControl{kind: "groups"},
	)
	return items
}

func (a *app) dashControlIndex(kind, mode string) int {
	for i, c := range a.dashboardControls() {
		if c.kind == kind && (kind != "mode" || c.mode == mode) {
			return i
		}
	}
	return 0
}

func (a *app) dashControlFocused(kind, mode string) bool {
	controls := a.dashboardControls()
	if a.dashFocus < 0 || a.dashFocus >= len(controls) {
		return false
	}
	c := controls[a.dashFocus]
	return c.kind == kind && (kind != "mode" || c.mode == mode)
}

func (a *app) lastProfile() *model.Profile {
	if a.status == nil {
		return nil
	}
	id := a.status.LastProfileID
	if id == "" && a.status.Active != nil {
		id = a.status.Active.ProfileID
	}
	for i := range a.profiles {
		if a.profiles[i].ID == id {
			p := a.profiles[i]
			return &p
		}
	}
	return nil
}

func (a *app) activeProfile() *model.Profile {
	if a.status == nil || a.status.Active == nil {
		return nil
	}
	for i := range a.profiles {
		if a.profiles[i].ID == a.status.Active.ProfileID {
			p := a.profiles[i]
			return &p
		}
	}
	return nil
}

func compactBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1fK", float64(n)/1024)
	}
	if n < 1024*1024*1024 {
		return fmt.Sprintf("%.1fM", float64(n)/(1024*1024))
	}
	return fmt.Sprintf("%.1fG", float64(n)/(1024*1024*1024))
}

func compactRate(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B/s", n)
	}
	return compactBytes(n) + "/s"
}

func sparklineFor(samples []model.TrafficSample, up bool, width int) string {
	if width < 2 || len(samples) == 0 {
		return ""
	}
	if len(samples) > width {
		samples = samples[len(samples)-width:]
	}
	levels := []rune(" .:-=+*#")
	max := int64(1)
	for _, s := range samples {
		v := s.Down
		if up {
			v = s.Up
		}
		if v > max {
			max = v
		}
	}
	var b strings.Builder
	for _, s := range samples {
		v := s.Down
		if up {
			v = s.Up
		}
		idx := int(v * 7 / max)
		if idx < 0 {
			idx = 0
		}
		if idx > 7 {
			idx = 7
		}
		b.WriteRune(levels[idx])
	}
	return b.String()
}

func (a *app) quotaText(p *model.Profile) string {
	if p == nil || p.SubscriptionTotal <= 0 {
		return ""
	}
	used := p.SubscriptionUpload + p.SubscriptionDownload
	pct := float64(used) * 100 / float64(p.SubscriptionTotal)
	if pct > 100 {
		pct = 100
	}
	s := fmt.Sprintf(a.tr("已用 %.1f%% - %s/%s", "used %.1f%% - %s/%s"), pct, compactBytes(used), compactBytes(p.SubscriptionTotal))
	if p.SubscriptionExpire > 0 {
		days := (p.SubscriptionExpire - a.now().Unix()) / 86400
		if days < 0 {
			s += a.tr(" - 已过期", " - expired")
		} else {
			s += fmt.Sprintf(a.tr(" - 剩 %d天", " - %dd left"), days)
		}
	}
	return s
}

func (a *app) shortQuotaText(p *model.Profile) string {
	if p == nil || p.SubscriptionTotal <= 0 {
		return ""
	}
	used := p.SubscriptionUpload + p.SubscriptionDownload
	s := compactBytes(used) + "/" + compactBytes(p.SubscriptionTotal)
	if p.SubscriptionExpire > 0 {
		days := (p.SubscriptionExpire - a.now().Unix()) / 86400
		if days < 0 {
			s += a.tr(" - 已过期", " - expired")
		} else {
			s += fmt.Sprintf(a.tr(" - 剩%d天", " - %dd left"), days)
		}
	}
	return s
}

func (a *app) currentSystemProxy() model.SystemProxyStatus {
	if a.status != nil {
		return a.status.SystemProxy
	}
	if a.dashboard != nil {
		return a.dashboard.SystemProxy
	}
	return model.SystemProxyStatus{}
}

func modeLabel(a *app, mode string) string {
	switch mode {
	case "rule":
		return a.tr("规则", "Rule")
	case "global":
		return a.tr("全局", "Global")
	case "direct":
		return a.tr("直连", "Direct")
	default:
		return mode
	}
}

func (a *app) dashboardProfileLine(active bool, width int) line {
	p := a.lastProfile()
	if p == nil {
		if len(a.profiles) == 0 {
			return line{{text: a.tr("配置  还没有配置 - 按 a 添加订阅或 i 导入本地文件", "Profile  none yet - press a to add a subscription or i to import"), style: muted}}
		}
		return line{{text: fmt.Sprintf(a.tr("配置  %d 个可用 - 按 s 选择后启动", "Profile  %d available - press s to choose"), len(a.profiles)), style: muted}}
	}
	out := line{
		{text: a.tr("配置  ", "Profile  "), style: muted},
		{text: p.Name, style: bold},
		{text: "  -  " + string(p.CoreType), style: muted},
	}
	if quota := a.quotaText(p); quota != "" {
		out = append(out, span{text: "  -  " + quota, style: good})
	} else if p.AutoUpdate && p.UpdateIntervalMinutes > 0 {
		out = append(out, span{text: fmt.Sprintf(a.tr("  -  r %d 分钟", "  -  r %d min"), p.UpdateIntervalMinutes), style: muted})
	} else if p.LastUpdatedAt != nil {
		out = append(out, span{text: "  -  " + a.tr("更新于 ", "updated ") + p.LastUpdatedAt.Local().Format("01-02 15:04"), style: muted})
	}
	if !active {
		out = append(out, span{text: "  -  " + a.tr("上次使用", "last used"), style: muted})
	}
	if width > 0 && spansWidth(out) > width {
		// Narrow terminals keep the profile name, core and compact usage.
		short := line{
			{text: a.tr("配置  ", "Profile  "), style: muted},
			{text: p.Name, style: bold},
			{text: "  -  " + string(p.CoreType), style: muted},
		}
		if quota := a.shortQuotaText(p); quota != "" {
			short = append(short, span{text: "  -  " + quota, style: good})
		}
		out = short
	}
	return out
}

func (a *app) dashboardStatusLine(active bool) line {
	if !active {
		return line{{text: a.tr("提示  按 Enter/空格 或点击右侧按钮直接启动；s 选择配置。", "Tip  Press Enter/Space or click the button to start; s picks a profile."), style: muted}}
	}
	if a.status != nil && a.status.Active != nil && a.status.Active.ManagedTUN {
		if a.status.Active.TrialUntil != 0 {
			return styled(a.tr("TUN 试用 · N 确认 · n 恢复", "TUN trial · N confirm · n revert"), accent)
		}
		return styled(a.tr("TUN 已启用 · n 关闭", "TUN enabled · n disable"), good)
	}
	if a.status != nil && a.status.Active != nil && a.status.Active.Pending {
		return styled(a.tr("配置已变更，按 a 应用", "Changes pending. Press a to apply."), accent)
	}
	if a.dashboardErr != "" {
		return line{{text: a.tr("核心数据不可用：", "Core data unavailable: ") + textutil.Truncate(a.dashboardErr, 34), style: bad}}
	}
	if a.dashboard == nil {
		return line{{text: a.tr("正在读取当前核心的流量与连接数据...", "Reading live traffic and connections from the active core..."), style: muted}}
	}
	conns := a.dashboard.Connections.Connections
	if len(conns) == 0 {
		return line{{text: a.tr("出口  -  -  暂无活动连接", "Exit  -  -  no active connections"), style: muted}}
	}
	exit := connectionExit(conns[0])
	if exit == "" {
		exit = "-"
	}
	return line{
		{text: a.tr("出口  ", "Exit  "), style: muted},
		{text: exit, style: bold},
		{text: fmt.Sprintf(a.tr("  -  %d 个活动连接", "  -  %d active connections"), len(conns)), style: muted},
	}
}

func (a *app) dashboardShellHintLine() line {
	return line{{text: a.tr("终端代理  eval \"$(sudo termclash env)\"  -  n TUN · a 应用", "Shell proxy  eval \"$(sudo termclash env)\"  -  n TUN · a apply"), style: muted}}
}

func (a *app) dashTrafficCard(width int, up bool) []line {
	inner := maxInt(10, width-4)
	title := a.tr("v 下载", "v Download")
	if up {
		title = a.tr("^ 上传", "^ Upload")
	}
	active := a.status != nil && a.status.Active != nil
	if !active {
		return boxLines(width, title, []line{
			{{text: "-", style: muted}},
			{{text: a.tr("无活动核心", "No active core"), style: muted}},
		}, cardBorder, cardTitle)
	}
	if a.dashboard == nil || a.dashboardErr != "" {
		msg := a.tr("正在读取核心流量...", "Reading core traffic...")
		if a.dashboardErr != "" {
			msg = a.tr("核心流量不可用", "Core traffic unavailable")
		}
		return boxLines(width, title, []line{
			{{text: "...", style: muted}},
			{{text: msg, style: muted}},
		}, cardBorder, cardTitle)
	}
	t := a.dashboard.Traffic
	speed, peak, total := t.Down, t.DownPeak, t.DownTotal
	if up {
		speed, peak, total = t.Up, t.UpPeak, t.UpTotal
	}
	rate := compactRate(speed)
	first := line{{text: rate, style: bold}}
	if avail := inner - textutil.Width(rate) - 1; avail >= 4 && len(t.Samples) > 0 {
		sparkW := avail
		if sparkW > 14 {
			sparkW = 14
		}
		spark := sparklineFor(t.Samples, up, sparkW)
		if spark != "" {
			gap := inner - textutil.Width(rate) - textutil.Width(spark)
			if gap < 1 {
				gap = 1
			}
			first = append(first, span{text: spaces(gap)}, span{text: spark, style: accentOnly})
		}
	}
	second := line{{text: fmt.Sprintf(a.tr("峰 %s - 累 %s", "peak %s - total %s"), compactRate(peak), compactBytes(total)), style: muted}}
	return boxLines(width, title, []line{first, second}, cardBorder, cardTitle)
}

func inlineWidth(items []dashInlineItem) int {
	total := 0
	for _, it := range items {
		total += textutil.Width(it.text)
	}
	return total
}

func (a *app) dashAccessContent(inner int) ([]line, []dashPendingHit) {
	var pending []dashPendingHit
	var modeItems []dashInlineItem
	if a.dashboard == nil || !a.dashboard.Mode.Supported {
		msg := a.tr("当前核心不支持模式切换", "mode switch unsupported by active core")
		if a.status == nil || a.status.Active == nil {
			msg = a.tr("无活动核心", "no active core")
		}
		modeItems = append(modeItems,
			dashInlineItem{text: a.tr("出站  ", "Mode  "), style: muted},
			dashInlineItem{text: msg, style: muted},
		)
	} else {
		modeItems = append(modeItems, dashInlineItem{text: a.tr("出站  ", "Mode  "), style: muted})
		for i, mode := range a.dashboard.Mode.Modes {
			if i > 0 {
				modeItems = append(modeItems, dashInlineItem{text: " "})
			}
			m := mode
			st := style{}
			if m == a.dashboard.Mode.Mode {
				st = good
			}
			if a.dashControlFocused("mode", m) {
				st = selected
			}
			modeItems = append(modeItems, dashInlineItem{
				text:  modeLabel(a, m),
				style: st,
				id:    "dash-mode-" + m,
				fn: func(app *app) {
					app.dashFocus = app.dashControlIndex("mode", m)
					app.dashboardSetMode(m)
				},
			})
		}
	}

	sp := a.currentSystemProxy()
	var sysItems []dashInlineItem
	sysItems = append(sysItems, dashInlineItem{text: a.tr("系统代理  ", "System proxy  "), style: muted})
	stateText := a.tr("关", "OFF")
	stateStyle := muted
	if sp.Enabled {
		if sp.Applied {
			stateText = a.tr("开", "ON")
			stateStyle = good
		} else {
			stateText = a.tr("开(待生效)", "ON (pending)")
			stateStyle = warn
		}
	}
	if a.dashControlFocused("sysproxy", "") {
		stateStyle = selected
	}
	sysItems = append(sysItems, dashInlineItem{
		text:  stateText,
		style: stateStyle,
		id:    "dash-sysproxy",
		fn: func(app *app) {
			app.dashFocus = app.dashControlIndex("sysproxy", "")
			app.dashboardToggleSystemProxy()
		},
	})

	sep := dashInlineItem{text: "  -  ", style: muted}
	rows := [][]dashInlineItem{}
	if inlineWidth(modeItems)+inlineWidth([]dashInlineItem{sep})+inlineWidth(sysItems) <= inner {
		rows = append(rows, append(append(append([]dashInlineItem{}, modeItems...), sep), sysItems...))
	} else {
		rows = append(rows, modeItems, sysItems)
	}
	out := make([]line, 0, len(rows))
	for rowIndex, items := range rows {
		row := line{}
		x := 0
		for _, it := range items {
			w := textutil.Width(it.text)
			if x+w > inner {
				break
			}
			row = append(row, span{text: it.text, style: it.style})
			if it.id != "" && it.fn != nil {
				pending = append(pending, dashPendingHit{id: it.id, row: rowIndex, relX: x, w: w, fn: it.fn})
			}
			x += w
		}
		out = append(out, row)
	}
	return out, pending
}

func (a *app) registerDashHits(hits []dashPendingHit, boxTop int) {
	for _, h := range hits {
		if h.id == "" || h.w <= 0 {
			continue
		}
		a.addHitbox(h.id, a.frameX+2+h.relX, 1+boxTop+1+h.row, h.w, 1, h.fn)
	}
}

func (a *app) connectionCompactLine(c model.Connection, width int) line {
	right := fmt.Sprintf("v%s ^%s", compactBytes(c.Download), compactBytes(c.Upload))
	rightW := textutil.Width(right)
	avail := width - 2 - rightW - 2
	if avail < 6 {
		avail = 6
	}
	target := textutil.Truncate(a.connectionTarget(c), avail)
	leftW := 2 + textutil.Width(target)
	gap := width - leftW - rightW
	if gap < 1 {
		gap = 1
	}
	return line{{text: "+ ", style: good}, {text: target}, {text: spaces(gap)}, {text: right, style: muted}}
}

func fitContentRows(in []line, rows int) []line {
	if rows < 1 {
		rows = 1
	}
	if len(in) > rows {
		in = in[:rows]
	}
	for len(in) < rows {
		in = append(in, line{})
	}
	return in
}

func (a *app) dashRecentConnectionsContent(width, rows int) []line {
	var out []line
	if a.status == nil || a.status.Active == nil {
		out = append(out, line{{text: a.tr("没有运行中的核心。", "No active core."), style: muted}})
		return fitContentRows(out, rows)
	}
	if a.dashboardErr != "" {
		out = append(out, line{{text: textutil.Truncate(a.dashboardErr, width), style: bad}})
		return fitContentRows(out, rows)
	}
	if a.dashboard == nil {
		out = append(out, line{{text: a.tr("正在读取连接数据...", "Reading connections..."), style: muted}})
		return fitContentRows(out, rows)
	}
	conns := a.dashboard.Connections.Connections
	if len(conns) == 0 {
		out = append(out, line{{text: a.tr("当前没有活动连接。", "No active connections."), style: muted}})
		return fitContentRows(out, rows)
	}
	for i := 0; i < len(conns) && i < rows; i++ {
		out = append(out, a.connectionCompactLine(conns[i], width))
	}
	if len(out) < rows {
		out = append(out, line{{text: fmt.Sprintf(a.tr("按 5 查看全部 %d 条连接", "Press 5 for all %d connections"), len(conns)), style: muted}})
	}
	return fitContentRows(out, rows)
}

func (a *app) dashGroupsContent(width, rows int) []line {
	var out []line
	if a.status == nil || a.status.Active == nil {
		out = append(out, line{{text: a.tr("没有运行中的核心。", "No active core."), style: muted}})
		return fitContentRows(out, rows)
	}
	if a.proxy == nil {
		msg := a.tr("正在读取策略组...", "Reading proxy groups...")
		st := muted
		if a.proxyErr != "" {
			msg = textutil.Truncate(a.proxyErr, width)
			st = bad
		}
		out = append(out, line{{text: msg, style: st}})
		return fitContentRows(out, rows)
	}
	groups := a.proxy.Groups
	if len(groups) == 0 {
		out = append(out, line{{text: a.tr("核心没有返回策略组。", "The core returned no groups."), style: muted}})
		return fitContentRows(out, rows)
	}
	for i := 0; i < len(groups) && i < rows; i++ {
		g := groups[i]
		now := g.Now
		if now == "" {
			now = a.tr("未选择", "not selected")
		}
		row := line{{text: g.Name, style: bold}, {text: "  -  " + now, style: muted}}
		out = append(out, clipLine(row, width))
	}
	if len(out) < rows {
		out = append(out, line{{text: fmt.Sprintf(a.tr("按 3 查看策略组 - 共 %d 组", "Press 3 for groups - %d total"), len(groups)), style: muted}})
	}
	return fitContentRows(out, rows)
}

func joinBoxRow(left, right []line, lw, rw, gap int) []line {
	rows := len(left)
	if len(right) > rows {
		rows = len(right)
	}
	out := make([]line, 0, rows)
	for i := 0; i < rows; i++ {
		row := line{}
		if i < len(left) {
			row = append(row, padLine(left[i], lw)...)
		} else {
			row = append(row, span{text: spaces(lw)})
		}
		row = append(row, span{text: spaces(gap)})
		if i < len(right) {
			row = append(row, padLine(right[i], rw)...)
		} else {
			row = append(row, span{text: spaces(rw)})
		}
		out = append(out, row)
	}
	return out
}

func (a *app) dashboardV2Body(w, h int) []line {
	controls := a.dashboardControls()
	a.dashFocus = clampInt(a.dashFocus, 0, maxInt(0, len(controls)-1))
	active := a.status != nil && a.status.Active != nil
	inner := w - 4
	lines := make([]line, 0, h)
	var pending []dashPendingHit

	// --- Hero control-center card with the direct power toggle ---
	buttonText := a.tr("[ P 启动 ]", "[ P Start ]")
	if active {
		buttonText = a.tr("[ P 停止 ]", "[ P Stop ]")
	}
	bw := textutil.Width(buttonText)
	buttonStyle := accentOnly
	if active {
		buttonStyle = warn
	}
	if a.dashControlFocused("power", "") {
		buttonStyle = selected
	}
	left := line{}
	if active {
		left = append(left,
			span{text: "+ ", style: good},
			span{text: a.tr("运行中", "Running"), style: good},
			span{text: "  " + string(a.status.Active.Core) + " " + a.status.Active.Version, style: bold},
			span{text: "  -  " + a.tr("已运行 ", "up ") + shortDuration(a.now().Sub(a.status.Active.StartedAt)), style: muted},
		)
	} else {
		left = append(left, span{text: "o ", style: warn}, span{text: a.tr("已停止", "Stopped"), style: warn})
		if lp := a.lastProfile(); lp != nil {
			left = append(left, span{text: "  -  " + lp.Name, style: muted})
		}
	}
	leftBudget := inner - bw - 1
	if leftBudget < 1 {
		leftBudget = 1
	}
	left = clipLine(left, leftBudget)
	used := spansWidth(left)
	line0 := append(left, span{text: spaces(maxInt(0, inner-used-bw))}, span{text: buttonText, style: buttonStyle})
	pending = append(pending, dashPendingHit{
		id: "dash-power", row: 0, relX: maxInt(0, inner-bw), w: bw,
		fn: func(app *app) {
			app.dashFocus = app.dashControlIndex("power", "")
			app.dashboardTogglePower()
		},
	})
	heroContent := []line{line0, a.dashboardProfileLine(active, inner), a.dashboardStatusLine(active)}
	if h >= 20 {
		heroContent = append(heroContent, a.dashboardShellHintLine())
	}
	heroBorder := cardBorder
	if active {
		heroBorder = accentOnly
	}
	top := len(lines)
	lines = append(lines, boxLines(w, a.tr("控制中心", "Control center"), heroContent, heroBorder, cardTitle)...)
	a.registerDashHits(pending, top)
	if len(lines) < h {
		lines = append(lines, line{})
	}

	// --- Upload / download cards with real speeds, peaks, totals and sparklines ---
	if len(lines) < h-2 {
		gap := 2
		lw := (w - gap) / 2
		rw := w - gap - lw
		leftBox := a.dashTrafficCard(lw, true)
		rightBox := a.dashTrafficCard(rw, false)
		lines = append(lines, joinBoxRow(leftBox, rightBox, lw, rw, gap)...)
		if len(lines) < h {
			lines = append(lines, line{})
		}
	}

	// --- Routing mode + login-shell system proxy access ---
	if len(lines) < h-2 {
		accessContent, accessHits := a.dashAccessContent(inner)
		top = len(lines)
		lines = append(lines, boxLines(w, a.tr("出站与终端接入", "Mode & shell access"), accessContent, cardBorder, cardTitle)...)
		a.registerDashHits(accessHits, top)
		if len(lines) < h {
			lines = append(lines, line{})
		}
	}

	// --- Bottom row: recent connections and proxy-group quick view ---
	remaining := h - len(lines)
	if remaining >= 3 {
		contentRows := remaining - 2
		gap := 2
		lw := (w - gap) / 2
		rw := w - gap - lw
		innerL := maxInt(10, lw-4)
		innerR := maxInt(10, rw-4)
		leftBox := boxLines(lw, a.tr("最近连接", "Recent connections"), a.dashRecentConnectionsContent(innerL, contentRows), cardBorder, cardTitle)
		rightBox := boxLines(rw, a.tr("策略组", "Groups"), a.dashGroupsContent(innerR, contentRows), cardBorder, cardTitle)
		top = len(lines)
		lines = append(lines, joinBoxRow(leftBox, rightBox, lw, rw, gap)...)
		a.addHitbox("dash-connections", a.frameX, 1+top, lw, remaining, func(app *app) {
			app.dashFocus = app.dashControlIndex("connections", "")
			app.switchTab(tabRequests)
		})
		a.addHitbox("dash-groups", a.frameX+lw+gap, 1+top, rw, remaining, func(app *app) {
			app.dashFocus = app.dashControlIndex("groups", "")
			app.switchTab(tabProxies)
		})
	}
	return lines
}

func (a *app) activateDashboardControl(c dashControl) {
	switch c.kind {
	case "power":
		a.dashboardTogglePower()
	case "mode":
		a.dashboardSetMode(c.mode)
	case "sysproxy":
		a.dashboardToggleSystemProxy()
	case "connections":
		a.switchTab(tabRequests)
	case "groups":
		a.switchTab(tabProxies)
	}
}

func (a *app) dashboardTogglePower() {
	if a.busy {
		return
	}
	if a.status != nil && a.status.Active != nil {
		a.stopCoreDirect()
		return
	}
	ref := ""
	if a.status != nil {
		ref = a.status.LastProfileID
	}
	if ref != "" {
		found := false
		for i := range a.profiles {
			if a.profiles[i].ID == ref {
				found = true
				break
			}
		}
		if !found {
			ref = ""
		}
	}
	if ref == "" && len(a.profiles) == 1 {
		ref = a.profiles[0].ID
	}
	if ref == "" {
		// Choosing a profile is a selection step, not a confirmation dialog.
		a.openCorePicker(a.activeCoreOrDefault())
		return
	}
	a.startAction(
		a.tr("正在启动核心...", "Starting the core..."),
		a.tr("核心已启动并通过健康检查。", "Core started and passed its health check."),
		rpc.MethodTimeout(rpc.MethodCoreStart)+10*time.Second,
		func(ctx context.Context) error {
			var info model.ActiveInfo
			return a.client.Call(ctx, rpc.MethodCoreStart, rpc.RefParams{Ref: ref}, &info)
		}, nil)
}

func (a *app) dashboardSetMode(mode string) {
	if a.busy {
		return
	}
	if a.dashboard == nil || !a.dashboard.Mode.Supported {
		a.setNotice(a.tr("当前核心不支持出站模式切换。", "The active core does not support routing-mode switching."), false)
		return
	}
	if a.dashboard.Mode.Mode == mode {
		a.setNotice(fmt.Sprintf(a.tr("出站模式已是 %s。", "Routing mode is already %s."), modeLabel(a, mode)), false)
		return
	}
	a.startAction(
		fmt.Sprintf(a.tr("正在切换出站模式为 %s...", "Switching routing mode to %s..."), modeLabel(a, mode)),
		fmt.Sprintf(a.tr("出站模式已切换为 %s。", "Routing mode switched to %s."), modeLabel(a, mode)),
		rpc.MethodTimeout(rpc.MethodProxyModeSet)+5*time.Second,
		func(ctx context.Context) error {
			var result model.OperationResult
			return a.client.Call(ctx, rpc.MethodProxyModeSet, rpc.ModeParams{Mode: mode}, &result)
		}, nil)
}

func (a *app) dashboardToggleSystemProxy() {
	if a.busy {
		return
	}
	enable := !a.currentSystemProxy().Enabled
	label := a.tr("正在开启系统代理环境（新登录终端）...", "Enabling system proxy environment for new login shells...")
	success := a.tr("系统代理已开启：新终端自动加载；已加载 bash hook 的当前终端在退出 TUI 后的下一个提示符自动生效。", "System proxy enabled: new terminals load it automatically; hooked current terminals apply it at the next prompt after leaving the TUI.")
	if !enable {
		label = a.tr("正在关闭系统代理环境...", "Disabling system proxy environment...")
		success = a.tr("系统代理已关闭：新终端不再加载；已加载 bash hook 的当前终端在下次提示符清理代理变量。", "System proxy disabled: new terminals stop loading it; hooked current terminals clear the proxy variables at the next prompt.")
	}
	a.startAction(label, success, rpc.MethodTimeout(rpc.MethodSystemProxySet)+5*time.Second,
		func(ctx context.Context) error {
			var status model.SystemProxyStatus
			return a.client.Call(ctx, rpc.MethodSystemProxySet, rpc.SetSystemProxyParams{Enabled: enable}, &status)
		}, nil)
}
