// Package tui implements the dependency-free nine-page terminal interface.
// It is a client only: every privileged operation goes through the daemon RPC
// allowlist, never through a local shell.
package tui

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/safety"
)

const (
	tabDashboard = iota
	tabProfiles
	tabProxies
	tabCores
	tabRequests
	tabTraffic
	tabTools
	tabInspect
	tabLogs
	tabCount
)

const (
	minWidth  = 60
	minHeight = 18
)

// Options configures a TUI session. In/Out default to os.Stdin/os.Stdout; they
// are injectable for focused renderer tests.
type Options struct {
	Lang string
	In   *os.File
	Out  *os.File
}

type refreshDone struct {
	report         rpc.InspectParams
	rows           []string
	tab            int
	status         model.Status
	profiles       []model.Profile
	proxy          *model.ProxySnapshot
	proxyErr       error
	profileErr     error
	connections    *model.ConnectionSnapshot
	connectionsErr error
	dashboard      *model.DashboardSnapshot
	dashboardErr   error
	backups        []model.Backup
	backupsFor     string
	backupsErr     error
	err            error
}

type actionDone struct {
	label   string
	err     error
	success string
	after   func(*app)
}

type notice struct {
	text  string
	isErr bool
	until time.Time
}

type formField struct {
	key       string
	label     string
	value     string
	isToggle  bool
	options   []string
	optionIdx int
}

type pickerItem struct {
	label string
	value string
}

type modal struct {
	kind        string // add_url, import, install, picker, confirm, message, detail, help
	title       string
	fields      []formField
	focus       int
	err         string
	items       []pickerItem
	selected    int
	buttonFocus int // 0 = primary/confirm, 1 = cancel (confirm and picker sheets)
	action      string
	core        model.CoreType
	targetID    string
	message     string
}

type app struct {
	report         rpc.InspectParams
	rows           []string
	offset         int
	allNodes       *model.ProxySnapshot
	query          string
	onlyStars      bool
	stars          map[string]bool
	testsTotal     int
	testsDone      atomic.Int32
	cancelTest     context.CancelFunc
	client         *rpc.Client
	terminal       *terminal
	in             *os.File
	out            *os.File
	lang           string
	width          int
	height         int
	now            func() time.Time
	tab            int
	status         *model.Status
	profiles       []model.Profile
	proxy          *model.ProxySnapshot
	proxyErr       string
	connections    *model.ConnectionSnapshot
	connectionsErr string
	dashboard      *model.DashboardSnapshot
	dashboardErr   string
	backups        []model.Backup
	backupsFor     string
	backupsErr     string
	loadErr        string
	refreshing     bool

	profileIdx int
	coreIdx    int
	groupIdx   int
	nodeIdx    int
	groupFocus int // 0 = groups pane, 1 = nodes pane
	// proxySortLatency keeps the proxy page sorted by ascending measured
	// latency (unmeasured nodes last) while preserving the selected node.
	proxySortLatency bool
	// offsets keep the selected row visible in scrolling lists.
	profileOffset int
	groupOffset   int
	nodeOffset    int
	connIdx       int
	connOffset    int
	dashFocus     int
	backupIdx     int
	backupOffset  int

	modal   *modal
	notice  *notice
	busy    bool
	busyTxt string
	spinner int
	quit    bool
	prefs   *preferenceStore

	// hitboxes describe clickable regions of the most recently rendered frame.
	// pendingHits use the modal's local coordinates until renderModal centres it.
	hitboxes    []hitbox
	pendingHits []hitbox
	frameX      int

	refreshCh chan refreshDone
	actions   chan actionDone
}

