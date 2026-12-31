package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/profile"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/safety"
)

func (a *app) handleKey(k keyEvent) {
	if k.kind == keyMouse {
		a.handleMouse(k)
		return
	}
	if k.kind == keyCtrlC {
		a.quit = true
		return
	}
	if a.modal != nil {
		a.handleModalKey(k)
		return
	}
	if k.kind == keyRune && k.r == 'q' {
		a.quit = true
		return
	}
	if a.busy {
		if k.kind == keyEsc && a.cancelTest != nil {
			a.cancelTest()
		}
		return
	}
	if k.kind == keyRune {
		switch k.r {
		case 'l':
			a.toggleLang()
			return
		case '?':
			a.modal = &modal{kind: "help"}
			return
		}
		if k.r >= '1' && k.r <= rune('0'+tabCount) {
			a.switchTab(int(k.r - '1'))
			return
		}
	}
	if k.kind == keyTab {
		a.switchTab((a.tab + 1) % tabCount)
		return
	}
	if k.kind == keyBackTab {
		a.switchTab((a.tab + tabCount - 1) % tabCount)
		return
	}
	switch a.tab {
	case tabDashboard:
		a.handleDashboardKey(k)
	case tabProfiles:
		a.handleProfilesKey(k)
	case tabProxies:
		a.handleProxiesKey(k)
	case tabCores:
		a.handleCoresKey(k)
	case tabRequests:
		a.handleRequestsKey(k)
	case tabTraffic:
		a.handleTrafficKey(k)
	case tabInspect, tabLogs:
		a.reportKey(k)
	case tabTools:
		a.handleToolsKey(k)
	}
}

func (a *app) selectedCore() model.CoreType {
	if a.status != nil && a.coreIdx >= 0 && a.coreIdx < len(a.status.Cores) {
		return a.status.Cores[a.coreIdx].Core
	}
	if a.coreIdx >= 0 && a.coreIdx < len(model.SupportedCores) {
		return model.SupportedCores[a.coreIdx]
	}
	return model.CoreMihomo
}

func (a *app) activeCoreOrDefault() model.CoreType {
	if a.status != nil && a.status.Active != nil {
		return a.status.Active.Core
	}
	return a.selectedCore()
}

func (a *app) promptApply(id string) {
	a.openConfirmWithTarget("reload", id, a.tr("立即应用已保存配置？连接会短暂中断，取消可稍后按 a 应用。", "Apply saved changes now? Connections will be interrupted. Cancel to apply later with a."))
}
func (a *app) handleDashboardKey(k keyEvent) {
	controls := a.dashboardControls()
	if len(controls) == 0 {
		return
	}
	a.dashFocus = clampInt(a.dashFocus, 0, len(controls)-1)
	switch k.kind {
	case keyLeft, keyUp:
		a.dashFocus = (a.dashFocus - 1 + len(controls)) % len(controls)
		return
	case keyRight, keyDown:
		a.dashFocus = (a.dashFocus + 1) % len(controls)
		return
	case keyEnter:
		a.activateDashboardControl(controls[a.dashFocus])
		return
	case keyRune:
		switch k.r {
		case ' ':
			a.activateDashboardControl(controls[a.dashFocus])
		case 's', 'S':
			a.openCorePicker(a.activeCoreOrDefault())
		case 'n', 'N':
			if a.status == nil || a.status.Active == nil {
				return
			}
			active := a.status.Active
			if k.r == 'N' && active.TrialUntil != 0 {
				a.openConfirmWithTarget("tun", "confirm", a.tr("已验证远程连接？确认后不再自动回滚。", "Verified remote access? Confirmation cancels automatic rollback."))
			} else if active.ManagedTUN {
				a.openConfirmWithTarget("tun", "off", a.tr("关闭 TUN，恢复原运行配置？", "Disable TUN and restore previous runtime?"))
			} else if k.r == 'n' {
				a.openConfirmWithTarget("tun", "on", a.tr("试开 TUN，不修改默认路由。会中断连接，60 秒内按 N 确认，否则自动恢复。", "Try TUN without automatic routes? Connections will drop. Confirm with N within 60s or it reverts."))
			}
		case 'a', 'A':
			if a.status != nil && a.status.Active != nil {
				a.promptApply(a.status.Active.ProfileID)
			}
		case 'x', 'X':
			a.stopCoreDirect()
		case 'r', 'R':
			a.restartCoreDirect()
		}
	}
}

func (a *app) stopCoreDirect() {
	if a.busy {
		return
	}
	if a.status == nil || a.status.Active == nil {
		a.setNotice(a.tr("当前没有运行中的核心。", "No core is running."), false)
		return
	}
	a.startAction(
		a.tr("正在停止核心...", "Stopping the core..."),
		a.tr("核心已停止；配置和备份保持不变。", "Core stopped; profiles and backups are unchanged."),
		rpc.MethodTimeout(rpc.MethodCoreStop)+10*time.Second,
		func(ctx context.Context) error {
			var result rpc.StopResult
			return a.client.Call(ctx, rpc.MethodCoreStop, nil, &result)
		}, nil)
}

