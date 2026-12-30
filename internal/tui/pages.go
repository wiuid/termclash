package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/textutil"
)

func noActiveBody(w int, title, text string) []line {
	inner := maxInt(10, w-4)
	content := wrapLines(text, inner, muted)
	return append(boxLines(w, title, content, cardBorder, cardTitle), line{})
}

func (a *app) connectionTarget(c model.Connection) string {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		host = strings.TrimSpace(c.DestinationIP)
	}
	if host == "" {
		host = "-"
	}
	if c.DestinationPort > 0 {
		return fmt.Sprintf("%s:%d", host, c.DestinationPort)
	}
	return host
}

func connectionExit(c model.Connection) string {
	for _, chain := range c.Chains {
		if s := strings.TrimSpace(chain); s != "" {
			return s
		}
	}
	return ""
}

// connectionLines renders a compact two-line FlClash-style request item: a
// target + traffic first line and route/rule/age second line.
func (a *app) connectionLines(c model.Connection, isSelected bool, w int) (line, line) {
	right := fmt.Sprintf("v %s  ^ %s", humanBytes(c.Download), humanBytes(c.Upload))
	prefix := "  "
	if isSelected {
		prefix = "> "
	}
	leftBudget := w - 4 - textutil.Width(right) - 2
	if leftBudget < 8 {
		leftBudget = 8
	}
	target := textutil.Truncate(a.connectionTarget(c), leftBudget)
	var first line
	if isSelected {
		plain := prefix + "+ " + textutil.PadRight(target, leftBudget) + "  " + right
		first = line{{text: textutil.PadRight(plain, w), style: selected}}
	} else {
		gap := w - 4 - textutil.Width(target) - textutil.Width(right)
		if gap < 1 {
			gap = 1
		}
		first = line{
			{text: prefix},
			{text: "+ ", style: good},
			{text: target},
			{text: spaces(gap)},
			{text: right, style: muted},
		}
	}
	var parts []string
	if c.Network != "" {
		parts = append(parts, c.Network)
	}
	if c.Type != "" && c.Type != c.Network {
		parts = append(parts, c.Type)
	}
	if exit := connectionExit(c); exit != "" {
		parts = append(parts, a.tr("出口 ", "exit ")+exit)
	}
	if c.Rule != "" {
		rule := c.Rule
		if c.RulePayload != "" {
			rule += " " + c.RulePayload
		}
		parts = append(parts, rule)
	}
	if !c.Start.IsZero() {
		parts = append(parts, shortDuration(a.now().Sub(c.Start)))
	}
	if c.Process != "" {
		parts = append(parts, c.Process)
	}
	secondText := strings.Join(parts, " - ")
	if secondText == "" {
		secondText = "-"
	}
	second := line{{text: "   " + textutil.Truncate(secondText, w-3), style: muted}}
	return first, second
}

func (a *app) requestsBody(w, h int) []line {
	title := a.tr("活动连接", "Active connections")
	if a.status == nil || a.status.Active == nil {
		return noActiveBody(w, title, a.tr("没有运行中的核心。连接列表来自当前核心的本地 /connections API；请先选择配置并启动核心。", "No core is running. The connection list comes from the active core's local /connections API; start a profile first."))
	}
	snap := a.connections
	if snap == nil {
		msg := a.tr("正在从当前核心读取连接数据...", "Reading connection data from the active core...")
		st := muted
		if a.connectionsErr != "" {
			msg = a.connectionsErr
			st = bad
		}
		inner := maxInt(10, w-4)
		return append(boxLines(w, title, wrapLines(msg, inner, st), cardBorder, cardTitle), line{})
	}

	lines := make([]line, 0, h)
	// Three FlClash-style summary cards: active count and cumulative traffic.
	values := []string{fmt.Sprintf("%d", len(snap.Connections)), humanBytes(snap.DownloadTotal), humanBytes(snap.UploadTotal)}
	titles := []string{a.tr("活动连接", "Active"), a.tr("累计下载", "Downloaded"), a.tr("累计上传", "Uploaded")}
	gap := 2
	bw := (w - gap*2) / 3
	widths := []int{bw, bw, bw}
	widths[1] += w - (bw*3 + gap*2)
	boxes := make([][]line, 3)
	for i := 0; i < 3; i++ {
		boxes[i] = boxLines(widths[i], titles[i], []line{line{{text: values[i], style: bold}}}, cardBorder, cardTitle)
	}
	for r := 0; r < 3; r++ {
		row := make(line, 0, 8)
		for i := 0; i < 3; i++ {
			row = append(row, padLine(boxes[i][r], widths[i])...)
			if i < 2 {
				row = append(row, span{text: spaces(gap)})
			}
		}
		lines = append(lines, row)
	}
	lines = append(lines, line{})
	// A small "connection / DNS" sub-tab bar echoes FlClash's Requests sheet.
	lines = append(lines, line{
		{text: " " + a.tr("连接", "Connections") + " ", style: selected},
		{text: "    " + a.tr("DNS（当前未接入）", "DNS (not available yet)"), style: muted},
	})
	lines = append(lines, line{})
	if len(snap.Connections) == 0 {
		lines = append(lines, boxLines(w, title, []line{line{{text: a.tr("当前没有活动连接。", "No active connections."), style: muted}}}, cardBorder, cardTitle)...)
		return lines
	}
	lines = append(lines, line{{text: "  " + a.tr("目标 / 流量", "TARGET / TRAFFIC"), style: muted}})
	visibleRows := (h - len(lines)) / 2
	if visibleRows < 1 {
		visibleRows = 1
	}
	if a.connIdx >= len(snap.Connections) {
		a.connIdx = len(snap.Connections) - 1
	}
	if a.connIdx < a.connOffset {
		a.connOffset = a.connIdx
	}
	if a.connIdx >= a.connOffset+visibleRows {
		a.connOffset = a.connIdx - visibleRows + 1
	}
	if a.connOffset > len(snap.Connections)-visibleRows {
		a.connOffset = maxInt(0, len(snap.Connections)-visibleRows)
	}
	end := a.connOffset + visibleRows
	if end > len(snap.Connections) {
		end = len(snap.Connections)
	}
	for i := a.connOffset; i < end; i++ {
		top := len(lines)
		first, second := a.connectionLines(snap.Connections[i], i == a.connIdx, w)
		lines = append(lines, first, second)
		index := i
		a.addHitbox(fmt.Sprintf("conn-%d", i), a.frameX, 1+top, w, 2, func(app *app) {
			if app.connections != nil && index >= 0 && index < len(app.connections.Connections) {
				app.connIdx = index
			}
		})
	}
	return lines
}