// Run starts the interactive TUI. It restores the terminal on every return
// path. The daemon and its proxy core keep running after Run returns.
func Run(ctx context.Context, client *rpc.Client, opts Options) error {
	if client == nil {
		return apperr.New(apperr.CodeInternal, "TUI requires an RPC client")
	}
	in, out := opts.In, opts.Out
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	t, err := enterTerminal(in, out)
	if err != nil {
		return fmt.Errorf("TUI requires an interactive terminal: %w", err)
	}
	defer t.leave()
	keys := startKeyReader(in)
	defer keys.close()

	// Language is remembered across TUI sessions in the client's config file.
	// Explicit --lang wins (and is saved); otherwise a saved choice beats
	// TERMCLASH_LANG and locale detection.
	prefs := defaultPreferenceStore()
	saved := prefs.load()
	flagLang := normalizeLang(opts.Lang)
	startupLang := resolveStartupLang(flagLang, saved.Lang, os.Getenv("TERMCLASH_LANG"), localeHint())
	a := newApp(client, t, startupLang)
	defer func() {
		if a.cancelTest != nil {
			a.cancelTest()
		}
	}()
	a.prefs = prefs
	a.stars = saved.Favorites
	a.in, a.out = in, out
	if flagLang != "" || normalizeLang(saved.Lang) == "" {
		if saveErr := prefs.saveLanguage(startupLang); saveErr != nil && flagLang != "" {
			a.setNotice(fmt.Sprintf(
				a.tr("界面语言已设为 %s，但无法保存偏好：%s", "Language set to %s, but the preference could not be saved: %s"),
				startupLang, safety.SafeErr(saveErr)), true)
		}
	}
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	a.beginRefresh()
	a.draw()
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	anim := time.NewTicker(180 * time.Millisecond)
	defer anim.Stop()
	for {
		select {
		case k, ok := <-keys.keys:
			if !ok {
				return nil
			}
			a.handleKey(k)
			if a.quit {
				return nil
			}
			a.draw()
		case res := <-a.refreshCh:
			a.applyRefresh(res)
			a.draw()
		case res := <-a.actions:
			a.applyAction(res)
			a.draw()
		case <-poll.C:
			if !a.busy && a.modal == nil {
				a.beginRefresh()
			}
		case <-anim.C:
			w, h := t.size()
			resized := w != a.width || h != a.height
			if resized {
				a.width, a.height = w, h
				a.normalizeSelection()
			}
			if a.busy {
				a.spinner = (a.spinner + 1) % len(spinnerFrames)
			}
			expired := a.notice != nil && a.now().After(a.notice.until)
			if expired {
				a.notice = nil
			}
			if resized || a.busy || expired {
				a.draw()
			}
		case <-sigCtx.Done():
			return nil
		}
	}
}

func normalizeLang(l string) string {
	switch strings.ToLower(strings.TrimSpace(l)) {
	case "zh", "zh-cn", "zh_cn", "chinese", "中文":
		return "zh"
	case "en", "en-us", "en_us", "english":
		return "en"
	default:
		return ""
	}
}

func detectLang(preferred string) string {
	return resolveStartupLang(preferred, "", os.Getenv("TERMCLASH_LANG"), localeHint())
}

func newApp(client *rpc.Client, t *terminal, lang string) *app {
	return &app{
		client:           client,
		terminal:         t,
		lang:             detectLang(lang),
		width:            t.width,
		height:           t.height,
		now:              time.Now,
		refreshCh:        make(chan refreshDone, 4),
		actions:          make(chan actionDone, 8),
		profiles:         []model.Profile{},
		proxySortLatency: true,
	}
}

// tr picks the Simplified Chinese or English string.
func (a *app) tr(zh, en string) string {
	if a.lang == "zh" {
		return zh
	}
	return en
}

func (a *app) beginRefresh() {
	if a.refreshing || a.busy || a.client == nil {
		return
	}
	a.refreshing = true
	tab := a.tab
	client := a.client
	profileIdx := a.profileIdx
	report := a.reportRequest()
	go func() {
		res := refreshDone{tab: tab, profiles: []model.Profile{}}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := client.Call(ctx, rpc.MethodStatusGet, nil, &res.status)
		cancel()
		if err != nil {
			res.err = err
			a.refreshCh <- res
			return
		}
		ctx, cancel = context.WithTimeout(context.Background(), 8*time.Second)
		err = client.Call(ctx, rpc.MethodProfileList, nil, &res.profiles)
		cancel()
		if err != nil {
			res.profileErr = err
			res.profiles = nil
		}
		dashboardTab := tab == tabDashboard && res.status.Active != nil
		if tab == tabProxies || dashboardTab {
			ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
			var snap model.ProxySnapshot
			err = client.Call(ctx, rpc.MethodProxyGroups, nil, &snap)
			cancel()
			if err != nil {
				res.proxyErr = err
			} else {
				res.proxy = &snap
			}
		}
		if dashboardTab {
			ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
			var snap model.DashboardSnapshot
			err = client.Call(ctx, rpc.MethodDashboardSnapshot, nil, &snap)
			cancel()
			if err != nil {
				res.dashboardErr = err
			} else {
				res.dashboard = &snap
			}
		}
		if res.status.Active != nil && (tab == tabRequests || tab == tabTraffic) {
			ctx, cancel = context.WithTimeout(context.Background(), 12*time.Second)
			var snap model.ConnectionSnapshot
			err = client.Call(ctx, rpc.MethodRequestsSnapshot, nil, &snap)
			cancel()
			if err != nil {
				res.connectionsErr = err
			} else {
				res.connections = &snap
			}
		}
		if tab == tabInspect || tab == tabLogs {
			res.report = report
			ctx, cancel = context.WithTimeout(context.Background(), 12*time.Second)
			err = client.Call(ctx, rpc.MethodInspect, report, &res.rows)
			cancel()
			if err != nil {
				res.rows = []string{"WARN  " + safety.SafeErr(err)}
			}
		}
		if tab == tabTools && res.profileErr == nil && len(res.profiles) > 0 {
			selected := res.profiles[clampInt(profileIdx, 0, len(res.profiles)-1)]
			ctx, cancel = context.WithTimeout(context.Background(), 8*time.Second)
			var backups []model.Backup
			err = client.Call(ctx, rpc.MethodProfileBackups, rpc.IDParams{ID: selected.ID}, &backups)
			cancel()
			res.backupsFor = selected.ID
			if err != nil {
				res.backupsErr = err
			} else {
				res.backups = backups
				if res.backups == nil {
					res.backups = []model.Backup{}
				}
			}
		}
		a.refreshCh <- res
	}()
}