func (a *app) restartCoreDirect() {
	if a.busy {
		return
	}
	if a.status == nil || a.status.Active == nil {
		a.setNotice(a.tr("当前没有运行中的核心。", "No core is running."), false)
		return
	}
	a.startAction(
		a.tr("正在重启核心并等待健康检查...", "Restarting the core and waiting for health..."),
		a.tr("核心已重启并通过健康检查。", "Core restarted and passed its health check."),
		rpc.MethodTimeout(rpc.MethodCoreRestart)+10*time.Second,
		func(ctx context.Context) error {
			var info model.ActiveInfo
			return a.client.Call(ctx, rpc.MethodCoreRestart, nil, &info)
		}, nil)
}

func (a *app) selectedProfile() (model.Profile, bool) {
	if a.profileIdx < 0 || a.profileIdx >= len(a.profiles) {
		return model.Profile{}, false
	}
	return a.profiles[a.profileIdx], true
}

func (a *app) handleProfilesKey(k keyEvent) {
	switch k.kind {
	case keyUp:
		if a.profileIdx > 0 {
			a.profileIdx--
		}
	case keyDown:
		if a.profileIdx < len(a.profiles)-1 {
			a.profileIdx++
		}
	case keyHome:
		a.profileIdx = 0
	case keyEnd:
		if len(a.profiles) > 0 {
			a.profileIdx = len(a.profiles) - 1
		}
	case keyPgUp:
		a.profileIdx = clampInt(a.profileIdx-3, 0, maxInt(0, len(a.profiles)-1))
	case keyPgDn:
		a.profileIdx = clampInt(a.profileIdx+3, 0, maxInt(0, len(a.profiles)-1))
	case keyRune:
		switch k.r {
		case 'a', 'A':
			a.openAddURLForm()
		case 'i', 'I':
			a.openImportForm()
		case 'u', 'U':
			p, ok := a.selectedProfile()
			if !ok {
				a.setNotice(a.tr("还没有配置。按 a 添加订阅，或按 i 导入文件。", "No profiles yet. Press a to add a subscription or i to import a file."), false)
				return
			}
			if p.SourceType != model.SourceURL {
				a.setNotice(a.tr("本地配置没有订阅地址，不能在线更新；可按 v 重新校验。", "A local profile has no subscription URL; press v to validate it instead."), true)
				return
			}
			id := p.ID
			a.startAction(a.tr("正在更新并校验订阅...", "Updating and validating subscription..."), a.tr("订阅已更新；新配置已校验并原子替换。", "Subscription updated, validated and swapped atomically."), rpc.MethodTimeout(rpc.MethodProfileUpdate)+5*time.Second,
				func(ctx context.Context) error {
					var updated model.Profile
					return a.client.Call(ctx, rpc.MethodProfileUpdate, rpc.IDParams{ID: id}, &updated)
				}, func(app *app) {
					if app.status != nil && app.status.Active != nil && app.status.Active.ProfileID == id {
						app.promptApply(id)
					}
				})
		case 'v', 'V':
			p, ok := a.selectedProfile()
			if !ok {
				a.setNotice(a.tr("先选择一个配置。", "Select a profile first."), false)
				return
			}
			id := p.ID
			a.startAction(a.tr("正在使用目标核心校验配置...", "Validating with the target core..."), a.tr("配置校验通过。", "Configuration is valid."), rpc.MethodTimeout(rpc.MethodProfileValidate)+5*time.Second,
				func(ctx context.Context) error {
					var checked model.Profile
					return a.client.Call(ctx, rpc.MethodProfileValidate, rpc.IDParams{ID: id}, &checked)
				}, nil)
		case 'b', 'B':
			p, ok := a.selectedProfile()
			if !ok {
				return
			}
			id := p.ID
			var backups []model.Backup
			a.startAction(a.tr("正在读取备份...", "Loading backups..."), "", 30*time.Second,
				func(ctx context.Context) error {
					return a.client.Call(ctx, rpc.MethodProfileBackups, rpc.IDParams{ID: id}, &backups)
				}, func(a *app) {
					if len(backups) == 0 {
						a.setNotice(a.tr("还没有备份；每次更新、编辑或恢复前会自动保存旧版本。", "No backups yet. Every update, edit or restore saves the previous version first."), false)
						return
					}
					items := make([]pickerItem, 0, len(backups))
					for _, b := range backups {
						items = append(items, pickerItem{
							label: fmt.Sprintf("%s  -  %s  -  %s", b.CreatedAt.Local().Format("2006-01-02 15:04"), humanBytes(b.Size), b.ID),
							value: b.ID,
						})
					}
					a.modal = &modal{kind: "picker", title: a.tr("恢复历史版本", "Restore a backup"), items: items, action: "restore_backup", targetID: id}
				})
		case 'd', 'D':
			p, ok := a.selectedProfile()
			if !ok {
				return
			}
			a.openConfirmWithTarget("delete_profile", p.ID, fmt.Sprintf(a.tr("确定删除配置'%s'（%s）吗？该配置的历史备份也会一并删除。", "Delete profile %q (%s)? Its backups will also be removed."), p.Name, p.ID))
		case 't', 'T':
			p, ok := a.selectedProfile()
			if !ok {
				return
			}
			if p.SourceType != model.SourceURL {
				a.setNotice(a.tr("只有 URL 订阅支持自动更新。", "Only URL subscriptions can update automatically."), true)
				return
			}
			id, enable := p.ID, !p.AutoUpdate
			label := a.tr("正在关闭自动更新...", "Disabling automatic updates...")
			success := a.tr("已关闭该订阅的自动更新。", "Automatic updates disabled for this subscription.")
			if enable {
				label = a.tr("正在开启自动更新...", "Enabling automatic updates...")
				success = a.tr("已开启自动更新，将按已保存的间隔定时拉取。", "Automatic updates enabled using the saved interval.")
			}
			a.startAction(label, success, rpc.MethodTimeout(rpc.MethodProfileSetAutoUpdate)+5*time.Second,
				func(ctx context.Context) error {
					var updated model.Profile
					return a.client.Call(ctx, rpc.MethodProfileSetAutoUpdate, rpc.SetAutoUpdateParams{ID: id, Enabled: enable}, &updated)
				}, nil)
		case 'e', 'E':
			p, ok := a.selectedProfile()
			if !ok {
				return
			}
			a.setNotice(fmt.Sprintf(a.tr("请在终端运行：termclash profile edit %s（退出 TUI 后用 $EDITOR 编辑）", "Use the terminal editor: termclash profile edit %s"), p.ID), false)
		case 'r', 'R':
			a.beginRefresh()
		}
	}
}

