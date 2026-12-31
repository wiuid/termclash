package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/safety"
	"github.com/termclash/termclash/internal/textutil"
	"github.com/termclash/termclash/internal/version"
)

var (
	cardBorder = style{fg: "38;5;240"}
	cardTitle  = style{fg: "38;5;44", bold: true}
)

func (a *app) render() string {
	a.clearHitboxes()
	w, h := a.width, a.height
	if w < minWidth || h < minHeight {
		return a.renderTooSmall(w, h)
	}
	railW := clampInt(w/5+1, 14, 20)
	contentW := w - railW - 1
	a.frameX = railW + 1
	rail := a.renderRail(railW, h)
	content := a.renderContent(contentW, h)
	combined := make([]line, h)
	for i := 0; i < h; i++ {
		row := make(line, 0, 8)
		row = append(row, padLine(rail[i], railW)...)
		row = append(row, span{text: " "})
		row = append(row, padLine(content[i], contentW)...)
		combined[i] = row
	}
	return renderFrame(combined, w, h)
}

func (a *app) renderTooSmall(w, h int) string {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	lines := make([]line, h)
	msg := []line{
		styled(a.tr("终端窗口太小", "Terminal too small"), accent),
		styled(fmt.Sprintf(a.tr("至少需要 %dx%d，当前 %dx%d。", "Need at least %dx%d, current %dx%d."), minWidth, minHeight, w, h), muted),
		styled(a.tr("请放大窗口，或按 q / Ctrl+C 退出。", "Resize the window, or press q / Ctrl+C to quit."), muted),
	}
	start := (h - len(msg)) / 2
	if start < 0 {
		start = 0
	}
	for i, l := range msg {
		if start+i < h {
			left := (w - spansWidth(l)) / 2
			if left < 0 {
				left = 0
			}
			lines[start+i] = append(line{{text: spaces(left)}}, l...)
		}
	}
	return renderFrame(lines, w, h)
}

// ---------- sidebar ----------

func (a *app) renderRail(railW, h int) []line {
	innerW := railW - 2 // leading space + trailing separator
	if innerW < 4 {
		innerW = 4
	}
	rows := make([]line, h)
	set := func(row int, content line, fill style) {
		if row < 0 || row >= h {
			return
		}
		clipped := clipLine(content, innerW)
		used := spansWidth(clipped)
		rowLine := line{{text: " "}}
		if fill != (style{}) {
			var b strings.Builder
			for _, sp := range clipped {
				b.WriteString(sp.text)
			}
			b.WriteString(spaces(innerW - used))
			rowLine = append(rowLine, span{text: b.String(), style: fill})
		} else {
			rowLine = append(rowLine, clipped...)
			rowLine = append(rowLine, span{text: spaces(innerW - used)})
		}
		rowLine = append(rowLine, span{text: "|", style: cardBorder})
		rows[row] = rowLine
	}
	set(1, line{{text: "* ", style: accent}, {text: "TermClash", style: bold}}, style{})
	set(2, line{{text: "SERVER - LINUX", style: dimStyle}}, style{})
	icons := []string{"@", "#", "~", "+", "=", "%", "=", "?", ">"}
	labels := []string{
		a.tr("总览", "Overview"),
		a.tr("配置", "Profiles"),
		a.tr("代理", "Proxies"),
		a.tr("内核", "Cores"),
		a.tr("请求", "Requests"),
		a.tr("流量", "Traffic"),
		a.tr("工具", "Tools"), a.tr("诊断", "Inspect"), a.tr("日志", "Logs"),
	}
	for i := 0; i < len(labels); i++ {
		content := line{{text: icons[i] + " ", style: accentOnly}, {text: labels[i]}}
		if i == a.tab {
			set(4+i, content, selected)
		} else {
			set(4+i, content, style{})
		}
	}
	if 4+len(labels) <= 10 {
		set(10, line{{text: a.tr("运行状态", "STATUS"), style: muted}}, style{})
	}
	switch {
	case a.loadErr != "":
		set(13, line{{text: "+ daemon " + a.tr("离线", "offline"), style: bad}}, style{})
	case a.status != nil:
		set(13, line{{text: "+ daemon " + a.tr("在线", "online"), style: good}}, style{})
	default:
		set(13, line{{text: ". daemon ...", style: muted}}, style{})
	}
	if a.status != nil && a.status.Active != nil {
		set(14, line{{text: "+ ", style: good}, {text: string(a.status.Active.Core), style: bold}}, style{})
	} else {
		set(14, line{{text: "o " + a.tr("未运行", "stopped"), style: muted}}, style{})
	}

	sepRow := h - 5
	if sepRow > 14 {
		set(sepRow, line{{text: strings.Repeat("-", innerW), style: style{fg: "38;5;238"}}}, style{})
	}
	langText := "l  " + a.tr("中文 / EN", "EN / 中文")
	set(h-4, line{{text: langText, style: muted}}, style{})
	set(h-3, line{{text: version.Version, style: muted}}, style{})
	set(h-2, line{{text: "? ", style: accentOnly}, {text: a.tr("帮助", "help"), style: muted}, {text: "  q ", style: accentOnly}, {text: a.tr("退出", "quit"), style: muted}}, style{})
	if a.modal == nil {
		for i := 0; i < len(labels); i++ {
			tab := i
			a.addHitbox(fmt.Sprintf("rail-nav-%d", i), 0, 4+i, railW, 1, func(app *app) {
				app.switchTab(tab)
			})
		}
		a.addHitbox("rail-lang", 0, h-4, railW, 1, func(app *app) {
			app.toggleLang()
		})
		a.addHitbox("rail-help", 0, h-2, railW, 1, func(app *app) {
			app.modal = &modal{kind: "help"}
		})
	}
	return rows
}

// ---------- main content frame ----------

