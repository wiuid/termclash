package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/textutil"
)

func TestResolveStartupLangPrecedence(t *testing.T) {
	cases := []struct {
		name                           string
		flag, saved, env, locale, want string
	}{
		{"explicit flag beats everything", "zh-CN", "en", "en", "en_US.UTF-8", "zh"},
		{"saved beats env and locale", "", "en", "zh_CN.UTF-8", "zh_CN.UTF-8", "en"},
		{"saved zh beats English locale", "", "中文", "en_US", "en_US.UTF-8", "zh"},
		{"env used on first run", "", "", "zh", "en_US.UTF-8", "zh"},
		{"english env beats zh locale", "", "", "en", "zh_CN.UTF-8", "en"},
		{"zh locale fallback", "", "", "", "zh_CN.UTF-8", "zh"},
		{"default english", "", "", "", "C.UTF-8", "en"},
		{"invalid values fall back", "fr", "", "", "", "en"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveStartupLang(c.flag, c.saved, c.env, c.locale); got != c.want {
				t.Fatalf("resolveStartupLang(%q,%q,%q,%q) = %q, want %q", c.flag, c.saved, c.env, c.locale, got, c.want)
			}
		})
	}
}

func TestPreferenceStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := &preferenceStore{path: filepath.Join(dir, "termclash", "client.json")}
	if got := store.load(); got.Lang != "" {
		t.Fatalf("fresh store loaded %#v", got)
	}
	if err := store.saveLanguage("zh-CN"); err != nil {
		t.Fatalf("saveLanguage: %v", err)
	}
	if got := store.load(); got.Lang != "zh" || got.Schema != 1 {
		t.Fatalf("loaded %#v, want schema=1 lang=zh", got)
	}
	data, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"lang": "zh"`) {
		t.Errorf("preference JSON missing lang: %s", data)
	}
	if err := store.saveLanguage("en"); err != nil {
		t.Fatal(err)
	}
	if got := store.load(); got.Lang != "en" {
		t.Fatalf("second save loaded %#v", got)
	}
	entries, err := os.ReadDir(filepath.Dir(store.path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "client.json" {
		t.Errorf("atomic save left unexpected files: %v", entries)
	}
}

func TestCorruptPreferenceIsTreatedAsMissingAndRewritten(t *testing.T) {
	store := &preferenceStore{path: filepath.Join(t.TempDir(), "client.json")}
	if err := os.WriteFile(store.path, []byte(`{"lang": `), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := store.load(); got.Lang != "" {
		t.Fatalf("corrupt preference loaded as %#v", got)
	}
	if err := store.saveLanguage("zh"); err != nil {
		t.Fatal(err)
	}
	if got := store.load(); got.Lang != "zh" {
		t.Fatalf("store was not repaired: %#v", got)
	}
}

func TestToggleLanguagePersistsAndIsUsedNextSession(t *testing.T) {
	store := &preferenceStore{path: filepath.Join(t.TempDir(), "client.json")}
	a := sampleApp("en", 90, 28)
	a.prefs = store
	a.toggleLang()
	if a.lang != "zh" {
		t.Fatalf("lang = %q after toggle, want zh", a.lang)
	}
	if got := store.load(); got.Lang != "zh" {
		t.Fatalf("saved language = %q, want zh", got.Lang)
	}
	if a.notice == nil || a.notice.isErr || !strings.Contains(a.notice.text, "已保存") {
		t.Errorf("Chinese saved notice missing: %#v", a.notice)
	}
	// Simulate the next TUI launch: saved wins over an English environment and
	// over an English locale.
	next := resolveStartupLang("", store.load().Lang, "en", "en_US.UTF-8")
	if next != "zh" {
		t.Fatalf("next session starts in %q, want zh", next)
	}
	a.toggleLang()
	if a.lang != "en" || store.load().Lang != "en" {
		t.Fatalf("second toggle was not persisted: lang=%q saved=%q", a.lang, store.load().Lang)
	}
	if a.notice == nil || !strings.Contains(a.notice.text, "saved") {
		t.Errorf("English saved notice missing: %#v", a.notice)
	}
}

func TestLanguageSaveFailureShowsErrorButKeepsLanguage(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := sampleApp("en", 90, 28)
	a.prefs = &preferenceStore{path: filepath.Join(blocker, "client.json")}
	a.toggleLang()
	if a.lang != "zh" {
		t.Fatalf("language should still change in this session, got %q", a.lang)
	}
	if a.notice == nil || !a.notice.isErr || !strings.Contains(a.notice.text, "保存失败") {
		t.Errorf("save error was not surfaced: %#v", a.notice)
	}
}

func clickHitbox(t *testing.T, a *app, id string) {
	t.Helper()
	hb := a.hitboxByID(id)
	if hb == nil {
		t.Fatalf("hitbox %q not found in %d hitboxes", id, len(a.hitboxes))
	}
	a.handleKey(keyEvent{
		kind:        keyMouse,
		mouseButton: 0,
		mouseX:      hb.x + hb.w/2,
		mouseY:      hb.y + hb.h/2,
	})
}

func TestParseSGRMouse(t *testing.T) {
	ev, ok := parseSGRMouse("<0;12;5M")
	if !ok || ev.kind != keyMouse || ev.mouseButton != 0 || ev.mouseX != 11 || ev.mouseY != 4 || ev.mouseRelease {
		t.Fatalf("unexpected left press: %#v ok=%v", ev, ok)
	}
	ev, ok = parseSGRMouse("<0;12;5m")
	if !ok || !ev.mouseRelease || ev.mouseX != 11 || ev.mouseY != 4 {
		t.Fatalf("unexpected release: %#v ok=%v", ev, ok)
	}
	if ev, ok = parseSGRMouse("<64;1;1M"); !ok || ev.mouseButton != 64 {
		t.Fatalf("wheel event not decoded: %#v ok=%v", ev, ok)
	}
	for _, bad := range []string{"<0;12M", "<0;0;5M", "<0;12;0M", "<x;1;1M", "<0;1;1X", "0;1;1M"} {
		if _, ok := parseSGRMouse(bad); ok {
			t.Errorf("parseSGRMouse(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestMouseClicksRailNavigationHelpAndLanguage(t *testing.T) {
	store := &preferenceStore{path: filepath.Join(t.TempDir(), "client.json")}
	a := sampleApp("en", 90, 28)
	a.prefs = store
	a.render()
	clickHitbox(t, a, "rail-nav-1")
	if a.tab != tabProfiles {
		t.Fatalf("rail click did not switch to Profiles: tab=%d", a.tab)
	}
	a.render()
	clickHitbox(t, a, "rail-help")
	if a.modal == nil || a.modal.kind != "help" {
		t.Fatalf("rail help click did not open help: %#v", a.modal)
	}
	a.render()
	clickHitbox(t, a, "help-close")
	if a.modal != nil {
		t.Fatal("clicking the help sheet did not close it")
	}
	a.render()
	clickHitbox(t, a, "rail-lang")
	if a.lang != "zh" || store.load().Lang != "zh" {
		t.Fatalf("rail language click did not toggle+persist: lang=%q saved=%q", a.lang, store.load().Lang)
	}
}

func TestMouseSelectsCardsNodesAndCores(t *testing.T) {
	a := sampleApp("en", 90, 28)

	// Profile cards: clicking selects the card (and its re-rendered state).
	a.tab = tabProfiles
	a.profileIdx = 0
	a.render()
	clickHitbox(t, a, "profile-1")
	if a.profileIdx != 1 {
		t.Fatalf("profile click selected %d, want 1", a.profileIdx)
	}
	a.render()
	clickHitbox(t, a, "profile-2")
	if a.profileIdx != 2 {
		t.Fatalf("profile click selected %d, want 2", a.profileIdx)
	}

	// Core cards: first click selects, second click on the selected card opens
	// the same profile picker as pressing s.
	a.tab = tabCores
	a.coreIdx = 1
	a.render()
	clickHitbox(t, a, "core-0")
	if a.coreIdx != 0 {
		t.Fatalf("core click selected %d, want 0", a.coreIdx)
	}
	a.render()
	clickHitbox(t, a, "core-0")
	if a.modal == nil || a.modal.kind != "picker" || a.modal.core != "mihomo" {
		t.Fatalf("second click on selected core did not open mihomo picker: %#v", a.modal)
	}
	a.render()
	clickHitbox(t, a, "picker-item-1")
	if a.modal.selected != 1 {
		t.Fatalf("picker item click selected %d, want 1", a.modal.selected)
	}
	a.render()
	clickHitbox(t, a, "picker-cancel")
	if a.modal != nil {
		t.Fatal("picker cancel button did not close the modal")
	}

	// Proxy groups and nodes.
	a.tab = tabProxies
	a.groupIdx, a.nodeIdx = 0, 0
	a.proxy = sampleProxy()
	a.render()
	clickHitbox(t, a, "proxy-node-1")
	if a.nodeIdx != 1 {
		t.Fatalf("node click selected %d, want 1", a.nodeIdx)
	}
	a.render()
	clickHitbox(t, a, "proxy-group-next")
	if a.groupIdx != 1 || a.nodeIdx != 0 {
		t.Fatalf("group next click left groupIdx=%d nodeIdx=%d", a.groupIdx, a.nodeIdx)
	}
	// In the automatic URLTest group a click on the selected node only gives
	// the honest "not manually selectable" notice (no RPC/client needed).
	a.render()
	clickHitbox(t, a, "proxy-node-0")
	if a.notice == nil || !a.notice.isErr || !strings.Contains(a.notice.text, "automatically") {
		t.Fatalf("expected automatic-group notice, got %#v", a.notice)
	}
}

func TestMouseModalFieldsButtonsAndErrors(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabProfiles
	a.handleKey(keyEvent{kind: keyRune, r: 'a'})
	if a.modal == nil || a.modal.kind != "add_url" {
		t.Fatal("add-url modal not opened")
	}
	a.render()
	clickHitbox(t, a, "form-field-2")
	if a.modal.focus != 2 || a.modal.fields[2].value != "sing-box" {
		t.Fatalf("clicking core toggle did not focus+cycle: focus=%d value=%q", a.modal.focus, a.modal.fields[2].value)
	}
	a.render()
	clickHitbox(t, a, "form-field-0")
	if a.modal.focus != 0 || a.modal.fields[0].value != "" {
		t.Fatalf("clicking text field changed value unexpectedly: focus=%d value=%q", a.modal.focus, a.modal.fields[0].value)
	}
	a.render()
	// With empty required fields the Confirm button runs the same validation
	// as Enter: the modal stays open and shows the missing-field error.
	clickHitbox(t, a, "form-confirm")
	if a.modal == nil || a.modal.err == "" {
		t.Fatalf("form Confirm click should keep the modal open with an error: %#v", a.modal)
	}
	a.render()
	clickHitbox(t, a, "form-cancel")
	if a.modal != nil {
		t.Fatal("form cancel button did not close the modal")
	}

	a.openConfirm("stop")
	a.render()
	clickHitbox(t, a, "confirm-no")
	if a.modal != nil {
		t.Fatal("confirm cancel button did not close the modal")
	}
	a.showError(apperr.New(apperr.CodeValidationFailed, "bad config"))
	a.render()
	clickHitbox(t, a, "message-close")
	if a.modal != nil {
		t.Fatal("message close button did not close the modal")
	}
}

func TestBusyTUIAndNonLeftClicksAreIgnored(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabProfiles
	a.render()
	// Non-left buttons and wheel are ignored.
	hb := a.hitboxByID("rail-nav-0")
	if hb == nil {
		t.Fatal("rail hitbox missing")
	}
	a.handleKey(keyEvent{kind: keyMouse, mouseButton: 2, mouseX: hb.x + 1, mouseY: hb.y})
	if a.tab != tabProfiles {
		t.Fatal("right click changed the tab")
	}
	a.busy = true
	a.handleKey(keyEvent{kind: keyMouse, mouseButton: 0, mouseX: hb.x + 1, mouseY: hb.y})
	if a.tab != tabProfiles {
		t.Fatal("click while busy changed the tab")
	}
}

func TestModalButtonsAreVisibleAndClickableAtMinimumSize(t *testing.T) {
	cases := []struct {
		name  string
		open  func(*app)
		needs []string
	}{
		{"add_url", func(a *app) { a.openAddURLForm() }, []string{"form-field-0", "form-field-2", "form-confirm", "form-cancel"}},
		{"install", func(a *app) { a.openInstallForm("sing-box") }, []string{"form-field-0", "form-field-1", "form-confirm", "form-cancel"}},
		{"confirm", func(a *app) { a.openConfirm("stop") }, []string{"confirm-yes", "confirm-no"}},
		{"message", func(a *app) {
			a.showError(apperr.New(apperr.CodeValidationFailed, "a validation error with enough text to wrap over several lines"))
		}, []string{"message-close"}},
		{"picker", func(a *app) { a.openCorePicker("mihomo") }, []string{"picker-item-0", "picker-confirm", "picker-cancel"}},
		{"help", func(a *app) { a.modal = &modal{kind: "help"} }, []string{"help-close"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := sampleApp("en", 60, 18)
			a.tab = tabProfiles
			c.open(a)
			frame := a.render()
			lines := plainFrame(frame)
			if len(lines) != 18 {
				t.Fatalf("rendered %d lines, want 18", len(lines))
			}
			for i, line := range lines {
				if w := textutil.Width(line); w != 60 {
					t.Fatalf("line %d width %d, want 60: %q", i, w, line)
				}
			}
			for _, id := range c.needs {
				hb := a.hitboxByID(id)
				if hb == nil {
					t.Fatalf("missing hitbox %q", id)
				}
				if hb.x < 0 || hb.y < 0 || hb.x+hb.w > 60 || hb.y+hb.h > 18 {
					t.Errorf("hitbox %q is off-screen: %#v", id, hb)
				}
			}
		})
	}
}