func (a *app) handleProxiesKey(k keyEvent) {
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		if k.kind == keyRune && (k.r == 's' || k.r == 'S') {
			a.openCorePicker(a.activeCoreOrDefault())
		}
		return
	}
	groups := a.proxy.Groups
	switch k.kind {
	case keyLeft:
		a.groupIdx = maxInt(0, a.groupIdx-1)
		a.nodeIdx = initialProxyNodeIndex(groups[a.groupIdx])
		a.nodeOffset = 0
		a.normalizeSelection()
	case keyRight:
		a.groupIdx = clampInt(a.groupIdx+1, 0, len(groups)-1)
		a.nodeIdx = initialProxyNodeIndex(groups[a.groupIdx])
		a.nodeOffset = 0
		a.normalizeSelection()
	case keyUp:
		if a.nodeIdx > 0 {
			a.nodeIdx--
		}
	case keyDown:
		if a.nodeIdx < len(groups[a.groupIdx].Nodes)-1 {
			a.nodeIdx++
		}
	case keyHome:
		a.nodeIdx = 0
	case keyEnd:
		if n := len(groups[a.groupIdx].Nodes); n > 0 {
			a.nodeIdx = n - 1
		}
	case keyPgUp:
		a.nodeIdx = clampInt(a.nodeIdx-8, 0, maxInt(0, len(groups[a.groupIdx].Nodes)-1))
	case keyPgDn:
		a.nodeIdx = clampInt(a.nodeIdx+8, 0, maxInt(0, len(groups[a.groupIdx].Nodes)-1))
	case keyEsc:
		a.onlyStars = false
		a.query = ""
		a.filterNodes()
	case keyRune:
		switch k.r {
		case '/':
			a.modal = &modal{kind: "search", title: a.tr("过滤节点", "Filter nodes"), fields: []formField{{key: "query", label: a.tr("关键词", "Search"), value: a.query}}}
		case 'f':
			a.toggleStar()
		case 'F':
			a.onlyStars = !a.onlyStars
			a.filterNodes()
		case 'o':
			a.proxySortLatency = !a.proxySortLatency
			a.filterNodes()
		case 'h', 'H':
			a.groupIdx = maxInt(0, a.groupIdx-1)
			a.nodeIdx = initialProxyNodeIndex(groups[a.groupIdx])
			a.nodeOffset = 0
			a.normalizeSelection()
		case 'l', 'L':
			// 'l' is reserved for language switching on every non-modal page.
			return
		case 's', 'S':
			a.openCorePicker(a.activeCoreOrDefault())
		case 't':
			a.testSelectedNode()
		case 'T':
			a.testAllNodes()
		case 'i', 'I':
			a.openSelectedNodeDetail()
		case 'r', 'R':
			a.beginRefresh()
		}
	case keyEnter:
		a.selectSelectedNode()
	}
}

// moveProxyGroup cycles to an adjacent strategy group and resets node focus.
func (a *app) moveProxyGroup(delta int) {
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		return
	}
	next := clampInt(a.groupIdx+delta, 0, len(a.proxy.Groups)-1)
	if next == a.groupIdx {
		return
	}
	a.groupIdx = next
	a.nodeIdx = initialProxyNodeIndex(a.proxy.Groups[a.groupIdx])
	a.nodeOffset = 0
}