type trafficEntry struct {
	name  string
	bytes int64
}

func aggregateConnections(snap *model.ConnectionSnapshot, byHost bool) []trafficEntry {
	if snap == nil {
		return nil
	}
	sum := map[string]int64{}
	name := func(c model.Connection) string {
		if byHost {
			h := strings.TrimSpace(c.Host)
			if h == "" {
				h = strings.TrimSpace(c.DestinationIP)
			}
			if h == "" {
				h = "-"
			}
			return h
		}
		if exit := connectionExit(c); exit != "" {
			return exit
		}
		return "-"
	}
	for _, c := range snap.Connections {
		sum[name(c)] += c.Upload + c.Download
	}
	out := make([]trafficEntry, 0, len(sum))
	for n, b := range sum {
		out = append(out, trafficEntry{name: n, bytes: b})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].bytes == out[j].bytes {
			return out[i].name < out[j].name
		}
		return out[i].bytes > out[j].bytes
	})
	return out
}

func (a *app) trafficBarLines(entries []trafficEntry, width int) []line {
	if len(entries) == 0 {
		return wrapLines(a.tr("当前没有活动连接可统计。", "No active connections to aggregate."), width, muted)
	}
	if width < 10 {
		width = 10
	}
	maxEntries := 4
	if len(entries) < maxEntries {
		maxEntries = len(entries)
	}
	maxBytes := entries[0].bytes
	if maxBytes <= 0 {
		maxBytes = 1
	}
	var out []line
	for i := 0; i < maxEntries; i++ {
		e := entries[i]
		sizeText := humanBytes(e.bytes)
		name := textutil.Truncate(e.name, maxInt(4, width-textutil.Width(sizeText)-2))
		rw := textutil.Width(sizeText)
		gapW := width - textutil.Width(name) - rw
		if gapW < 1 {
			gapW = 1
		}
		out = append(out, line{{text: name}, {text: spaces(gapW)}, {text: sizeText, style: muted}})
		filled := int(int64(width) * e.bytes / maxBytes)
		if filled < 1 && e.bytes > 0 {
			filled = 1
		}
		if filled > width {
			filled = width
		}
		out = append(out, line{{text: strings.Repeat("#", filled), style: accentOnly}, {text: strings.Repeat("-", width-filled), style: muted}})
	}
	return out
}