func (a *app) renderContent(w, h int) []line {
	if a.modal != nil {
		return a.renderModal(w, h)
	}
	lines := make([]line, 0, h)
	lines = append(lines, a.headerLine(w))
	bodyH := h - 3
	var body []line
	if a.loadErr != "" {
		body = a.connectionErrorBody(w)
	} else {
		switch a.tab {
		case tabDashboard:
			body = a.dashboardV2Body(w, bodyH)
		case tabProfiles:
			body = a.profilesBody(w, bodyH)
		case tabProxies:
			body = a.proxiesBody(w, bodyH)
		case tabCores:
			body = a.coresBody(w)
		case tabRequests:
			body = a.requestsBody(w, bodyH)
		case tabTraffic:
			body = a.trafficBody(w, bodyH)
		case tabInspect, tabLogs:
			body = a.reportBody(w, bodyH)
		case tabTools:
			body = a.toolsBody(w, bodyH)
		}
	}
	body = fitBody(body, w, bodyH)
	lines = append(lines, body...)
	lines = append(lines, a.statusLine(w), a.hintsLine(w))
	for len(lines) < h {
		lines = append(lines, line{})
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}

func fitBody(lines []line, w, h int) []line {
	out := make([]line, h)
	for i := 0; i < h; i++ {
		if i < len(lines) {
			out[i] = padLine(lines[i], w)
		} else {
			out[i] = line{{text: spaces(w)}}
		}
	}
	return out
}

func (a *app) headerLine(w int) line {
	var title, subtitle string
	switch a.tab {
	case tabDashboard:
		title, subtitle = a.tr("总览", "Overview"), a.tr("掌控代理运行状态", "Your proxy at a glance")
	case tabProfiles:
		title, subtitle = a.tr("配置", "Profiles"), a.tr("订阅与本地配置", "Subscriptions and local files")
	case tabProxies:
		title, subtitle = a.tr("代理", "Proxies"), a.tr("策略组与节点", "Groups and nodes")
	case tabCores:
		title, subtitle = a.tr("内核", "Cores"), "Mihomo - sing-box"
	case tabRequests:
		title, subtitle = a.tr("请求", "Requests"), a.tr("活动连接与目标流量", "Active connections and traffic")
	case tabTraffic:
		title, subtitle = a.tr("流量统计", "Traffic"), a.tr("当前核心累计与活动连接", "Current session totals and active connections")
	case tabInspect, tabLogs:
		q := a.reportRequest()
		title = a.tr("运行诊断", "Inspect")
		subtitle = q.Kind + " " + q.Arg
	case tabTools:
		title, subtitle = a.tr("备份与恢复", "Backup & restore"), a.tr("本地 Profile 历史版本", "Local profile versions")
	}
	left := line{{text: title, style: accent}, {text: "   " + subtitle, style: muted}}
	pill := "+ daemon " + a.tr("在线", "online")
	pillStyle := good
	if a.loadErr != "" {
		pill = "+ daemon " + a.tr("离线", "offline")
		pillStyle = bad
	} else if a.status == nil {
		pill = ". daemon ..."
		pillStyle = muted
	}
	rw := textutil.Width(pill)
	left = clipLine(left, w-rw-2)
	gap := w - spansWidth(left) - rw
	if gap < 1 {
		gap = 1
	}
	return append(left, span{text: spaces(gap)}, span{text: pill, style: pillStyle})
}

func (a *app) statusLine(w int) line {
	if a.busy {
		if a.testsTotal > 0 {
			return styled(fmt.Sprintf(a.tr("测试延迟 %d/%d  Esc 取消", "Latency %d/%d  Esc cancel"), a.testsDone.Load(), a.testsTotal), accent)
		}
		frame := spinnerFrames[a.spinner%len(spinnerFrames)]
		return line{{text: frame + " ", style: accent}, {text: a.busyTxt, style: accentOnly}}
	}
	if a.notice != nil && a.now().Before(a.notice.until) {
		st := good
		if a.notice.isErr {
			st = bad
		}
		return clipLine(line{{text: a.notice.text, style: st}}, w)
	}
	return line{}
}

func (a *app) hintsLine(w int) line {
	var s string
	switch a.tab {
	case tabDashboard:
		s = a.tr("n TUN  a 应用  Enter/空格 激活  s 选配置  x 停止  r 重启  ? 帮助", "n TUN  a apply  Enter/Space activate  s profile  x stop  r restart  ? help")
	case tabProfiles:
		s = a.tr("^v 选择  a 添加  i 导入  u 更新  b 备份  d 删除  ? 帮助", "^v select  a add  i import  u update  b backups  d delete  ? help")
	case tabProxies:
		if a.proxy == nil || len(a.proxy.Groups) == 0 {
			s = a.tr("s 选择配置并启动  4 内核管理  ? 帮助", "s choose a profile  4 cores  ? help")
		} else {
			s = a.tr("Enter 切换  / 搜索  f 收藏  F 筛选  o 排序  Esc 清除  t/T 测速  i 详情", "Enter apply  / find  f star  F filter  o sort  Esc reset  t/T test  i info")
		}
	case tabCores:
		s = a.tr("^v 核心  s 选配置  i 安装  x 停止  r 重启  ? 帮助", "^v core  s profile  i install  x stop  r restart  ? help")
	case tabRequests:
		s = a.tr("^v 选择  PgUp/PgDn 翻页  Enter 详情  d DNS  x 关闭连接  r 刷新  ? 帮助", "^v select  PgUp/PgDn page  Enter info  d DNS  x close connection  r refresh  ? help")
	case tabTraffic:
		s = a.tr("h 日  w 周  m 月  r 刷新", "h day  w week  m month  r refresh")
	case tabInspect, tabLogs:
		s = a.tr("c 诊断  g 规则  d DNS  h/w/m 日周月  ↑↓ 滚动  r 刷新", "c check  g rules  d DNS  h/w/m history  ↑↓ scroll  r refresh")
	case tabTools:
		s = a.tr("<> 配置  ^v 备份  Enter 恢复  r 刷新  ? 帮助", "<> profile  ^v backup  Enter restore  r refresh  ? help")
	}
	return clipLine(styled(s, muted), w)
}

func (a *app) connectionErrorBody(w int) []line {
	inner := w - 4
	if inner < 10 {
		inner = 10
	}
	content := wrapLines(a.loadErr, inner, bad)
	content = append(content, line{})
	content = append(content, wrapLines(a.tr("守护进程不可用。请确认 termclashd 已启动，并检查当前用户是否有权访问管理 Socket。", "The daemon is unavailable. Check that termclashd is running and that this user may access the management socket."), inner, muted)...)
	content = append(content, wrapLines(a.tr("  通常可运行：sudo systemctl start termclashd", "  Usually: sudo systemctl start termclashd"), inner, muted)...)
	content = append(content, wrapLines(a.tr("  TUI 每 2 秒自动重试；r 会立即刷新。", "  The TUI retries every 2 seconds; r refreshes immediately."), inner, muted)...)
	box := boxLines(w, a.tr("无法连接 termclashd", "Cannot reach termclashd"), content, bad, bad)
	return append(box, line{})
}

func wrapLines(s string, width int, st style) []line {
	if width <= 0 {
		return nil
	}
	wrapped := textutil.Wrap(s, width)
	out := make([]line, 0, len(wrapped))
	for _, part := range wrapped {
		out = append(out, line{{text: part, style: st}})
	}
	return out
}

// ---------- dashboard ----------

func (a *app) dashboardBody(w int) []line {
	lines := make([]line, 0, 24)
	active := (*model.ActiveInfo)(nil)
	if a.status != nil {
		active = a.status.Active
	}
	var hero []line
	if active != nil {
		hero = append(hero,
			line{{text: "+ " + a.tr("运行中", "Running"), style: good}, {text: "   " + string(active.Core) + " " + active.Version, style: bold}},
			line{{text: a.tr("配置  ", "Profile  "), style: muted}, {text: active.ProfileName + "  -  " + active.ProfileID}},
			line{{text: "PID ", style: muted}, {text: fmt.Sprintf("%d", active.PID)}, {text: "  -  API ", style: muted}, {text: active.APIAddr}, {text: "  -  " + a.tr("已运行 ", "up "), style: muted}, {text: shortDuration(a.now().Sub(active.StartedAt))}},
			line{{text: "s " + a.tr("切换配置", "switch profile") + "  -  x " + a.tr("停止", "stop") + "  -  r " + a.tr("重启", "restart"), style: muted}},
		)
	} else {
		hero = append(hero,
			line{{text: "o " + a.tr("已停止", "Stopped"), style: warn}, {text: "   Mihomo - sing-box"}},
			line{{text: fmt.Sprintf(a.tr("已保存 %d 个配置，等待启动。", "%d profiles ready to start."), len(a.profiles))}},
			line{{text: a.tr("单核心运行 - 管理 API 仅监听 127.0.0.1", "One core at a time - management API is loopback-only"), style: muted}},
			line{{text: "s " + a.tr("选择配置并启动", "choose a profile to start") + "   -   4 " + a.tr("管理内核", "manage cores"), style: accentOnly}},
		)
	}
	if active != nil {
		switch {
		case a.connections != nil:
			hero = append(hero, line{
				{text: fmt.Sprintf("v %s %s  -  ^ %s %s  -  %s", a.tr("累计下载", "downloaded"), humanBytes(a.connections.DownloadTotal), a.tr("累计上传", "uploaded"), humanBytes(a.connections.UploadTotal), fmt.Sprintf(a.tr("%d 个活动连接", "%d active connections"), len(a.connections.Connections))), style: muted},
			})
		case a.connectionsErr != "":
			hero = append(hero, line{{text: a.tr("流量/连接：当前核心 API 暂不可用", "Traffic/connections: active core API is unavailable"), style: muted}})
		default:
			hero = append(hero, line{{text: a.tr("正在读取核心的流量与连接统计...", "Reading traffic and connection statistics from the core..."), style: muted}})
		}
	}
	border := cardBorder
	if active != nil {
		border = accentOnly
	}
	lines = append(lines, boxLines(w, a.tr("控制中心", "Control center"), hero, border, cardTitle)...)
	a.addHitbox("dashboard-start", a.frameX, 1, w, len(hero)+2, func(app *app) {
		app.openCorePicker(app.activeCoreOrDefault())
	})
	lines = append(lines, line{})

	// Bento row 1: profiles + installed cores.
	urlCount, fileCount, autoCount, failedCount := 0, 0, 0, 0
	var latest model.Profile
	for _, p := range a.profiles {
		if p.SourceType == model.SourceURL {
			urlCount++
		} else {
			fileCount++
		}
		if p.AutoUpdate {
			autoCount++
		}
		if p.LastUpdateStatus == "failed" {
			failedCount++
		}
		if latest.ID == "" || p.UpdatedAt.After(latest.UpdatedAt) {
			latest = p
		}
	}
	var left []line
	left = append(left, line{{text: fmt.Sprintf(a.tr("%d 个配置", "%d profiles"), len(a.profiles)), style: bold}, {text: fmt.Sprintf(a.tr(" - URL %d - 文件 %d", " - %d URL - %d file"), urlCount, fileCount), style: muted}})
	if latest.ID != "" {
		left = append(left, line{{text: a.tr("最近  ", "Latest  "), style: muted}, {text: textutil.Truncate(latest.Name, 18) + "  -  " + latest.UpdatedAt.Local().Format("01-02 15:04")}})
	} else {
		left = append(left, line{{text: a.tr("按 2 进入配置页，添加订阅或导入文件。", "Press 2 to add a subscription or import a file."), style: muted}})
	}
	var right []line
	if a.status != nil && len(a.status.Cores) > 0 {
		for _, info := range a.status.Cores {
			if info.Installed && len(info.Versions) > 0 {
				right = append(right, line{{text: "+ " + string(info.Core), style: good}, {text: "  " + info.Versions[0], style: bold}})
			} else {
				right = append(right, line{{text: "o " + string(info.Core), style: muted}, {text: "  " + a.tr("未安装", "not installed"), style: muted}})
			}
		}
	} else {
		right = append(right, styled(a.tr("内核状态未知", "Core status unknown"), muted))
	}
	lines = append(lines, twoBoxes(w, a.tr("配置", "Profiles"), left, cardBorder, cardTitle, a.tr("内核", "Cores"), right, cardBorder, cardTitle)...)
	lines = append(lines, line{})

	// Bento row 2: subscriptions / activity.
	var nextProfile *model.Profile
	for i := range a.profiles {
		p := &a.profiles[i]
		if p.AutoUpdate && p.NextUpdateAt != nil && (nextProfile == nil || p.NextUpdateAt.Before(*nextProfile.NextUpdateAt)) {
			nextProfile = p
		}
	}
	subLeft := line{{text: fmt.Sprintf(a.tr("自动更新 %d 个", "%d auto-updating"), autoCount), style: bold}}
	if failedCount > 0 {
		subLeft = append(subLeft, span{text: fmt.Sprintf(a.tr("  -  %d 个失败", "  -  %d failed"), failedCount), style: bad})
	}
	subRight := line{{text: a.tr("下次  ", "Next  "), style: muted}}
	if nextProfile != nil {
		subRight = append(subRight, span{text: textutil.Truncate(nextProfile.Name, 14) + "  -  " + nextProfile.NextUpdateAt.Local().Format("01-02 15:04")})
	} else {
		subRight = append(subRight, span{text: a.tr("尚无（在配置页按 t 开启）", "none (press t on Profiles)"), style: muted})
	}
	actLeft := line{{text: a.tr("退出  ", "Last  "), style: muted}}
	actRight := line{}
	if a.status != nil && a.status.LastExit != nil {
		le := a.status.LastExit
		actLeft = append(actLeft, span{text: string(le.Core) + "  -  " + le.At.Local().Format("01-02 15:04")})
		reason := le.Reason
		if reason == "" {
			reason = a.tr("已停止", "stopped")
		}
		st := muted
		if le.Abnormal {
			st = bad
		}
		actRight = append(actRight, span{text: textutil.Truncate(reason, 30), style: st})
	} else {
		actLeft = append(actLeft, span{text: "-", style: muted})
		actRight = append(actRight, span{text: a.tr("暂无异常退出记录", "no abnormal exit recorded"), style: muted})
	}
	subContent := []line{subLeft, subRight}
	actContent := []line{actLeft, actRight}
	lines = append(lines, twoBoxes(w, a.tr("订阅与更新", "Subscriptions"), subContent, cardBorder, cardTitle, a.tr("运行记录", "Recent activity"), actContent, cardBorder, cardTitle)...)
	lines = append(lines, line{})

	// Next-step card, only rendered when there is room.
	lines = append(lines, boxLines(w, a.tr("下一步", "Next step"), []line{line{{text: "> " + a.nextStepText(), style: accentOnly}}}, cardBorder, cardTitle)...)
	return lines
}

func (a *app) nextStepText() string {
	if len(a.profiles) == 0 {
		return a.tr("按 2 进入配置页，再按 a 添加订阅或按 i 导入文件。", "Press 2 for Profiles, then a to add a subscription or i to import a file.")
	}
	anyInstalled := false
	if a.status != nil {
		for _, c := range a.status.Cores {
			if c.Installed {
				anyInstalled = true
			}
		}
	}
	if !anyInstalled {
		return a.tr("按 4 进入内核页，再按 i 安装 Mihomo 或 sing-box。", "Press 4 for Cores, then i to install Mihomo or sing-box.")
	}
	if a.status == nil || a.status.Active == nil {
		return a.tr("按 s 选择配置并启动核心。", "Press s to choose a profile and start the core.")
	}
	return a.tr("在'代理'页切换策略组；在'配置'页更新订阅。", "Switch groups on Proxies; refresh subscriptions on Profiles.")
}

// twoBoxes builds equal-width cards and joins them side by side. Heights are
// equalised so the row reads as a single bento row.
func twoBoxes(w int, title1 string, c1 []line, b1, t1 style, title2 string, c2 []line, b2, t2 style) []line {
	gap := 2
	lw := (w - gap) / 2
	rw := w - gap - lw
	left := boxLines(lw, title1, c1, b1, t1)
	right := boxLines(rw, title2, c2, b2, t2)
	n := len(left)
	if len(right) > n {
		n = len(right)
	}
	out := make([]line, 0, n)
	for i := 0; i < n; i++ {
		row := make(line, 0, 4)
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

// ---------- profiles ----------

func (a *app) profilesBody(w, h int) []line {
	if len(a.profiles) == 0 {
		inner := w - 4
		if inner < 10 {
			inner = 10
		}
		content := wrapLines(a.tr("这里还没有配置。添加一个 URL 订阅，或导入本地的 YAML / JSON 文件；TermClash 会先用目标核心校验再保存。", "No profiles yet. Add a URL subscription or import a local YAML / JSON file. TermClash validates it with the target core before saving it."), inner, muted)
		content = append(content, line{})
		content = append(content, line{{text: "a  " + a.tr("添加订阅", "Add subscription") + "     i  " + a.tr("导入本地配置", "Import local profile"), style: accentOnly}})
		box := boxLines(w, a.tr("开始使用配置", "Get started with a profile"), content, cardBorder, cardTitle)
		return append(box, line{})
	}
	perCard := 4 // 3 box lines + one blank line
	maxCards := maxInt(1, h/perCard)
	if a.profileIdx < a.profileOffset {
		a.profileOffset = a.profileIdx
	}
	if a.profileIdx >= a.profileOffset+maxCards {
		a.profileOffset = a.profileIdx - maxCards + 1
	}
	if a.profileOffset > len(a.profiles)-maxCards {
		a.profileOffset = maxInt(0, len(a.profiles)-maxCards)
	}
	lines := make([]line, 0, h)
	last := a.profileOffset + maxCards
	if last > len(a.profiles) {
		last = len(a.profiles)
	}
	for i := a.profileOffset; i < last; i++ {
		top := len(lines)
		card := a.profileCard(a.profiles[i], w, i == a.profileIdx)
		lines = append(lines, card...)
		index := i
		a.addHitbox(fmt.Sprintf("profile-%d", i), a.frameX, 1+top, w, len(card), func(app *app) {
			if app.modal == nil && index >= 0 && index < len(app.profiles) {
				app.profileIdx = index
			}
		})
		if i < last-1 {
			lines = append(lines, line{})
		}
	}
	return lines
}

func (a *app) profileStatusLabel(p model.Profile) string {
	switch p.LastUpdateStatus {
	case "ok":
		return a.tr("已同步", "synced")
	case "failed":
		return a.tr("更新失败", "update failed")
	case "local":
		return a.tr("本地", "local")
	default:
		if p.SourceType == model.SourceFile {
			return a.tr("本地", "local")
		}
		return a.tr("未更新", "never updated")
	}
}

func (a *app) profileCard(p model.Profile, w int, isSelected bool) []line {
	inner := w - 4
	if inner < 8 {
		inner = 8
	}
	statusLabel := a.profileStatusLabel(p)
	title := fmt.Sprintf("%s  -  %s  -  %s", p.Name, p.CoreType, statusLabel)
	border, titleStyle := cardBorder, cardTitle
	if isSelected {
		border, titleStyle = accentOnly, accent
	}
	rightText := ""
	if p.AutoUpdate {
		rightText = fmt.Sprintf("r %dm", p.UpdateIntervalMinutes)
	} else {
		rightText = a.tr("更新 ", "upd ") + formatShortTimePtr(p.LastUpdatedAt)
	}
	leftText := ""
	leftStyle := style{}
	if p.SourceType == model.SourceURL {
		leftText = "url  " + safety.SubscriptionHost(p.SourceURL)
	} else {
		leftText = a.tr("file  -  本地导入", "file  -  imported")
		leftStyle = muted
	}
	if isSelected && p.LastUpdateStatus == "failed" && p.LastUpdateError != "" {
		leftText = "! " + p.LastUpdateError
		leftStyle = bad
	}
	rw := textutil.Width(rightText)
	leftBudget := inner - rw - 2
	if leftBudget < 4 {
		leftBudget = 4
	}
	leftText = textutil.Truncate(leftText, leftBudget)
	gap := inner - textutil.Width(leftText) - rw
	if gap < 1 {
		gap = 1
	}
	content := line{{text: leftText, style: leftStyle}, {text: spaces(gap)}, {text: rightText, style: muted}}
	return boxLines(w, title, []line{content}, border, titleStyle)
}

// ---------- proxies ----------

func (a *app) proxiesBody(w, h int) []line {
	inner := w - 4
	if inner < 10 {
		inner = 10
	}
	if a.status == nil || a.status.Active == nil {
		content := wrapLines(a.tr("没有运行中的核心。先选择一个配置并启动核心，策略组和节点会从该核心的本地 API 实时读取。", "No core is running. Choose a profile and start it first; groups and nodes are then read live from the core's local API."), inner, muted)
		content = append(content, line{})
		content = append(content, line{{text: "s  " + a.tr("选择配置并启动", "Choose a profile to start") + "    4  " + a.tr("前往内核页", "Open Cores"), style: accentOnly}})
		box := boxLines(w, a.tr("代理不可用", "Proxies unavailable"), content, cardBorder, cardTitle)
		return append(box, line{})
	}
	if a.proxyErr != "" {
		content := wrapLines(a.proxyErr, inner, bad)
		content = append(content, line{})
		content = append(content, line{{text: a.tr("数据仅来自当前核心的真实 API；失败时不会显示缓存或仿造的节点。", "Data comes only from the active core's real API; no cached or synthetic nodes are shown on failure."), style: muted}})
		return append(boxLines(w, a.tr("无法读取策略组", "Cannot read proxy groups"), content, bad, bad), line{})
	}
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		content := []line{line{{text: a.tr("正在从当前核心读取策略组与节点...", "Reading proxy groups and nodes from the active core..."), style: muted}}}
		if a.proxy != nil {
			content = []line{line{{text: a.tr("当前核心没有报告任何代理策略组。", "The active core did not report any proxy groups."), style: muted}}}
		}
		return append(boxLines(w, a.tr("策略组", "Proxy groups"), content, cardBorder, cardTitle), line{})
	}
	if a.proxySortLatency {
		a.sortProxyNodesPreservingSelection()
	}
	groups := a.proxy.Groups
	a.groupIdx = clampInt(a.groupIdx, 0, len(groups)-1)
	g := groups[a.groupIdx]
	nodes := g.Nodes
	if len(nodes) == 0 {
		a.nodeIdx, a.nodeOffset = 0, 0
	} else {
		a.nodeIdx = clampInt(a.nodeIdx, 0, len(nodes)-1)
	}

	// Group switcher chip bar: similar to FlClash's horizontal group tabs.
	rightText := fmt.Sprintf("%d / %d", a.groupIdx+1, len(groups))
	if a.onlyStars {
		rightText = "* " + rightText
	}
	if a.query != "" {
		rightText = "/" + textutil.Truncate(a.query, 12) + " " + rightText
	}
	barLeft := line{{text: "< ", style: muted}, {text: " " + g.Name + " ", style: selected}, {text: " >  ", style: muted}, {text: g.Type, style: muted}}
	barLeft = clipLine(barLeft, w-textutil.Width(rightText)-2)
	gap := w - spansWidth(barLeft) - textutil.Width(rightText)
	if gap < 1 {
		gap = 1
	}
	lines := []line{append(barLeft, span{text: spaces(gap)}, span{text: rightText, style: muted})}
	a.addHitbox("proxy-group-prev", a.frameX, 1, w/2, 1, func(app *app) {
		app.moveProxyGroup(-1)
	})
	a.addHitbox("proxy-group-next", a.frameX+w/2, 1, w-w/2, 1, func(app *app) {
		app.moveProxyGroup(1)
	})
	lines = append(lines, line{})

	nowText := g.Now
	if nowText == "" {
		nowText = "-"
	}
	line1 := line{{text: a.tr("当前节点  ", "Current  "), style: muted}, {text: nowText, style: bold}}
	nodeCount, groupCount := model.CountProxyNodes(nodes)
	countText := fmt.Sprintf(a.tr("  -  %d 个节点", "  -  %d nodes"), nodeCount)
	if groupCount > 0 {
		countText = fmt.Sprintf(a.tr("  -  %d 个节点 - %d 个策略组", "  -  %d nodes - %d groups"), nodeCount, groupCount)
	}
	var line2 line
	if g.Selectable {
		line2 = line{{text: "+ " + a.tr("可手动切换", "manually selectable"), style: good}, {text: countText, style: muted}}
	} else {
		line2 = line{{text: "+ " + a.tr("由核心自动选择，不能手动切换", "selected automatically by the core; manual switching is not available"), style: warn}, {text: countText, style: muted}}
	}
	buttonText := a.tr("[ 全量测延迟 ]", "[ Test all ]")
	buttonRow := line{
		{text: buttonText, style: accentOnly},
		{text: "  " + a.tr("T - 所有策略组 - 按延迟升序", "T - all groups - sorted by latency"), style: muted},
	}
	boxTop := len(lines)
	lines = append(lines, boxLines(w, g.Name+"  -  "+g.Type, []line{line1, line2, buttonRow}, accentOnly, cardTitle)...)
	if len(nodes) > 0 {
		a.addHitbox("proxy-test-all", a.frameX+2, 1+boxTop+1+2, textutil.Width(buttonText), 1, func(app *app) {
			app.testAllNodes()
		})
	}
	lines = append(lines, line{})

	// Node list column layout. The prefix has three fixed slots: keyboard
	// cursor, current-node marker, and status.
	prefixW, typeW, latencyW := 6, 10, 9
	if w < 56 {
		typeW, latencyW = 8, 8
	}
	nameW := w - prefixW - 2 - typeW - 2 - latencyW
	if nameW < 8 {
		nameW = 8
	}
	header := textutil.PadRight(">/*/+", prefixW) + textutil.PadRight(a.tr("节点", "NODE"), nameW) + "  " + textutil.PadRight(a.tr("类型", "TYPE"), typeW) + "  " + textutil.PadLeft(a.tr("延迟", "LATENCY"), latencyW)
	lines = append(lines, line{{text: header, style: muted}})
	visible := h - len(lines)
	if visible < 1 {
		visible = 1
	}
	if len(nodes) > 0 {
		if a.nodeIdx < a.nodeOffset {
			a.nodeOffset = a.nodeIdx
		}
		if a.nodeIdx >= a.nodeOffset+visible {
			a.nodeOffset = a.nodeIdx - visible + 1
		}
		if a.nodeOffset > len(nodes)-visible {
			a.nodeOffset = maxInt(0, len(nodes)-visible)
		}
	}
	end := a.nodeOffset + visible
	if end > len(nodes) {
		end = len(nodes)
	}
	for i := a.nodeOffset; i < end; i++ {
		top := len(lines)
		lines = append(lines, a.proxyNodeLine(nodes[i], i == a.nodeIdx, nodes[i].Name == g.Now, w, nameW, typeW, latencyW))
		index := i
		a.addHitbox(fmt.Sprintf("proxy-node-%d", i), a.frameX, 1+top, w, 1, func(app *app) {
			if app.proxy == nil {
				return
			}
			if app.nodeIdx == index {
				// Clicking the already-selected node applies it. A single
				// click only selects, matching keyboard arrow behaviour.
				app.selectSelectedNode()
				return
			}
			app.nodeIdx = index
		})
	}
	if len(nodes) == 0 {
		lines = append(lines, styled(a.tr("该策略组没有列出节点。", "This group lists no nodes."), muted))
	}
	return lines
}

func (a *app) proxyNodeLine(n model.ProxyNode, isSelected, isCurrent bool, w, nameW, typeW, latencyW int) line {
	latency := "-"
	latStyle := muted
	if n.Latency >= 0 {
		latency = fmt.Sprintf("%d ms", n.Latency)
		switch {
		case n.Latency < 100:
			latStyle = good
		case n.Latency < 300:
			latStyle = warn
		default:
			latStyle = bad
		}
	}
	cursor := " "
	if isSelected {
		cursor = ">"
	}
	current := " "
	if isCurrent {
		current = "*"
	}
	dot := "o"
	dotStyle := muted
	isGroup := model.IsProxyGroupType(n.Type)
	status := n.EffectiveStatus()
	if isGroup {
		dot = "G"
		dotStyle = accentOnly
	} else {
		switch status {
		case model.ProxyNodeAlive:
			dot = "+"
			dotStyle = good
		case model.ProxyNodeFailed:
			dot = "x"
			dotStyle = bad
			latency = a.tr("失败", "fail")
			latStyle = bad
		default:
			dot = "o"
			dotStyle = muted
		}
	}
	if isGroup && n.Latency < 0 {
		latency = "-"
		latStyle = muted
	}
	if !isGroup && status == model.ProxyNodeAlive && n.Latency < 0 {
		latency = "-"
		latStyle = muted
	}
	prefix := cursor + " " + current + " " + dot + " "
	if a.stars[n.Name] {
		n.Name = "* " + n.Name
	}
	name := textutil.Truncate(n.Name, nameW)
	typ := textutil.Truncate(n.Type, typeW)
	lat := textutil.PadLeft(latency, latencyW)
	if isSelected {
		plain := prefix + textutil.PadRight(name, nameW) + "  " + textutil.PadRight(typ, typeW) + "  " + lat
		return line{{text: textutil.PadRight(plain, w), style: selected}}
	}
	currentSpan := span{text: current + " "}
	if isCurrent {
		currentSpan.style = good
	}
	row := line{
		{text: cursor + " "},
		currentSpan,
		{text: dot, style: dotStyle},
		{text: " " + textutil.PadRight(name, nameW) + "  "},
		{text: textutil.PadRight(typ, typeW) + "  "},
		{text: lat, style: latStyle},
	}
	return row
}

// ---------- cores ----------

func (a *app) coreInfo(coreType model.CoreType) model.CoreInfo {
	if a.status != nil {
		for _, c := range a.status.Cores {
			if c.Core == coreType {
				return c
			}
		}
	}
	return model.CoreInfo{Core: coreType, Versions: []string{}}
}

func (a *app) coresBody(w int) []line {
	lines := make([]line, 0, 24)
	active := (*model.ActiveInfo)(nil)
	if a.status != nil {
		active = a.status.Active
	}
	var hero []line
	border := cardBorder
	if active != nil {
		border = accentOnly
		hero = append(hero,
			line{{text: "+ " + a.tr("运行中", "Running"), style: good}, {text: "   " + string(active.Core) + " " + active.Version, style: bold}},
			line{{text: a.tr("配置  ", "Profile  "), style: muted}, {text: active.ProfileName + "  -  " + active.ProfileID}, {text: fmt.Sprintf("  -  PID %d  -  API %s", active.PID, active.APIAddr), style: muted}},
		)
	} else {
		hero = append(hero,
			line{{text: "o " + a.tr("未运行", "Stopped"), style: warn}, {text: "   " + a.tr("同一时间只运行一个核心", "Only one core runs at a time"), style: muted}},
			line{{text: a.tr("在下方选择核心，按 s 选择配置并启动；按 i 安装官方版本。", "Choose a core below, press s to pick a profile and start, or i to install an official release."), style: muted}},
		)
	}
	lines = append(lines, boxLines(w, a.tr("内核运行状态", "Runtime"), hero, border, cardTitle)...)
	lines = append(lines, line{})

	coreTypes := []model.CoreType{model.CoreMihomo, model.CoreSingBox}
	if a.status != nil && len(a.status.Cores) > 0 {
		coreTypes = make([]model.CoreType, 0, len(a.status.Cores))
		for _, c := range a.status.Cores {
			coreTypes = append(coreTypes, c.Core)
		}
	}
	// Two core cards are produced as separate slices; rebuild them side by side
	// so their borders line up even when heights differ.
	if len(coreTypes) == 2 {
		lw := (w - 2) / 2
		rw := w - 2 - lw
		left := a.coreCard(coreTypes[0], active, lw, a.coreIdx == 0)
		right := a.coreCard(coreTypes[1], active, rw, a.coreIdx == 1)
		n := len(left)
		if len(right) > n {
			n = len(right)
		}
		top := len(lines)
		lines = lines[:len(lines):len(lines)]
		for i := 0; i < n; i++ {
			row := line{}
			if i < len(left) {
				row = append(row, padLine(left[i], lw)...)
			} else {
				row = append(row, span{text: spaces(lw)})
			}
			row = append(row, span{text: spaces(2)})
			if i < len(right) {
				row = append(row, padLine(right[i], rw)...)
			} else {
				row = append(row, span{text: spaces(rw)})
			}
			lines = append(lines, row)
		}
		for ci := 0; ci < 2; ci++ {
			index, coreType := ci, coreTypes[ci]
			x, cardW := a.frameX, lw
			if ci == 1 {
				x, cardW = a.frameX+lw+2, rw
			}
			a.addHitbox(fmt.Sprintf("core-%d", ci), x, 1+top, cardW, n, func(app *app) {
				if app.coreIdx == index {
					app.openCorePicker(coreType)
					return
				}
				app.coreIdx = index
			})
		}
	} else {
		for ci, c := range coreTypes {
			top := len(lines)
			card := a.coreCard(c, active, w, a.coreIdx == ci)
			lines = append(lines, card...)
			index, coreType := ci, c
			a.addHitbox(fmt.Sprintf("core-%d", ci), a.frameX, 1+top, w, len(card), func(app *app) {
				if app.coreIdx == index {
					app.openCorePicker(coreType)
					return
				}
				app.coreIdx = index
			})
		}
	}
	lines = append(lines, line{})

	inner := w - 4
	if inner < 10 {
		inner = 10
	}
	var infoLines []line
	infoLines = append(infoLines, wrapLines(a.tr("单核心约束：Mihomo 与 sing-box 同时只运行一个；切换前先校验目标配置，失败时恢复原运行状态。", "Single-core rule: only one of Mihomo and sing-box runs at a time. A switch validates the target first and restores the previous runtime on failure."), inner, muted)...)
	if a.status != nil && a.status.LastExit != nil {
		le := a.status.LastExit
		reason := le.Reason
		if reason == "" {
			reason = a.tr("已停止", "stopped")
		}
		st := muted
		if le.Abnormal {
			st = bad
		}
		infoLines = append(infoLines, line{{text: a.tr("上次退出  ", "Last exit  "), style: muted}, {text: string(le.Core) + " - " + le.At.Local().Format("01-02 15:04") + " - " + reason, style: st}})
	} else {
		infoLines = append(infoLines, line{{text: a.tr("管理 API 仅监听 127.0.0.1，并使用每轮启动生成的随机密钥。", "The management API listens on 127.0.0.1 only, with a fresh random secret per launch."), style: muted}})
	}
	lines = append(lines, boxLines(w, a.tr("内核管理", "Core management"), infoLines, cardBorder, cardTitle)...)
	return lines
}

func (a *app) coreCard(coreType model.CoreType, active *model.ActiveInfo, w int, isSelected bool) []line {
	info := a.coreInfo(coreType)
	cBorder, cTitle := cardBorder, cardTitle
	if isSelected {
		cBorder, cTitle = accentOnly, accent
	}
	statusLine := line{}
	switch {
	case active != nil && active.Core == coreType:
		statusLine = line{{text: "+ " + a.tr("运行中", "running"), style: good}, {text: "  " + active.Version, style: bold}}
	case info.Installed:
		statusLine = line{{text: "+ " + a.tr("已安装", "installed"), style: accentOnly}, {text: "  " + info.Versions[0], style: bold}}
	default:
		statusLine = line{{text: "o " + a.tr("未安装", "not installed"), style: muted}}
	}
	versionLine := line{}
	if info.Installed {
		versionLine = line{{text: a.tr("版本  ", "Versions  "), style: muted}, {text: strings.Join(info.Versions, ", ")}}
	} else {
		versionLine = line{{text: a.tr("尚无可用版本。", "No installed version."), style: muted}}
	}
	var hint line
	if active != nil && active.Core == coreType {
		hint = line{{text: a.tr("s 切换配置 - x 停止 - r 重启", "s switch - x stop - r restart"), style: muted}}
	} else if info.Installed {
		hint = line{{text: a.tr("s 选择配置并启动", "s choose a profile to start"), style: muted}}
	} else {
		hint = line{{text: a.tr("i 安装官方发布版本", "i install an official release"), style: muted}}
	}
	return boxLines(w, string(coreType), []line{statusLine, versionLine, hint}, cBorder, cTitle)
}

// ---------- modal dialogs ----------

func (a *app) renderModal(w, h int) []line {
	mw := w - 2
	if mw > 72 {
		mw = 72
	}
	if mw < 20 {
		mw = w
	}
	var box []line
	m := a.modal
	switch m.kind {
	case "add_url", "import", "install", "dns", "search":
		box = a.formModal(mw, m)
	case "picker":
		box = a.pickerModal(mw, h, m)
	case "confirm":
		box = a.confirmModal(mw, m)
	case "message":
		box = a.messageModal(mw, m)
	case "detail":
		box = a.detailModal(mw, h, m)
	case "help":
		box = a.helpModal(mw, h)
	default:
		box = boxLines(mw, "TermClash", []line{line{{text: "..."}}}, accentOnly, cardTitle)
	}
	out := make([]line, h)
	left := (w - mw) / 2
	if left < 0 {
		left = 0
	}
	top := (h - len(box)) / 2
	if top < 0 {
		top = 0
	}
	if m.kind == "help" {
		// Help has no destructive action: clicking anywhere in the sheet closes it.
		a.addPendingHit("help-close", 0, 0, mw, len(box), func(app *app) {
			app.modal = nil
		})
	}
	for _, hb := range a.pendingHits {
		hb.x += left
		hb.y += top
		a.hitboxes = append(a.hitboxes, hb)
	}
	for i := 0; i < h; i++ {
		out[i] = line{{text: spaces(w)}}
	}
	for i, l := range box {
		row := top + i
		if row < 0 || row >= h {
			continue
		}
		newLine := make(line, 0, len(l)+2)
		if left > 0 {
			newLine = append(newLine, span{text: spaces(left)})
		}
		newLine = append(newLine, padLine(l, mw)...)
		out[row] = padLine(newLine, w)
	}
	return out
}

func (a *app) formModal(mw int, m *modal) []line {
	inner := mw - 4
	if inner < 10 {
		inner = 10
	}
	labelW := 0
	for _, f := range m.fields {
		if w := textutil.Width(f.label); w > labelW {
			labelW = w
		}
	}
	if labelW > 12 {
		labelW = 12
	}
	fieldW := inner - labelW - 4
	if fieldW < 6 {
		fieldW = 6
	}
	formKind := m.kind
	var content []line
	for i := range m.fields {
		f := &m.fields[i]
		focused := i == m.focus
		row := line{}
		if focused {
			row = append(row, span{text: "> ", style: accent})
		} else {
			row = append(row, span{text: "  "})
		}
		row = append(row, span{text: textutil.PadRight(f.label, labelW), style: muted})
		row = append(row, span{text: "  "})
		if f.isToggle {
			row = append(row, span{text: "< ", style: muted})
			valStyle := style{}
			if focused {
				valStyle = accent
			}
			row = append(row, span{text: " " + f.value + " ", style: valStyle})
			row = append(row, span{text: " >", style: muted})
			if focused {
				row = append(row, span{text: a.tr("   </> 切换", "   </> change"), style: muted})
			}
		} else {
			if focused {
				shown := tailFit(f.value+"|", fieldW)
				row = append(row, span{text: shown, style: accentOnly})
			} else {
				shown := textutil.Truncate(f.value, fieldW)
				if shown == "" {
					shown = " "
				}
				row = append(row, span{text: shown})
			}
		}
		rowIndex := len(content)
		content = append(content, row)
		fieldIndex := i
		a.addPendingHit(fmt.Sprintf("form-field-%d", i), 2, 1+rowIndex, inner, 1, func(app *app) {
			if app.modal == nil || app.modal.kind != formKind || fieldIndex >= len(app.modal.fields) {
				return
			}
			app.modal.focus = fieldIndex
			app.modal.err = ""
			field := &app.modal.fields[fieldIndex]
			if field.isToggle && len(field.options) > 0 {
				field.optionIdx = (field.optionIdx + 1) % len(field.options)
				field.value = field.options[field.optionIdx]
			}
		})
	}
	content = append(content, line{})
	if m.err != "" {
		content = append(content, wrapLines("! "+m.err, inner, bad)...)
	} else {
		var hint string
		switch m.kind {
		case "add_url":
			hint = a.tr("支持 http/https 订阅。提交后由 daemon 下载、校验并保存；失败不会留下半成品。", "Accepts http/https subscriptions. The daemon downloads, validates and saves it; failures leave no partial profile.")
		case "import":
			hint = a.tr("客户端只读取所选本地文件；内容经 Unix Socket 交给 daemon，用已安装的目标核心校验。", "The client reads only the chosen local file; the daemon validates it with the installed target core.")
		case "install":
			hint = a.tr("仅安装官方 GitHub 发布物：验证发布摘要与版本输出后才加入内核列表。", "Only official GitHub releases are installed: the release digest and version output are verified first.")
		}
		content = append(content, wrapLines(hint, inner, muted)...)
	}
	content = append(content, line{})
	confirmText := "[ " + a.tr("确认", "Confirm") + " ]"
	cancelText := "[ " + a.tr("取消", "Cancel") + " ]"
	buttonIndex := len(content)
	content = append(content, line{{text: confirmText, style: accent}, {text: "   "}, {text: cancelText, style: muted}})
	a.addPendingHit("form-confirm", 2, 1+buttonIndex, textutil.Width(confirmText), 1, func(app *app) {
		if app.modal != nil && app.modal.kind == formKind {
			app.submitForm()
		}
	})
	a.addPendingHit("form-cancel", 2+textutil.Width(confirmText)+3, 1+buttonIndex, textutil.Width(cancelText), 1, func(app *app) {
		app.modal = nil
	})
	actionHint := a.tr("Tab 下一项 - Enter 确认 - Esc 取消", "Tab next - Enter submit - Esc cancel")
	content = append(content, line{{text: actionHint, style: muted}})
	border := accentOnly
	if m.kind == "install" {
		border = accentOnly
	}
	return boxLines(mw, m.title, content, border, accent)
}

func (a *app) pickerModal(mw, h int, m *modal) []line {
	inner := mw - 4
	if inner < 10 {
		inner = 10
	}
	visible := len(m.items)
	maxVisible := h - 9
	if maxVisible < 3 {
		maxVisible = 3
	}
	if visible > maxVisible {
		visible = maxVisible
	}
	start := m.selected - visible/2
	if start < 0 {
		start = 0
	}
	if start > len(m.items)-visible {
		start = len(m.items) - visible
	}
	var content []line
	for i := start; i < start+visible; i++ {
		item := m.items[i]
		label := "> " + item.label
		if i != m.selected {
			label = "  " + item.label
		}
		label = textutil.PadRight(label, inner)
		rowIndex := len(content)
		if i == m.selected {
			content = append(content, line{{text: label, style: selected}})
		} else {
			content = append(content, line{{text: label}})
		}
		itemIndex := i
		a.addPendingHit(fmt.Sprintf("picker-item-%d", i), 2, 1+rowIndex, inner, 1, func(app *app) {
			if app.modal == nil || app.modal.kind != "picker" || itemIndex < 0 || itemIndex >= len(app.modal.items) {
				return
			}
			// A single click only moves the highlight; confirm with the
			// explicit button or Enter so a click on the already-highlighted
			// default item cannot trigger an action accidentally.
			app.modal.selected = itemIndex
			app.modal.buttonFocus = 0
		})
	}
	content = append(content, line{})
	if m.selected >= 0 && m.selected < len(m.items) {
		content = append(content, wrapLines("> "+m.items[m.selected].label, inner, muted)...)
		content = append(content, line{})
	}
	hint := a.tr("^v 选择 - Enter 确认 - Esc 取消", "^v select - Enter confirm - Esc cancel")
	if m.action == "restore_backup" {
		hint = a.tr("^v 选择 - Enter 校验并恢复 - Esc 取消", "^v select - Enter validate and restore - Esc cancel")
	}
	confirmText := "[ " + a.tr("确认", "Confirm") + " ]"
	cancelText := "[ " + a.tr("取消", "Cancel") + " ]"
	confirmStyle, cancelStyle := accent, muted
	if m.buttonFocus == 0 {
		confirmStyle = selected
	} else {
		cancelStyle = selected
	}
	buttonIndex := len(content)
	content = append(content, line{{text: confirmText, style: confirmStyle}, {text: "   "}, {text: cancelText, style: cancelStyle}})
	a.addPendingHit("picker-confirm", 2, 1+buttonIndex, textutil.Width(confirmText), 1, func(app *app) {
		if app.modal != nil && app.modal.kind == "picker" {
			app.modal.buttonFocus = 0
			app.handlePickerKey(keyEvent{kind: keyEnter})
		}
	})
	a.addPendingHit("picker-cancel", 2+textutil.Width(confirmText)+3, 1+buttonIndex, textutil.Width(cancelText), 1, func(app *app) {
		app.modal = nil
	})
	content = append(content, line{{text: hint, style: muted}})
	return boxLines(mw, m.title, content, accentOnly, accent)
}

func (a *app) confirmModal(mw int, m *modal) []line {
	inner := mw - 4
	if inner < 10 {
		inner = 10
	}
	border, titleStyle := warn, warn
	if m.action == "delete_profile" {
		border, titleStyle = bad, bad
	}
	content := wrapLines(m.message, inner, style{})
	content = append(content, line{})
	confirmText := "[ " + a.tr("确认", "Confirm") + " ]"
	cancelText := "[ " + a.tr("取消", "Cancel") + " ]"
	confirmStyle, cancelStyle := border, muted
	if m.buttonFocus == 0 {
		confirmStyle = selected
	} else {
		cancelStyle = selected
	}
	buttonIndex := len(content)
	content = append(content, line{{text: confirmText, style: confirmStyle}, {text: "   "}, {text: cancelText, style: cancelStyle}})
	a.addPendingHit("confirm-yes", 2, 1+buttonIndex, textutil.Width(confirmText), 1, func(app *app) {
		if app.modal != nil && app.modal.kind == "confirm" {
			app.modal.buttonFocus = 0
			app.handleConfirmKey(keyEvent{kind: keyEnter})
		}
	})
	a.addPendingHit("confirm-no", 2+textutil.Width(confirmText)+3, 1+buttonIndex, textutil.Width(cancelText), 1, func(app *app) {
		app.modal = nil
	})
	content = append(content, line{{text: a.tr("Enter / y 确认   -   Esc / n 取消", "Enter / y confirm   -   Esc / n cancel"), style: muted}})
	return boxLines(mw, m.title, content, border, titleStyle)
}

func (a *app) messageModal(mw int, m *modal) []line {
	inner := mw - 4
	if inner < 10 {
		inner = 10
	}
	var content []line
	for _, raw := range strings.Split(m.message, "\n") {
		if strings.TrimSpace(raw) == "" {
			content = append(content, line{})
			continue
		}
		content = append(content, wrapLines(raw, inner, style{})...)
	}
	content = append(content, line{})
	closeText := "[ " + a.tr("关闭", "Close") + " ]"
	buttonIndex := len(content)
	content = append(content, line{{text: closeText, style: selected}})
	a.addPendingHit("message-close", 2, 1+buttonIndex, textutil.Width(closeText), 1, func(app *app) {
		app.modal = nil
	})
	content = append(content, line{{text: a.tr("Enter / Esc 关闭", "Enter / Esc close"), style: muted}})
	return boxLines(mw, m.title, content, bad, bad)
}

func (a *app) detailModal(mw, h int, m *modal) []line {
	inner := mw - 4
	if inner < 10 {
		inner = 10
	}
	content := wrapLines(m.message, inner, style{})
	maxContent := h - 6
	if maxContent < 1 {
		maxContent = 1
	}
	if len(content) > maxContent {
		content = content[:maxContent]
		content[maxContent-1] = line{{text: "...", style: muted}}
	}
	content = append(content, line{})
	closeText := "[ " + a.tr("关闭", "Close") + " ]"
	buttonIndex := len(content)
	content = append(content, line{{text: closeText, style: selected}})
	a.addPendingHit("detail-close", 2, 1+buttonIndex, textutil.Width(closeText), 1, func(app *app) {
		app.modal = nil
	})
	content = append(content, line{{text: a.tr("Enter / Esc 关闭", "Enter / Esc close"), style: muted}})
	return boxLines(mw, m.title, content, accentOnly, cardTitle)
}

func (a *app) helpModal(mw, h int) []line {
	inner := mw - 4
	if inner < 10 {
		inner = 10
	}
	var content []line
	items := []struct{ zh, en string }{
		{"全局  l 语言（会记住）- ? 帮助 - q 退出 - Ctrl+C 退出 - 鼠标可点侧栏/卡片/按钮", "Global  l language (saved) - ? help - q quit - Ctrl+C quit - mouse clicks sidebar/cards/buttons"},
		{"导航  1-9 / Tab 切页 - ^v 选择 - <> 选项/按钮 - Enter 确认 - Esc/q 关闭", "Nav  1-9 / Tab pages - ^v select - <> options/buttons - Enter confirm - Esc/q close"},
		{"总览  <>/^v 选控件 - Enter/空格 激活 - 电源键直接启停不确认 - s 选配置 - x 停止 - r 重启", "Overview  <>/^v controls - Enter/Space activate - power toggles directly without confirm - s profile - x stop - r restart"},
		{"配置  a 订阅 - i 导入 - u 更新 - v 校验 - t 自动更新 - b 备份 - d 删除；工具页 7：<> 配置 - ^v 备份 - Enter 恢复", "Profiles  a add URL - i import - u update - v validate - t auto - b backups - d delete; Tools 7: <> profile - ^v backup - Enter restore"},
		{"代理  <> 策略组 - ^v 节点 - Enter 切换（仅可手动选择组）- t 单节点测延迟 - T 全量测所有策略组并按延迟升序排列", "Proxies  <> group - ^v node - Enter select (manual groups only) - t single latency - T test all groups and sort by latency"},
		{"请求 Enter 详情 · d DNS · 8 诊断/规则 · 9 日志 · h/w/m 历史", "Enter details · d DNS · 8 diagnostics/rules · 9 logs · h/w/m history"},
		{"内核  ^v 核心 - s/Enter 选配置 - i 安装 - x 停止 - r 重启", "Cores  ^v core - s/Enter profile - i install - x stop - r restart"},
		{"编辑  TUI 不内嵌编辑器：退出后运行 termclash profile edit <id>。", "Editing  The TUI embeds no editor: quit and run termclash profile edit <id>."},
		{"边界  仅显示真实能力与核心 API 真实数据；没有历史/DNS/日志/规则数据时不伪造。", "Scope  Real capabilities and real core-API data only; missing history, DNS, logs or rules are never faked."},
		{"致谢  TUI 信息架构参考 FlClash；本实现与素材独立，未复用其 GPL 代码。", "Credit  TUI information architecture inspired by FlClash; this implementation and assets are independent (no GPL code reused)."},
	}
	for _, it := range items {
		// Bold the short leading label.
		raw := a.tr(it.zh, it.en)
		label, rest, found := strings.Cut(raw, "  ")
		if found {
			for _, l := range wrapLines(rest, inner-textutil.Width(label)-2, style{}) {
				row := line{{text: label + "  ", style: accentOnly}}
				row = append(row, l...)
				content = append(content, row)
			}
		} else {
			content = append(content, wrapLines(raw, inner, style{})...)
		}
	}
	// If the terminal is short, keep the first screenful but always leave the
	// closing hint visible in the last content line.
	maxContent := h - 2
	if maxContent < 1 {
		maxContent = 1
	}
	if len(content)+1 > maxContent {
		content = content[:maxContent-1]
	}
	content = append(content, line{{text: a.tr("按任意键或点击关闭帮助", "Press any key or click to close help"), style: muted}})
	return boxLines(mw, a.tr("帮助 - 快捷键", "Help - keys"), content, accentOnly, accent)
}

// ---------- formatting helpers ----------

func shortDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd%02dh", int(d.Hours())/24, int(d.Hours())%24)
}

func formatShortTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "never"
	}
	return t.Local().Format("01-02 15:04")
}