func (a *app) testSelectedNode() {
	if a.proxy == nil || a.groupIdx >= len(a.proxy.Groups) {
		return
	}
	g := a.proxy.Groups[a.groupIdx]
	if a.nodeIdx >= len(g.Nodes) {
		return
	}
	node := g.Nodes[a.nodeIdx]
	groupName, nodeName := g.Name, node.Name
	var result rpc.TestResult
	a.startAction(fmt.Sprintf(a.tr("正在测试延迟：%s...", "Testing latency: %s..."), nodeName), "", rpc.MethodTimeout(rpc.MethodProxyTest)+5*time.Second,
		func(ctx context.Context) error {
			return a.client.Call(ctx, rpc.MethodProxyTest, rpc.ProxyTestParams{Group: groupName, Node: nodeName}, &result)
		}, func(a *app) {
			a.setNotice(fmt.Sprintf(a.tr("%s 延迟 %d ms。", "%s latency: %d ms."), nodeName, result.LatencyMS), false)
			if a.proxy != nil && a.groupIdx < len(a.proxy.Groups) {
				for i := range a.proxy.Groups[a.groupIdx].Nodes {
					if a.proxy.Groups[a.groupIdx].Nodes[i].Name == nodeName {
						a.proxy.Groups[a.groupIdx].Nodes[i].Latency = result.LatencyMS
						a.proxy.Groups[a.groupIdx].Nodes[i].Alive = true
						a.proxy.Groups[a.groupIdx].Nodes[i].Status = model.ProxyNodeAlive
					}
				}
				a.sortProxyNodesPreservingSelection()
			}
		})
}

func (a *app) selectSelectedNode() {
	if a.proxy == nil || a.groupIdx >= len(a.proxy.Groups) {
		return
	}
	g := a.proxy.Groups[a.groupIdx]
	if a.nodeIdx >= len(g.Nodes) {
		return
	}
	if !g.Selectable {
		a.setNotice(fmt.Sprintf(a.tr("%s 是 %s 类型策略组，由核心自动选择，不能手动切换。", "%s is a %s group and is selected automatically by the core."), g.Name, g.Type), true)
		return
	}
	groupName, nodeName := g.Name, g.Nodes[a.nodeIdx].Name
	a.startAction(fmt.Sprintf(a.tr("正在切换 %s > %s...", "Switching %s > %s..."), groupName, nodeName),
		fmt.Sprintf(a.tr("已将 %s 切换到 %s。", "Switched %s to %s."), groupName, nodeName), rpc.MethodTimeout(rpc.MethodProxySelect)+5*time.Second,
		func(ctx context.Context) error {
			return a.client.Call(ctx, rpc.MethodProxySelect, rpc.ProxySelectParams{Group: groupName, Node: nodeName}, &rpc.SelectResult{})
		}, nil)
}

func (a *app) handleCoresKey(k keyEvent) {
	coreCount := len(model.SupportedCores)
	if a.status != nil && len(a.status.Cores) > 0 {
		coreCount = len(a.status.Cores)
	}
	switch k.kind {
	case keyUp:
		a.coreIdx = clampInt(a.coreIdx-1, 0, coreCount-1)
	case keyDown:
		a.coreIdx = clampInt(a.coreIdx+1, 0, coreCount-1)
	case keyEnter:
		a.openCorePicker(a.selectedCore())
	case keyRune:
		switch k.r {
		case 's', 'S':
			a.openCorePicker(a.selectedCore())
		case 'i', 'I':
			a.openInstallForm(a.selectedCore())
		case 'x', 'X':
			a.stopCoreDirect()
		case 'r', 'R':
			a.restartCoreDirect()
		case 'g', 'G':
			a.beginRefresh()
		}
	}
}

func (a *app) handleRequestsKey(k keyEvent) {
	n := 0
	if a.connections != nil {
		n = len(a.connections.Connections)
	}
	if k.kind == keyEnter {
		a.connectionDetails()
		return
	}
	if k.kind == keyRune && k.r == 'd' {
		a.queryDNS()
		return
	}
	if k.kind == keyDelete {
		a.closeSelectedConnection()
		return
	}
	switch k.kind {
	case keyUp:
		a.connIdx = clampInt(a.connIdx-1, 0, maxInt(0, n-1))
	case keyDown:
		a.connIdx = clampInt(a.connIdx+1, 0, maxInt(0, n-1))
	case keyPgUp:
		a.connIdx = clampInt(a.connIdx-6, 0, maxInt(0, n-1))
	case keyPgDn:
		a.connIdx = clampInt(a.connIdx+6, 0, maxInt(0, n-1))
	case keyHome:
		a.connIdx = 0
	case keyEnd:
		a.connIdx = maxInt(0, n-1)
	case keyRune:
		switch k.r {
		case 'x', 'X':
			a.closeSelectedConnection()
		case 'r', 'R':
			a.beginRefresh()
		}
	}
}

func (a *app) closeSelectedConnection() {
	if a.connections == nil || len(a.connections.Connections) == 0 {
		a.setNotice(a.tr("当前没有可关闭的活动连接。", "There is no active connection to close."), false)
		return
	}
	a.connIdx = clampInt(a.connIdx, 0, len(a.connections.Connections)-1)
	c := a.connections.Connections[a.connIdx]
	a.openConfirmWithTarget("close_connection", c.ID, fmt.Sprintf(
		a.tr("确定关闭连接 %s 吗？该连接会立即中断。", "Close connection %s? It will be terminated immediately."),
		a.connectionTarget(c)))
}

