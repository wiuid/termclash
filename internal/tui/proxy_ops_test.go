package tui

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/daemon"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
)

func TestProxyLatencySortingPreservesSelectedNode(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab = tabProxies
	a.proxy.Groups[0].Nodes = []model.ProxyNode{
		{Name: "slow", Type: "Trojan", Latency: 350, Alive: true},
		{Name: "unmeasured", Type: "Trojan", Latency: -1},
		{Name: "fast", Type: "Trojan", Latency: 40, Alive: true},
		{Name: "mid", Type: "Trojan", Latency: 120, Alive: true},
	}
	a.groupIdx, a.nodeIdx, a.nodeOffset = 0, 2, 0 // fast before sorting
	plain := strings.Join(plainFrame(a.render()), "\n")
	var names []string
	for _, n := range a.proxy.Groups[0].Nodes {
		names = append(names, n.Name)
	}
	want := []string{"fast", "mid", "slow", "unmeasured"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("sorted order = %v, want %v", names, want)
		}
	}
	if got := a.proxy.Groups[0].Nodes[a.nodeIdx].Name; got != "fast" {
		t.Fatalf("selection moved to %q, want fast", got)
	}
	// A full-test result scan must keep the selected node selected and put
	// unmeasured nodes last.
	a.applyLatencyResults(map[string]int{"slow": 30, "unmeasured": 80, "mid": 10}, map[string]bool{"fast": true})
	for i, want := range []string{"mid", "slow", "unmeasured", "fast"} {
		if a.proxy.Groups[0].Nodes[i].Name != want {
			t.Fatalf("after results order = %v, want %s at %d", a.proxy.Groups[0].Nodes, want, i)
		}
	}
	if got := a.proxy.Groups[0].Nodes[a.nodeIdx].Name; got != "fast" {
		t.Fatalf("selection moved to %q after result sort, want fast", got)
	}
	if a.proxy.Groups[0].Nodes[3].Latency != -1 || a.proxy.Groups[0].Nodes[3].Alive || a.proxy.Groups[0].Nodes[3].Status != model.ProxyNodeFailed {
		t.Fatalf("failed node should be marked failed with latency -1: %#v", a.proxy.Groups[0].Nodes[3])
	}
	if !strings.Contains(plain, "T - all groups - sorted by latency") || !strings.Contains(plain, "[ Test all ]") {
		t.Errorf("proxies page missing sort/test-all affordances:\n%s", plain)
	}
}

type latencyTestHandler struct {
	mu        sync.Mutex
	active    int
	calls     int
	maxActive int
	latency   map[string]int
	fail      map[string]bool
}

func (h *latencyTestHandler) Dispatch(_ context.Context, method string, raw json.RawMessage) (any, error) {
	if method != rpc.MethodProxyTest {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unexpected method %s", method)
	}
	var p rpc.ProxyTestParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid params")
	}
	h.mu.Lock()
	h.calls++
	h.active++
	if h.active > h.maxActive {
		h.maxActive = h.active
	}
	h.mu.Unlock()
	time.Sleep(12 * time.Millisecond)
	h.mu.Lock()
	h.active--
	lat := h.latency[p.Node]
	fail := h.fail[p.Node]
	h.mu.Unlock()
	if fail {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "simulated latency timeout for %s", p.Node)
	}
	return rpc.TestResult{Group: p.Group, Node: p.Node, LatencyMS: lat}, nil
}

func startTUIProxyTestServer(t *testing.T, h *latencyTestHandler) *rpc.Client {
	t.Helper()
	// Keep the AF_UNIX path short: Windows limits socket paths to ~108 chars.
	sock := filepath.Join(t.TempDir(), "p.sock")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := daemon.NewServer(sock, h, logger, true)
	if err := srv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		wctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = srv.Wait(wctx)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	return rpc.NewClient(sock)
}

func TestProxyTestAllRPC(t *testing.T) {
	h := &latencyTestHandler{
		latency: map[string]int{"HK 01": 300, "JP Osaka Premium Long Name": 50},
		fail:    map[string]bool{"US 01": true},
	}
	client := startTUIProxyTestServer(t, h)
	a := newApp(client, &terminal{width: 90, height: 28}, "zh")
	a.width, a.height = 90, 28
	a.now = func() time.Time { return tuiNow }
	a.status, a.profiles, a.proxy = sampleStatus(), sampleProfiles(), sampleProxy()
	a.tab, a.groupIdx, a.nodeIdx = tabProxies, 0, 0
	a.render()
	if a.hitboxByID("proxy-test-all") == nil {
		t.Fatal("Test-all button hitbox is missing")
	}
	a.testAllNodes()
	select {
	case done := <-a.actions:
		a.applyAction(done)
	case <-time.After(5 * time.Second):
		t.Fatal("full latency test action did not finish")
	}
	if a.busy {
		t.Fatal("full latency test left the TUI busy")
	}
	g := a.proxy.Groups[0]
	want := []string{"JP Osaka Premium Long Name", "HK 01", "US 01"}
	for i := range want {
		if g.Nodes[i].Name != want[i] {
			t.Fatalf("nodes after full test = %#v, want order %v", g.Nodes, want)
		}
	}
	if g.Nodes[0].Latency != 50 || g.Nodes[1].Latency != 300 || g.Nodes[2].Latency != -1 {
		t.Fatalf("latencies after full test = %#v", g.Nodes)
	}
	if g.Nodes[a.nodeIdx].Name != "HK 01" {
		t.Fatalf("selected node after full test = %q, want HK 01", g.Nodes[a.nodeIdx].Name)
	}
	if a.notice == nil || a.notice.isErr || !strings.Contains(a.notice.text, "2 成功") || !strings.Contains(a.notice.text, "1 失败") {
		t.Fatalf("unexpected full-test notice: %#v", a.notice)
	}
	h.mu.Lock()
	calls, maxActive := h.calls, h.maxActive
	h.mu.Unlock()
	if calls != 3 {
		t.Fatalf("proxy.test calls = %d, want 3", calls)
	}
	if maxActive > 8 {
		t.Fatalf("full test exceeded concurrency limit: %d", maxActive)
	}
}

func TestFullLatencyKeyWithoutClientDoesNotOpenModal(t *testing.T) {
	a := sampleApp("en", 90, 28)
	a.tab, a.groupIdx, a.nodeIdx = tabProxies, 0, 0
	a.render()
	a.handleKey(keyEvent{kind: keyRune, r: 'T'})
	if a.modal != nil || a.notice == nil || !a.notice.isErr {
		t.Fatalf("T with nil client should report an error notice without a modal: modal=%#v notice=%#v", a.modal, a.notice)
	}
}