func (a *app) applyRefresh(r refreshDone) {
	a.refreshing = false
	if r.err != nil {
		a.loadErr = safety.SafeErr(r.err)
		a.status = nil
		a.profiles = []model.Profile{}
		a.allNodes = nil
		a.proxy = nil
		a.proxyErr = ""
		a.connections = nil
		a.connectionsErr = ""
		a.dashboard = nil
		a.dashboardErr = ""
		a.backups = nil
		a.backupsErr = ""
		return
	}
	a.loadErr = ""
	st := r.status
	a.status = &st
	if r.profileErr == nil {
		if r.profiles == nil {
			r.profiles = []model.Profile{}
		}
		a.profiles = r.profiles
	} else if a.notice == nil {
		a.setNotice(safety.SafeErr(r.profileErr), true)
	}
	if r.tab == a.tab && (a.tab == tabProxies || a.tab == tabDashboard) {
		if r.proxyErr != nil {
			a.allNodes = nil
			a.proxy = nil
			a.proxyErr = safety.SafeErr(r.proxyErr)
		} else {
			groupName, nodeName := a.selectedProxyNames()
			a.proxy = r.proxy
			a.allNodes = r.proxy
			if a.tab == tabProxies {
				a.filterNodes()
			}
			a.proxyErr = ""
			if a.proxy != nil {
				a.restoreProxySelection(groupName, nodeName)
				if a.proxySortLatency {
					a.sortProxyNodesPreservingSelection()
				}
			}
		}
	}
	if r.tab == a.tab {
		switch a.tab {
		case tabInspect, tabLogs:
			if r.report == a.reportRequest() {
				a.rows = r.rows
			}
		case tabDashboard:
			if a.status == nil || a.status.Active == nil {
				a.dashboard = nil
				a.dashboardErr = ""
			} else if r.dashboardErr != nil {
				a.dashboard = nil
				a.dashboardErr = safety.SafeErr(r.dashboardErr)
			} else {
				a.dashboard = r.dashboard
				a.dashboardErr = ""
				if r.dashboard != nil {
					a.dashboardErr = r.dashboard.ConnectionsError
				}
			}
		case tabRequests, tabTraffic:
			var id string
			if a.connections != nil && a.connIdx >= 0 && a.connIdx < len(a.connections.Connections) {
				id = a.connections.Connections[a.connIdx].ID
			}
			a.connections = r.connections
			if id != "" && a.connections != nil {
				for i, c := range a.connections.Connections {
					if c.ID == id {
						a.connIdx = i
						break
					}
				}
			}
			if r.connectionsErr != nil {
				a.connectionsErr = safety.SafeErr(r.connectionsErr)
			} else {
				a.connectionsErr = ""
			}
		case tabTools:
			a.backups = r.backups
			a.backupsFor = r.backupsFor
			if r.backupsErr != nil {
				a.backupsErr = safety.SafeErr(r.backupsErr)
			} else {
				a.backupsErr = ""
			}
		}
	}
	a.normalizeSelection()
	if r.tab != a.tab {
		a.beginRefresh()
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *app) normalizeSelection() {
	if len(a.profiles) == 0 {
		a.profileIdx = 0
		a.profileOffset = 0
	} else {
		a.profileIdx = clampInt(a.profileIdx, 0, len(a.profiles)-1)
	}
	coreCount := len(model.SupportedCores)
	if a.status != nil && len(a.status.Cores) > 0 {
		coreCount = len(a.status.Cores)
	}
	a.coreIdx = clampInt(a.coreIdx, 0, coreCount-1)
	if a.connections == nil || len(a.connections.Connections) == 0 {
		a.connIdx, a.connOffset = 0, 0
	} else {
		a.connIdx = clampInt(a.connIdx, 0, len(a.connections.Connections)-1)
	}
	if len(a.backups) == 0 {
		a.backupIdx, a.backupOffset = 0, 0
	} else {
		a.backupIdx = clampInt(a.backupIdx, 0, len(a.backups)-1)
	}
	controls := a.dashboardControls()
	a.dashFocus = clampInt(a.dashFocus, 0, maxInt(0, len(controls)-1))
	if a.proxy == nil || len(a.proxy.Groups) == 0 {
		a.groupIdx, a.nodeIdx, a.groupOffset, a.nodeOffset = 0, 0, 0, 0
		return
	}
	a.groupIdx = clampInt(a.groupIdx, 0, len(a.proxy.Groups)-1)
	nodes := a.proxy.Groups[a.groupIdx].Nodes
	if len(nodes) == 0 {
		a.nodeIdx, a.nodeOffset = 0, 0
	} else {
		a.nodeIdx = clampInt(a.nodeIdx, 0, len(nodes)-1)
	}
}

func (a *app) setNotice(text string, isErr bool) {
	a.notice = &notice{text: text, isErr: isErr, until: a.now().Add(6 * time.Second)}
}

func (a *app) startAction(label, success string, timeout time.Duration, fn func(context.Context) error, after func(*app)) {
	if a.busy {
		return
	}
	if a.client == nil {
		a.setNotice(a.tr("守护进程客户端不可用，无法执行该操作。", "The daemon client is unavailable; cannot perform this action."), true)
		return
	}
	a.busy = true
	a.busyTxt = label
	a.spinner = 0
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := fn(ctx)
		a.actions <- actionDone{label: label, err: err, success: success, after: after}
	}()
}