func (a *app) handleTrafficKey(k keyEvent) {
	if k.kind == keyRune && strings.ContainsRune("hwm", k.r) {
		a.reportKey(k)
		return
	}
	if k.kind == keyRune && (k.r == 'r' || k.r == 'R') {
		a.beginRefresh()
	}
}

func (a *app) switchToolsProfile(delta int) {
	if len(a.profiles) == 0 {
		return
	}
	next := clampInt(a.profileIdx+delta, 0, len(a.profiles)-1)
	if next == a.profileIdx {
		return
	}
	a.profileIdx = next
	a.backupIdx, a.backupOffset = 0, 0
	a.backups = nil
	a.backupsFor = ""
	a.backupsErr = ""
	a.beginRefresh()
}

func (a *app) restoreSelectedBackup() {
	if len(a.profiles) == 0 {
		return
	}
	a.profileIdx = clampInt(a.profileIdx, 0, len(a.profiles)-1)
	p := a.profiles[a.profileIdx]
	if a.backupsFor != p.ID || len(a.backups) == 0 {
		a.setNotice(a.tr("还没有可恢复的本地备份，或备份仍在读取中。", "No local backup is available to restore yet, or backups are still loading."), false)
		return
	}
	a.backupIdx = clampInt(a.backupIdx, 0, len(a.backups)-1)
	b := a.backups[a.backupIdx]
	target := p.ID + "|" + b.ID
	a.openConfirmWithTarget("restore_backup_from_tools", target, fmt.Sprintf(
		a.tr("恢复备份 %s 会在校验后替换配置 %s；当前版本会先自动备份。确定恢复吗？", "Restoring backup %s will replace profile %s after validation; the current version is backed up first. Continue?"),
		b.ID, p.ID))
}

func (a *app) handleToolsKey(k keyEvent) {
	n := 0
	if len(a.profiles) > 0 {
		a.profileIdx = clampInt(a.profileIdx, 0, len(a.profiles)-1)
		if a.backupsFor == a.profiles[a.profileIdx].ID {
			n = len(a.backups)
		}
	}
	switch k.kind {
	case keyLeft:
		a.switchToolsProfile(-1)
	case keyRight:
		a.switchToolsProfile(1)
	case keyUp:
		a.backupIdx = clampInt(a.backupIdx-1, 0, maxInt(0, n-1))
	case keyDown:
		a.backupIdx = clampInt(a.backupIdx+1, 0, maxInt(0, n-1))
	case keyPgUp:
		a.backupIdx = clampInt(a.backupIdx-6, 0, maxInt(0, n-1))
	case keyPgDn:
		a.backupIdx = clampInt(a.backupIdx+6, 0, maxInt(0, n-1))
	case keyHome:
		a.backupIdx = 0
	case keyEnd:
		a.backupIdx = maxInt(0, n-1)
	case keyEnter:
		a.restoreSelectedBackup()
	case keyRune:
		switch k.r {
		case 'r', 'R':
			a.beginRefresh()
		}
	}
}

func (a *app) openAddURLForm() {
	a.modal = &modal{
		kind:  "add_url",
		title: a.tr("添加订阅", "Add subscription"),
		fields: []formField{
			{key: "name", label: a.tr("名称", "Name")},
			{key: "url", label: a.tr("订阅 URL", "URL")},
			{key: "core", label: a.tr("核心", "Core"), isToggle: true, options: []string{"mihomo", "sing-box"}, value: "mihomo"},
		},
	}
}

func (a *app) openImportForm() {
	a.modal = &modal{
		kind:  "import",
		title: a.tr("导入本地配置", "Import local profile"),
		fields: []formField{
			{key: "path", label: a.tr("文件路径", "File path")},
			{key: "name", label: a.tr("名称", "Name")},
			{key: "core", label: a.tr("核心", "Core"), isToggle: true, options: []string{"mihomo", "sing-box"}, value: "mihomo"},
		},
	}
}

func (a *app) openInstallForm(coreType model.CoreType) {
	idx := 0
	if coreType == model.CoreSingBox {
		idx = 1
	}
	a.modal = &modal{
		kind:  "install",
		title: a.tr("安装或更新内核", "Install or update a core"),
		fields: []formField{
			{key: "core", label: a.tr("核心", "Core"), isToggle: true, options: []string{"mihomo", "sing-box"}, optionIdx: idx, value: string(coreType)},
			{key: "version", label: a.tr("版本", "Version"), value: "latest"},
		},
	}
}

