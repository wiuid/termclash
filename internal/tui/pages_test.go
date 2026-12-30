package tui

import (
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/textutil"
)

func TestRequestsPageShowsRealConnectionsAndClosesViaKeyboard(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabRequests
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"请求", "活动连接", "累计下载", "累计上传", "graph.microsoft.com:443", "JP 东京 01", "DomainSuffix", "连接"} {
		if !strings.Contains(plain, want) {
			t.Errorf("requests page missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "DNS（当前未接入）") == false {
		t.Errorf("requests page should honestly label DNS as unavailable:\n%s", plain)
	}
	// Click a different connection row, then use arrow keys.
	a.render()
	clickHitbox(t, a, "conn-1")
	if a.connIdx != 1 {
		t.Fatalf("connection click selected %d, want 1", a.connIdx)
	}
	a.handleKey(keyEvent{kind: keyDown})
	if a.connIdx != 2 {
		t.Fatalf("arrow down moved to %d, want 2", a.connIdx)
	}
	a.handleKey(keyEvent{kind: keyRune, r: 'x'})
	if a.modal == nil || a.modal.kind != "confirm" || a.modal.action != "close_connection" {
		t.Fatalf("x did not open close-connection confirmation: %#v", a.modal)
	}
	if !strings.Contains(a.modal.message, "dns.example.test:53") {
		t.Errorf("confirmation should identify the selected connection: %q", a.modal.message)
	}
	a.handleKey(keyEvent{kind: keyEsc})
	if a.modal != nil {
		t.Fatal("Esc did not cancel close confirmation")
	}
}

func TestRequestsPageEmptyAndNoActiveStates(t *testing.T) {
	a := sampleApp("en", 80, 24)
	a.tab = tabRequests
	a.connections = &model.ConnectionSnapshot{}
	plain := strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "No active connections.") {
		t.Errorf("empty connections state missing:\n%s", plain)
	}
	a.status.Active = nil
	a.connections = nil
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "No core is running.") {
		t.Errorf("no-active connections state missing:\n%s", plain)
	}
}

func TestTrafficPageAggregatesActiveConnections(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabTraffic
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"Traffic", "Downloaded", "Uploaded", "Active - by target", "Active - by exit", "graph.microsoft.com", "JP 东京 01", "#", "active connections"} {
		if !strings.Contains(plain, want) && !strings.Contains(strings.ToLower(plain), strings.ToLower(want)) {
			t.Errorf("traffic page missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "KB/s") || strings.Contains(plain, "MB/s") {
		t.Errorf("traffic page presents connection snapshot totals as live speed:\n%s", plain)
	}
}

func TestToolsPageShowsLocalBackupsAndRestoresViaKeyboard(t *testing.T) {
	a := sampleApp("zh", 90, 28)
	a.tab = tabTools
	plain := strings.Join(plainFrame(a.render()), "\n")
	for _, want := range []string{"备份与恢复", "本地备份", "home", "本地备份历史", "20261220T050000Z-aaaa.yaml", "远程备份", "WebDAV"} {
		if !strings.Contains(plain, want) {
			t.Errorf("tools page missing %q:\n%s", want, plain)
		}
	}
	a.render()
	clickHitbox(t, a, "tool-backup-1")
	if a.backupIdx != 1 {
		t.Fatalf("backup click selected %d, want 1", a.backupIdx)
	}
	a.handleKey(keyEvent{kind: keyUp})
	if a.backupIdx != 0 {
		t.Fatalf("backup arrow up moved to %d, want 0", a.backupIdx)
	}
	a.handleKey(keyEvent{kind: keyEnter})
	if a.modal == nil || a.modal.kind != "confirm" || a.modal.action != "restore_backup_from_tools" {
		t.Fatalf("Enter on Tools did not open restore confirmation: %#v", a.modal)
	}
	if !strings.Contains(a.modal.targetID, "p_abc123|20261220T050000Z-aaaa.yaml") {
		t.Errorf("unexpected restore target: %q", a.modal.targetID)
	}
	a.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if a.modal != nil {
		t.Fatal("q did not cancel restore confirmation")
	}
	a.handleKey(keyEvent{kind: keyRight})
	if a.profileIdx != 1 {
		t.Fatalf("right arrow on Tools moved profile index to %d, want 1", a.profileIdx)
	}
	a.render()
	plain = strings.Join(plainFrame(a.render()), "\n")
	if !strings.Contains(plain, "正在读取该配置的备份") {
		t.Errorf("Tools should show loading while switched profile has no fetched backups:\n%s", plain)
	}
}

func TestNewPagesAtMinimumSize(t *testing.T) {
	for _, tab := range []int{tabRequests, tabTraffic, tabTools} {
		for _, lang := range []string{"zh", "en"} {
			a := sampleApp(lang, 60, 18)
			a.tab = tab
			lines := plainFrame(a.render())
			if len(lines) != 18 {
				t.Fatalf("tab %d lang %s: %d lines, want 18", tab, lang, len(lines))
			}
			for i, line := range lines {
				if w := textutil.Width(line); w != 60 {
					t.Fatalf("tab %d lang %s line %d width=%d: %q", tab, lang, i, w, line)
				}
			}
		}
	}
}

func TestModalButtonFocusKeyboardAndQ(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.openConfirm("stop")
	// Default focus = Confirm; right selects Cancel and Enter activates it.
	a.handleKey(keyEvent{kind: keyRight})
	if a.modal.buttonFocus != 1 {
		t.Fatalf("right did not focus Cancel: %#v", a.modal)
	}
	a.handleKey(keyEvent{kind: keyEnter})
	if a.modal != nil {
		t.Fatal("Enter on focused Cancel should close the confirmation")
	}
	// Left selects Confirm; Enter activates the primary action. With a nil
	// test client startAction reports an error notice instead of spawning RPC.
	a.openConfirm("stop")
	a.handleKey(keyEvent{kind: keyRight})
	a.handleKey(keyEvent{kind: keyLeft})
	if a.modal.buttonFocus != 0 {
		t.Fatalf("left did not focus Confirm: %#v", a.modal)
	}
	a.handleKey(keyEvent{kind: keyEnter})
	if a.modal != nil {
		t.Fatal("Enter on focused Confirm should close the confirmation")
	}
	if a.notice == nil || !a.notice.isErr {
		t.Errorf("confirm without client should expose an error notice: %#v", a.notice)
	}
	// q cancels confirm, picker and message sheets, and any key closes help.
	a.openConfirm("stop")
	a.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if a.modal != nil {
		t.Fatal("q did not cancel confirm")
	}
	a.openCorePicker("mihomo")
	a.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if a.modal != nil {
		t.Fatal("q did not cancel picker")
	}
	a.openCorePicker("mihomo")
	a.handleKey(keyEvent{kind: keyRight})
	if a.modal.buttonFocus != 1 {
		t.Fatal("picker right did not focus Cancel")
	}
	a.handleKey(keyEvent{kind: keyEnter})
	if a.modal != nil {
		t.Fatal("Enter on picker Cancel should close the picker")
	}
	a.showError(apperr.New(apperr.CodeValidationFailed, "bad config"))
	a.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if a.modal != nil {
		t.Fatal("q did not close message sheet")
	}
	a.modal = &modal{kind: "help"}
	a.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if a.modal != nil {
		t.Fatal("q did not close help")
	}
	// q in a text form field is literal input, never a shortcut.
	a.openAddURLForm()
	a.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if a.modal == nil || a.modal.fields[0].value != "q" {
		t.Fatalf("q in a form should be typed literally: %#v", a.modal)
	}
}
