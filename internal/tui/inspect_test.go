package tui

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFilterFavoritesResetAndSave(t *testing.T) {
	a := sampleApp("zh", 80, 24)
	a.tab = tabProxies
	a.prefs = &preferenceStore{path: filepath.Join(t.TempDir(), "client.json")}
	a.handleKey(keyEvent{kind: keyRune, r: 'f'})
	_, name := a.selectedProxyNames()
	if !a.stars[name] {
		t.Fatal("favorite missing")
	}
	a.toggleLang()
	if !a.prefs.load().Favorites[name] {
		t.Fatal("language erased favorites")
	}
	count := len(a.allNodes.Groups[0].Nodes)
	a.handleKey(keyEvent{kind: keyRune, r: 'F'})
	if len(a.proxy.Groups[0].Nodes) != 1 {
		t.Fatal("filter failed")
	}
	a.handleKey(keyEvent{kind: keyRune, r: '/'})
	a.modal.fields[0].value = "unlikely match"
	a.submitForm()
	if len(a.proxy.Groups[0].Nodes) != 0 {
		t.Fatal("search failed")
	}
	a.handleKey(keyEvent{kind: keyEsc})
	if len(a.proxy.Groups[0].Nodes) != count {
		t.Fatal("reset failed")
	}
}
func TestReportsAndDetails(t *testing.T) {
	a := sampleApp("en", 80, 24)
	a.tab = tabRequests
	a.handleKey(keyEvent{kind: keyEnter})
	if a.modal == nil || !strings.Contains(a.modal.message, "DomainSuffix") {
		t.Fatal("missing route")
	}
	a.modal = nil
	a.handleKey(keyEvent{kind: keyRune, r: 'd'})
	if a.modal == nil || a.modal.kind != "dns" {
		t.Fatal("DNS form")
	}
	a.modal = nil
	a.tab = tabTraffic
	a.handleKey(keyEvent{kind: keyRune, r: 'm'})
	if a.tab != tabInspect || a.reportRequest().Arg != "month" {
		t.Fatal("month report")
	}
	a.handleKey(keyEvent{kind: keyRune, r: '9'})
	a.rows = []string{"one", "two", "three"}
	if got := a.reportBody(40, 1); got[0][0].text != "three" {
		t.Fatal("logs should follow tail")
	}
}