func (a *app) openCorePicker(coreType model.CoreType) {
	if a.busy {
		return
	}
	items := make([]pickerItem, 0)
	for _, p := range a.profiles {
		if p.CoreType != coreType {
			continue
		}
		label := fmt.Sprintf("%s  -  %s", p.Name, p.ID)
		if a.status != nil && a.status.Active != nil && a.status.Active.ProfileID == p.ID {
			label = "+ " + label
		}
		items = append(items, pickerItem{label: label, value: p.ID})
	}
	if len(items) == 0 {
		a.setNotice(fmt.Sprintf(a.tr("%s 还没有可用配置；请先在'配置'页添加。", "%s has no profiles yet; add one on the Profiles page first."), coreType), true)
		return
	}
	a.modal = &modal{
		kind:   "picker",
		title:  fmt.Sprintf(a.tr("选择 %s 配置并启动 / 切换", "Choose a %s profile to start or switch to"), coreType),
		items:  items,
		action: "switch_profile",
		core:   coreType,
	}
}

// openConfirm opens a stop/restart/delete confirmation.
func (a *app) openConfirm(action string) {
	a.openConfirmWithTarget(action, "", "")
}

func (a *app) openConfirmWithTarget(action, targetID, customMessage string) {
	if a.busy {
		return
	}
	title := a.tr("请确认", "Confirm")
	message := customMessage
	switch action {
	case "stop":
		title = a.tr("停止核心", "Stop core")
		message = a.tr("停止后所有经代理的流量会立即中断；后台配置不会被删除。确定停止当前核心吗？", "Stopping disconnects traffic through the proxy immediately. Profiles are not deleted. Stop the active core?")
	case "restart":
		title = a.tr("重启核心", "Restart core")
		message = a.tr("将使用已备份的当前运行时配置重启，端口和密钥保持不变；重启期间连接会短暂中断。", "The current runtime is restarted from an exact copy with the same port and secret. Connections are briefly interrupted.")
	case "delete_profile":
		title = a.tr("删除配置", "Delete profile")
	case "close_connection":
		title = a.tr("关闭连接", "Close connection")
	case "restore_backup_from_tools":
		title = a.tr("恢复本地备份", "Restore local backup")
	}
	a.modal = &modal{kind: "confirm", title: title, action: action, targetID: targetID, message: message}
}

func (a *app) handleModalKey(k keyEvent) {
	switch a.modal.kind {
	case "add_url", "import", "install", "dns", "search":
		a.handleFormKey(k)
	case "picker":
		a.handlePickerKey(k)
	case "confirm":
		a.handleConfirmKey(k)
	case "message":
		if k.kind == keyEnter || k.kind == keyEsc || (k.kind == keyRune && k.r == 'q') {
			a.modal = nil
		}
	case "detail":
		if k.kind == keyEnter || k.kind == keyEsc || (k.kind == keyRune && k.r == 'q') {
			a.modal = nil
		}
	case "help":
		a.modal = nil
	}
}

func (a *app) handleFormKey(k keyEvent) {
	m := a.modal
	switch k.kind {
	case keyEsc:
		a.modal = nil
		return
	case keyTab, keyDown:
		m.focus = (m.focus + 1) % len(m.fields)
		m.err = ""
		return
	case keyBackTab, keyUp:
		m.focus = (m.focus - 1 + len(m.fields)) % len(m.fields)
		m.err = ""
		return
	case keyEnter:
		a.submitForm()
		return
	}
	field := &m.fields[m.focus]
	if field.isToggle {
		switch {
		case k.kind == keyLeft:
			field.optionIdx = (field.optionIdx - 1 + len(field.options)) % len(field.options)
			field.value = field.options[field.optionIdx]
		case k.kind == keyRight, k.kind == keyRune && k.r == ' ':
			field.optionIdx = (field.optionIdx + 1) % len(field.options)
			field.value = field.options[field.optionIdx]
		case k.kind == keyHome:
			field.optionIdx = 0
			field.value = field.options[0]
		case k.kind == keyEnd:
			field.optionIdx = len(field.options) - 1
			field.value = field.options[field.optionIdx]
		}
		return
	}
	switch k.kind {
	case keyBackspace:
		if field.value != "" {
			_, size := utf8.DecodeLastRuneInString(field.value)
			field.value = field.value[:len(field.value)-size]
		}
		m.err = ""
	case keyCtrlU:
		field.value = ""
		m.err = ""
	case keyRune:
		if k.r >= 32 && k.r != 127 && utf8.RuneLen(k.r) > 0 && len(field.value) < 4096 {
			field.value += string(k.r)
			m.err = ""
		}
	}
}