func (a *app) applyAction(res actionDone) {
	a.busy = false
	a.cancelTest = nil
	a.testsTotal = 0
	a.busyTxt = ""
	if res.err == context.Canceled {
		a.setNotice(a.tr("已取消", "Cancelled"), false)
		return
	}
	if res.err != nil {
		a.showError(res.err)
		a.beginRefresh()
		return
	}
	if res.success != "" {
		a.setNotice(res.success, false)
	}
	if res.after != nil {
		res.after(a)
	}
	a.beginRefresh()
}

func (a *app) showError(err error) {
	ae := apperr.From(err)
	msg := ae.Message
	if ae.Hint != "" {
		msg += "\n\n" + a.tr("提示：", "Hint: ") + ae.Hint
	}
	a.modal = &modal{
		kind:    "message",
		title:   a.tr("操作失败", "Action failed"),
		message: msg,
	}
}

func (a *app) draw() {
	a.terminal.width, a.terminal.height = a.width, a.height
	if err := a.terminal.render(a.render()); err != nil {
		a.quit = true
	}
}

func (a *app) toggleLang() {
	if a.lang == "zh" {
		a.lang = "en"
	} else {
		a.lang = "zh"
	}
	saved := false
	if a.prefs != nil {
		if err := a.prefs.saveLanguage(a.lang); err != nil {
			if a.lang == "zh" {
				a.setNotice("界面语言已切换为简体中文，但偏好保存失败："+safety.SafeErr(err), true)
			} else {
				a.setNotice("Language switched to English, but the preference could not be saved: "+safety.SafeErr(err), true)
			}
			return
		}
		saved = true
	}
	if a.lang == "zh" {
		if saved {
			a.setNotice("界面语言已切换为简体中文并已保存，下次进入 TUI 无需再次选择。", false)
		} else {
			a.setNotice("界面语言已切换为简体中文，按 l 可切换回英文。", false)
		}
	} else {
		if saved {
			a.setNotice("Language switched to English and saved. It will be used next time you open the TUI.", false)
		} else {
			a.setNotice("Language switched to English. Press l to switch back.", false)
		}
	}
}

func (a *app) switchTab(tab int) {
	if tab < 0 || tab >= tabCount || tab == a.tab {
		return
	}
	a.tab = tab
	a.offset = 0
	a.rows = nil
	if tab == tabProxies {
		a.filterNodes()
	}
	a.modal = nil
	a.groupFocus = 0
	a.groupOffset, a.nodeOffset = 0, 0
	a.normalizeSelection()
	a.beginRefresh()
}

var spinnerFrames = []string{"|", "/", "-", "\\"}