func (a *app) trafficBody(w, h int) []line {
	title := a.tr("流量统计", "Traffic")
	if a.status == nil || a.status.Active == nil {
		return noActiveBody(w, title, a.tr("没有运行中的核心。流量统计来自当前核心的 /connections 快照；请先启动一个配置。", "No core is running. Traffic statistics come from the active core's /connections snapshot; start a profile first."))
	}
	snap := a.connections
	if snap == nil {
		msg := a.tr("正在从当前核心读取流量与连接数据...", "Reading traffic and connection data from the active core...")
		st := muted
		if a.connectionsErr != "" {
			msg = a.connectionsErr
			st = bad
		}
		return append(boxLines(w, title, wrapLines(msg, maxInt(10, w-4), st), cardBorder, cardTitle), line{})
	}
	lines := make([]line, 0, h)
	big := line{
		{text: "v " + a.tr("累计下载  ", "Downloaded  "), style: muted},
		{text: humanBytes(snap.DownloadTotal), style: bold},
		{text: "     ^ " + a.tr("累计上传  ", "Uploaded  "), style: muted},
		{text: humanBytes(snap.UploadTotal), style: bold},
	}
	sub := line{{text: fmt.Sprintf(a.tr("%d 个活动连接  -  自当前核心启动以来累计  -  分类统计仅含活动连接", "%d active connections  -  totals since this core started  -  breakdown only covers active connections"), len(snap.Connections)), style: muted}}
	lines = append(lines, boxLines(w, title, []line{big, sub}, accentOnly, cardTitle)...)
	lines = append(lines, line{})
	hosts := aggregateConnections(snap, true)
	exits := aggregateConnections(snap, false)
	gap := 2
	lw := (w - gap) / 2
	rw := w - gap - lw
	innerL := maxInt(10, lw-4)
	innerR := maxInt(10, rw-4)
	lines = append(lines, twoBoxes(w,
		a.tr("活动连接 - 按目标", "Active - by target"), a.trafficBarLines(hosts, innerL), cardBorder, cardTitle,
		a.tr("活动连接 - 按出口", "Active - by exit"), a.trafficBarLines(exits, innerR), cardBorder, cardTitle)...)
	return lines
}

func (a *app) toolsBody(w, h int) []line {
	title := a.tr("备份与恢复", "Backup & restore")
	inner := maxInt(10, w-4)
	if len(a.profiles) == 0 {
		return noActiveBody(w, title, a.tr("还没有配置，因此没有可备份或恢复的本地配置。请先在'配置'页添加订阅或导入文件。", "No profiles yet, so there is nothing local to back up or restore. Add a subscription or import a file on Profiles first."))
	}
	a.profileIdx = clampInt(a.profileIdx, 0, len(a.profiles)-1)
	p := a.profiles[a.profileIdx]
	lines := make([]line, 0, h)
	head := line{{text: a.tr("配置  ", "Profile  "), style: muted}, {text: p.Name + "  -  " + string(p.CoreType) + "  -  " + p.ID}}
	lines = append(lines, boxLines(w, a.tr("本地备份", "Local backups"), []line{head}, accentOnly, cardTitle)...)
	lines = append(lines, line{})

	maxRows := h - 12 // top box(4)+blank+list(rows+2)+blank+remote(4)
	if maxRows < 1 {
		maxRows = 1
	}
	matches := a.backupsFor == p.ID
	var listContent []line
	visibleCount := 0
	start := 0
	switch {
	case !matches:
		listContent = wrapLines(a.tr("正在读取该配置的备份...", "Loading backups for this profile..."), inner, muted)
	case a.backupsErr != "":
		listContent = wrapLines(a.backupsErr, inner, bad)
	case len(a.backups) == 0:
		listContent = wrapLines(a.tr("还没有备份。更新、编辑或恢复配置时，TermClash 会自动保存旧版本。", "No backups yet. TermClash saves the previous version before every update, edit or restore."), inner, muted)
	default:
		visibleCount = maxRows
		if visibleCount > len(a.backups) {
			visibleCount = len(a.backups)
		}
		a.backupIdx = clampInt(a.backupIdx, 0, len(a.backups)-1)
		if a.backupIdx < a.backupOffset {
			a.backupOffset = a.backupIdx
		}
		if a.backupIdx >= a.backupOffset+visibleCount {
			a.backupOffset = a.backupIdx - visibleCount + 1
		}
		if a.backupOffset > len(a.backups)-visibleCount {
			a.backupOffset = maxInt(0, len(a.backups)-visibleCount)
		}
		start = a.backupOffset
		for i := start; i < start+visibleCount; i++ {
			b := a.backups[i]
			label := fmt.Sprintf("%s  -  %s  -  %s", b.CreatedAt.Local().Format("2006-01-02 15:04"), humanBytes(b.Size), b.ID)
			if i == a.backupIdx {
				label = "> " + label
			} else {
				label = "  " + label
			}
			label = textutil.PadRight(label, inner)
			if i == a.backupIdx {
				listContent = append(listContent, line{{text: label, style: selected}})
			} else {
				listContent = append(listContent, line{{text: label}})
			}
		}
	}
	listTop := len(lines) // body line index of this box's top border
	listBox := boxLines(w, a.tr("本地备份历史", "Local backup history"), listContent, cardBorder, cardTitle)
	lines = append(lines, listBox...)
	lines = append(lines, line{})
	if visibleCount > 0 && matches {
		for j := 0; j < visibleCount; j++ {
			index := start + j
			a.addHitbox(fmt.Sprintf("tool-backup-%d", index), a.frameX, 1+listTop+1+j, w, 1, func(app *app) {
				if index >= 0 && index < len(app.backups) {
					app.backupIdx = index
				}
			})
		}
	}
	remote := wrapLines(a.tr("远程备份（WebDAV）尚未接入；仅支持本机备份，恢复前会先校验。", "Remote backup (WebDAV) is not implemented; local restore validates first."), inner, muted)
	lines = append(lines, boxLines(w, a.tr("远程备份", "Remote backup"), remote, cardBorder, cardTitle)...)
	return lines
}