func (a *app) submitForm() {
	m := a.modal
	values := make(map[string]string, len(m.fields))
	for _, f := range m.fields {
		values[f.key] = strings.TrimSpace(f.value)
	}
	fail := func(zh, en string) {
		m.err = a.tr(zh, en)
	}
	switch m.kind {
	case "dns":
		if values["domain"] == "" {
			fail("请输入域名", "Domain required")
			return
		}
		a.lookup(values["domain"])
	case "search":
		a.query = values["query"]
		a.modal = nil
		a.filterNodes()
	case "add_url":
		if values["name"] == "" || values["url"] == "" {
			fail("请填写名称和订阅 URL。", "Name and subscription URL are required.")
			return
		}
		c, err := model.ParseCore(values["core"])
		if err != nil {
			fail("请选择有效的核心。", "Choose a valid core.")
			return
		}
		params := rpc.AddURLParams{Name: values["name"], URL: values["url"], Core: string(c)}
		a.modal = nil
		a.startAction(a.tr("正在下载、校验并保存订阅...", "Downloading, validating and saving subscription..."), a.tr("订阅已添加并通过目标核心校验。", "Subscription added and validated by the target core."), rpc.MethodTimeout(rpc.MethodProfileAddURL)+5*time.Second,
			func(ctx context.Context) error {
				var created model.Profile
				return a.client.Call(ctx, rpc.MethodProfileAddURL, params, &created)
			}, nil)
	case "import":
		if values["path"] == "" || values["name"] == "" {
			fail("请填写本地文件路径和配置名称。", "File path and profile name are required.")
			return
		}
		c, err := model.ParseCore(values["core"])
		if err != nil {
			fail("请选择有效的核心。", "Choose a valid core.")
			return
		}
		path, name := values["path"], values["name"]
		a.modal = nil
		a.startAction(a.tr("正在读取并校验本地配置...", "Reading and validating local profile..."), a.tr("本地配置已导入并通过目标核心校验。", "Local profile imported and validated by the target core."), rpc.MethodTimeout(rpc.MethodProfileImport)+5*time.Second,
			func(ctx context.Context) error {
				info, err := os.Stat(path)
				if err != nil {
					return apperr.New(apperr.CodeInvalidArgument, "%s", safety.SafeErr(err))
				}
				if info.IsDir() {
					return apperr.New(apperr.CodeInvalidArgument, "%s is a directory", path)
				}
				if info.Size() > profile.MaxConfigBytes {
					return apperr.New(apperr.CodeInvalidArgument, "configuration exceeds the %d MiB limit", profile.MaxConfigBytes>>20)
				}
				content, err := os.ReadFile(path)
				if err != nil {
					return apperr.New(apperr.CodeInvalidArgument, "%s", safety.SafeErr(err))
				}
				var created model.Profile
				return a.client.Call(ctx, rpc.MethodProfileImport, rpc.ImportParams{Name: name, Filename: filepath.Base(path), Core: string(c), Content: content}, &created)
			}, nil)
	case "install":
		version := values["version"]
		if version == "" {
			version = "latest"
		}
		c, err := model.ParseCore(values["core"])
		if err != nil {
			fail("请选择有效的核心。", "Choose a valid core.")
			return
		}
		params := rpc.InstallParams{Core: string(c), Version: version}
		a.modal = nil
		a.startAction(a.tr("正在下载并验证官方内核（校验和与版本输出）...", "Downloading and verifying the official core (digest and version output)..."), a.tr("内核安装完成并通过验证。", "Core installed and verified."), rpc.MethodTimeout(rpc.MethodCoreInstall)+5*time.Second,
			func(ctx context.Context) error {
				var result model.InstallResult
				return a.client.Call(ctx, rpc.MethodCoreInstall, params, &result)
			}, nil)
	}
}

func (a *app) handlePickerKey(k keyEvent) {
	m := a.modal
	if len(m.items) == 0 {
		a.modal = nil
		return
	}
	switch k.kind {
	case keyEsc:
		a.modal = nil
		return
	case keyLeft:
		m.buttonFocus = 0
		return
	case keyRight:
		m.buttonFocus = 1
		return
	case keyUp:
		m.selected = clampInt(m.selected-1, 0, len(m.items)-1)
	case keyDown:
		m.selected = clampInt(m.selected+1, 0, len(m.items)-1)
	case keyHome:
		m.selected = 0
	case keyEnd:
		m.selected = len(m.items) - 1
	case keyPgUp:
		m.selected = clampInt(m.selected-6, 0, len(m.items)-1)
	case keyPgDn:
		m.selected = clampInt(m.selected+6, 0, len(m.items)-1)
	case keyEnter:
		if m.buttonFocus == 1 {
			a.modal = nil
			return
		}
		item := m.items[m.selected]
		switch m.action {
		case "switch_profile":
			coreType, id := m.core, item.value
			a.modal = nil
			a.startAction(fmt.Sprintf(a.tr("正在切换到 %s...", "Switching to %s..."), coreType),
				fmt.Sprintf(a.tr("已启动或切换到 %s 配置 %s。", "Started or switched to %s profile %s."), coreType, id), rpc.MethodTimeout(rpc.MethodCoreSwitch)+10*time.Second,
				func(ctx context.Context) error {
					var info model.ActiveInfo
					return a.client.Call(ctx, rpc.MethodCoreSwitch, rpc.SwitchParams{Core: string(coreType), ProfileRef: id}, &info)
				}, nil)
		case "restore_backup":
			id, backup := m.targetID, item.value
			a.modal = nil
			a.startAction(a.tr("正在校验并恢复历史版本...", "Validating and restoring backup..."), fmt.Sprintf(a.tr("已恢复备份 %s；当前配置已先保存为新备份。", "Restored backup %s; the replaced config was saved as a new backup."), backup), rpc.MethodTimeout(rpc.MethodProfileRestore)+5*time.Second,
				func(ctx context.Context) error {
					var restored model.Profile
					return a.client.Call(ctx, rpc.MethodProfileRestore, rpc.RestoreParams{ID: id, Backup: backup}, &restored)
				}, nil)
		}
		return
	}
	if k.kind == keyRune && k.r == 'q' {
		a.modal = nil
		return
	}
	if k.kind == keyUp || k.kind == keyDown || k.kind == keyHome || k.kind == keyEnd || k.kind == keyPgUp || k.kind == keyPgDn {
		// Moving through the list returns focus to the confirm button.
		m.buttonFocus = 0
	}
}

func (a *app) handleConfirmKey(k keyEvent) {
	m := a.modal
	switch k.kind {
	case keyLeft:
		m.buttonFocus = 0
		return
	case keyRight:
		m.buttonFocus = 1
		return
	}
	if k.kind == keyRune {
		switch k.r {
		case 'q', 'Q', 'n', 'N':
			a.modal = nil
			return
		case 'y', 'Y':
			a.confirmChoice(true)
			return
		}
	}
	if k.kind == keyEsc {
		a.modal = nil
		return
	}
	if k.kind == keyEnter {
		a.confirmChoice(m.buttonFocus == 0)
	}
}

func (a *app) confirmChoice(confirm bool) {
	m := a.modal
	if m == nil || m.kind != "confirm" {
		return
	}
	if !confirm {
		a.modal = nil
		return
	}
	action, target := m.action, m.targetID
	a.modal = nil
	switch action {
	case "tun":
		var res model.OperationResult
		a.startAction("TUN…", "", rpc.MethodTimeout(rpc.MethodTUN)+time.Second, func(ctx context.Context) error {
			return a.client.Call(ctx, rpc.MethodTUN, rpc.TUNParams{Action: target}, &res)
		}, func(b *app) { b.setNotice(res.Message, false) })
	case "reload":
		a.startAction(a.tr("正在应用配置", "Applying profile"), a.tr("已应用", "Applied"), rpc.MethodTimeout(rpc.MethodCoreReload)+time.Second, func(ctx context.Context) error {
			var info model.ActiveInfo
			return a.client.Call(ctx, rpc.MethodCoreReload, rpc.IDParams{ID: target}, &info)
		}, nil)
	case "stop":
		a.startAction(a.tr("正在优雅停止核心...", "Stopping the core gracefully..."), a.tr("核心已停止；配置和备份保持不变。", "Core stopped; profiles and backups are unchanged."), rpc.MethodTimeout(rpc.MethodCoreStop)+10*time.Second,
			func(ctx context.Context) error {
				var result rpc.StopResult
				return a.client.Call(ctx, rpc.MethodCoreStop, nil, &result)
			}, nil)
	case "restart":
		a.startAction(a.tr("正在重启核心并等待健康检查...", "Restarting the core and waiting for health..."), a.tr("核心已重启并通过健康检查。", "Core restarted and passed its health check."), rpc.MethodTimeout(rpc.MethodCoreRestart)+10*time.Second,
			func(ctx context.Context) error {
				var info model.ActiveInfo
				return a.client.Call(ctx, rpc.MethodCoreRestart, nil, &info)
			}, nil)
	case "delete_profile":
		a.startAction(a.tr("正在删除配置...", "Deleting profile..."), a.tr("配置及其备份已删除。", "Profile and its backups deleted."), rpc.MethodTimeout(rpc.MethodProfileDelete)+5*time.Second,
			func(ctx context.Context) error {
				return a.client.Call(ctx, rpc.MethodProfileDelete, rpc.IDParams{ID: target}, &model.OperationResult{})
			}, nil)
	case "close_connection":
		a.startAction(a.tr("正在关闭连接...", "Closing connection..."), a.tr("连接已关闭。", "Connection closed."), rpc.MethodTimeout(rpc.MethodRequestsClose)+5*time.Second,
			func(ctx context.Context) error {
				var result model.OperationResult
				return a.client.Call(ctx, rpc.MethodRequestsClose, rpc.IDParams{ID: target}, &result)
			}, nil)
	case "restore_backup_from_tools":
		parts := strings.SplitN(target, "|", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			a.showError(apperr.New(apperr.CodeInvalidArgument, "invalid backup selection"))
			return
		}
		profileID, backupID := parts[0], parts[1]
		a.startAction(a.tr("正在校验并恢复本地备份...", "Validating and restoring local backup..."), a.tr("本地备份已恢复；恢复前的配置已自动保存为新的备份。", "Local backup restored; the replaced config was saved as a new backup."), rpc.MethodTimeout(rpc.MethodProfileRestore)+5*time.Second,
			func(ctx context.Context) error {
				var restored model.Profile
				return a.client.Call(ctx, rpc.MethodProfileRestore, rpc.RestoreParams{ID: profileID, Backup: backupID}, &restored)
			}, nil)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	if n < 1024*1024*1024 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
	if n < 1024*1024*1024*1024 {
		return fmt.Sprintf("%.1f GiB", float64(n)/(1024*1024*1024))
	}
	return fmt.Sprintf("%.1f TiB", float64(n)/(1024*1024*1024*1024))
}
