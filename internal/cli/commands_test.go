package cli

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

type stubCall struct {
	method string
	params json.RawMessage
}

type stubHandler struct {
	mu    sync.Mutex
	calls []stubCall
	fn    func(method string, params json.RawMessage) (any, error)
}

func (h *stubHandler) Dispatch(_ context.Context, method string, params json.RawMessage) (any, error) {
	h.mu.Lock()
	h.calls = append(h.calls, stubCall{method: method, params: append(json.RawMessage(nil), params...)})
	h.mu.Unlock()
	return h.fn(method, params)
}

func (h *stubHandler) recorded() []stubCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]stubCall, len(h.calls))
	copy(out, h.calls)
	return out
}

func startStubDaemon(t *testing.T, handler rpc.Handler) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "stub.sock")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := daemon.NewServer(sock, handler, logger, true)
	if err := srv.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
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
	return sock
}

func decodeParam[T any](raw json.RawMessage) (T, error) {
	var out T
	err := json.Unmarshal(raw, &out)
	return out, err
}

func TestDashboardTrafficRequestsAndSystemProxyCommands(t *testing.T) {
	connection := model.Connection{
		ID: "conn-full-id-123", Network: "tcp", Type: "tcp", Host: "example.com", DestinationPort: 443,
		Chains: []string{"HK 01", "Proxy"}, Upload: 3, Download: 4, Rule: "DOMAIN", RulePayload: "example.com",
	}
	connections := model.ConnectionSnapshot{UploadTotal: 3, DownloadTotal: 4, Connections: []model.Connection{connection}}
	dashboard := model.DashboardSnapshot{
		Traffic:     model.TrafficMonitor{Up: 120, Down: 340, UpPeak: 200, DownPeak: 500},
		Connections: connections,
		Mode:        model.ProxyMode{Supported: true, Mode: "rule", Modes: []string{"rule", "global", "direct"}},
		SystemProxy: model.SystemProxyStatus{Enabled: true, Applied: true, Path: "/etc/profile.d/termclash-proxy.sh"},
	}
	status := model.Status{
		Version: "test", ProfileCount: 1,
		Active:      &model.ActiveInfo{Core: model.CoreMihomo, ProfileID: "p1", ProfileName: "home", PID: 42, APIAddr: "127.0.0.1:9000", Version: "v1"},
		SystemProxy: dashboard.SystemProxy,
	}
	var mu sync.Mutex
	var modeSet string
	var proxyCalls []bool
	handler := &stubHandler{fn: func(method string, params json.RawMessage) (any, error) {
		switch method {
		case rpc.MethodStatusGet:
			return status, nil
		case rpc.MethodProxyModeGet:
			return dashboard.Mode, nil
		case rpc.MethodDashboardSnapshot:
			return dashboard, nil
		case rpc.MethodRequestsSnapshot:
			return connections, nil
		case rpc.MethodRequestsClose:
			p, err := decodeParam[rpc.IDParams](params)
			if err != nil {
				return nil, apperr.New(apperr.CodeInvalidArgument, "decode params: %s", err)
			}
			return model.OperationResult{Message: "connection closed", Changed: p.ID == connection.ID}, nil
		case rpc.MethodSystemProxySet:
			p, err := decodeParam[rpc.SetSystemProxyParams](params)
			if err != nil {
				return nil, apperr.New(apperr.CodeInvalidArgument, "decode params: %s", err)
			}
			mu.Lock()
			proxyCalls = append(proxyCalls, p.Enabled)
			mu.Unlock()
			return model.SystemProxyStatus{Enabled: p.Enabled, Applied: p.Enabled, Path: "/etc/profile.d/termclash-proxy.sh"}, nil
		case rpc.MethodProxyModeSet:
			p, err := decodeParam[rpc.ModeParams](params)
			if err != nil {
				return nil, apperr.New(apperr.CodeInvalidArgument, "decode params: %s", err)
			}
			mu.Lock()
			modeSet = p.Mode
			mu.Unlock()
			return model.OperationResult{Message: "proxy mode updated", Changed: true}, nil
		default:
			return nil, apperr.New(apperr.CodeInvalidArgument, "unexpected method %s", method)
		}
	}}
	sock := startStubDaemon(t, handler)
	base := []string{"--socket", sock}

	code, out, errOut := runCLI(t, append(base, "--json", "dashboard")...)
	if code != 0 {
		t.Fatalf("dashboard exit=%d stderr=%s", code, errOut)
	}
	var gotDashboard dashboardOutput
	if err := json.Unmarshal([]byte(out), &gotDashboard); err != nil {
		t.Fatalf("dashboard JSON: %v (%s)", err, out)
	}
	if gotDashboard.Dashboard == nil || gotDashboard.Status.Active == nil || gotDashboard.Dashboard.Mode.Mode != "rule" {
		t.Fatalf("unexpected dashboard JSON: %#v", gotDashboard)
	}
	code, out, errOut = runCLI(t, append(base, "dashboard")...)
	if code != 0 || !strings.Contains(out, "Mode      rule") || !strings.Contains(out, "Traffic   up 120 B/s") {
		t.Fatalf("dashboard human exit=%d out=%q stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, append(base, "--json", "requests")...)
	if code != 0 {
		t.Fatalf("requests list exit=%d stderr=%s", code, errOut)
	}
	var gotConnections model.ConnectionSnapshot
	if err := json.Unmarshal([]byte(out), &gotConnections); err != nil || len(gotConnections.Connections) != 1 {
		t.Fatalf("requests JSON: %v (%s)", err, out)
	}
	code, out, errOut = runCLI(t, append(base, "requests", "list")...)
	if code != 0 || !strings.Contains(out, "conn-full-id-123") || !strings.Contains(out, "example.com:443") {
		t.Fatalf("requests human exit=%d out=%q stderr=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, append(base, "requests", "close", "conn-full-id-123")...)
	if code != 0 || !strings.Contains(out, "conn-full-id-123") {
		t.Fatalf("requests close exit=%d out=%q stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, append(base, "--json", "traffic")...)
	if code != 0 || json.Unmarshal([]byte(out), &gotConnections) != nil {
		t.Fatalf("traffic JSON exit=%d out=%s stderr=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, append(base, "traffic")...)
	if code != 0 || !strings.Contains(out, "Active connections - by target:") || !strings.Contains(out, "HK 01") {
		t.Fatalf("traffic human exit=%d out=%q stderr=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, append(base, "--json", "system-proxy", "status")...)
	if code != 0 || json.Unmarshal([]byte(out), &dashboard.SystemProxy) != nil || !dashboard.SystemProxy.Enabled {
		t.Fatalf("system-proxy status exit=%d out=%s stderr=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, append(base, "system-proxy", "on")...)
	if code != 0 || !strings.Contains(out, "enabled") {
		t.Fatalf("system-proxy on exit=%d out=%q stderr=%s", code, out, errOut)
	}
	code, _, errOut = runCLI(t, append(base, "system-proxy", "off")...)
	if code != 0 {
		t.Fatalf("system-proxy off exit=%d stderr=%s", code, errOut)
	}

	code, out, errOut = runCLI(t, append(base, "--json", "proxy", "mode")...)
	var gotMode model.ProxyMode
	if code != 0 || json.Unmarshal([]byte(out), &gotMode) != nil || gotMode.Mode != "rule" {
		t.Fatalf("proxy mode JSON exit=%d out=%s stderr=%s", code, out, errOut)
	}
	code, _, errOut = runCLI(t, append(base, "proxy", "mode", "global")...)
	if code != 0 {
		t.Fatalf("proxy mode set exit=%d stderr=%s", code, errOut)
	}
	code, _, _ = runCLI(t, append(base, "proxy", "mode", "bogus")...)
	if code != 2 {
		t.Fatalf("invalid proxy mode exit=%d, want 2", code)
	}

	mu.Lock()
	if modeSet != "global" || len(proxyCalls) != 2 || proxyCalls[0] != true || proxyCalls[1] != false {
		t.Errorf("recorded mode=%q proxyCalls=%v", modeSet, proxyCalls)
	}
	mu.Unlock()
	var closeID string
	for _, call := range handler.recorded() {
		if call.method == rpc.MethodRequestsClose {
			p, err := decodeParam[rpc.IDParams](call.params)
			if err != nil {
				t.Fatalf("decode close params: %v", err)
			}
			closeID = p.ID
		}
	}
	if closeID != connection.ID {
		t.Errorf("requests.close id = %q, want %q", closeID, connection.ID)
	}
}

func TestProxyNodesFullAndCurrent(t *testing.T) {
	longName := "Very Long Node Name With Country Flag And Extra Characters 01"
	handler := &stubHandler{fn: func(method string, _ json.RawMessage) (any, error) {
		if method != rpc.MethodProxyGroups {
			return nil, apperr.New(apperr.CodeInvalidArgument, "unexpected method %s", method)
		}
		return model.ProxySnapshot{Available: true, Groups: []model.ProxyGroup{{
			Name: "Proxies", Type: "Selector", Now: longName, Selectable: true,
			Nodes: []model.ProxyNode{{Name: longName, Type: "Shadowsocks", Latency: 42, Alive: true, Status: model.ProxyNodeAlive}},
		}}}, nil
	}}
	sock := startStubDaemon(t, handler)
	code, out, errOut := runCLI(t, "--socket", sock, "--json", "proxy", "nodes")
	if code != 0 {
		t.Fatalf("proxy nodes JSON exit=%d stderr=%s", code, errOut)
	}
	var rows []proxyNodeRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || !rows[0].Current || rows[0].Node != longName {
		t.Fatalf("proxy nodes JSON = %s (%v)", out, err)
	}
	code, out, errOut = runCLI(t, "--socket", sock, "proxy", "nodes", "--full")
	if code != 0 || !strings.Contains(out, longName) || !strings.Contains(out, "CURRENT") || strings.Contains(out, "...") {
		t.Fatalf("proxy nodes --full exit=%d out=%q stderr=%s", code, out, errOut)
	}
}

func TestProxyTestAllCommand(t *testing.T) {
	groups := []model.ProxyGroup{
		{Name: "Proxies", Type: "Selector", Nodes: []model.ProxyNode{{Name: "Auto", Type: "URLTest"}}},
		{Name: "GLOBAL", Type: "Selector"},
	}
	for i := 0; i < 10; i++ {
		groups[0].Nodes = append(groups[0].Nodes, model.ProxyNode{Name: nodeName(i), Type: "Shadowsocks"})
	}
	groups[0].Nodes = append(groups[0].Nodes, model.ProxyNode{Name: nodeName(0), Type: "Shadowsocks"})
	groups[1].Nodes = append(groups[1].Nodes,
		model.ProxyNode{Name: nodeName(9), Type: "Trojan"},
		model.ProxyNode{Name: "fail-error", Type: "Trojan"},
		model.ProxyNode{Name: "fail-zero", Type: "Trojan"},
	)
	var mu sync.Mutex
	active, maxActive := 0, 0
	var urls []string
	handler := &stubHandler{fn: func(method string, params json.RawMessage) (any, error) {
		switch method {
		case rpc.MethodProxyGroups:
			return model.ProxySnapshot{Available: true, Groups: groups}, nil
		case rpc.MethodProxyTest:
			var p rpc.ProxyTestParams
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, apperr.New(apperr.CodeInvalidArgument, "invalid proxy test params")
			}
			mu.Lock()
			active++
			if active > maxActive {
				maxActive = active
			}
			urls = append(urls, p.URL)
			mu.Unlock()
			time.Sleep(15 * time.Millisecond)
			mu.Lock()
			active--
			mu.Unlock()
			switch p.Node {
			case "fail-error":
				return nil, apperr.New(apperr.CodeFailedPrecondition, "simulated timeout")
			case "fail-zero":
				return rpc.TestResult{Group: p.Group, Node: p.Node, URL: p.URL, LatencyMS: 0}, nil
			default:
				latency := 100
				if p.Node == nodeName(9) {
					latency = 25
				}
				return rpc.TestResult{Group: p.Group, Node: p.Node, URL: p.URL, LatencyMS: latency}, nil
			}
		default:
			return nil, apperr.New(apperr.CodeInvalidArgument, "unexpected method %s", method)
		}
	}}
	sock := startStubDaemon(t, handler)
	code, out, errOut := runCLI(t, "--socket", sock, "--json", "proxy", "test-all", "--url", "https://example.test/ping")
	if code != 0 {
		t.Fatalf("proxy test-all exit=%d stderr=%s", code, errOut)
	}
	var rows []proxyTestAllRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("proxy test-all JSON: %v (%s)", err, out)
	}
	if len(rows) != 12 {
		t.Fatalf("proxy test-all returned %d rows, want 12 unique concrete nodes: %#v", len(rows), rows)
	}
	for i, row := range rows {
		if row.Node == "Auto" {
			t.Fatalf("nested group Auto was tested: %#v", row)
		}
		if i < 10 {
			if !row.Alive || row.Status != string(model.ProxyNodeAlive) || row.LatencyMS <= 0 {
				t.Fatalf("row %d should be measured: %#v", i, row)
			}
			if i > 0 && rows[i-1].LatencyMS > row.LatencyMS {
				t.Fatalf("rows not sorted by latency: %#v", rows)
			}
		} else if row.Alive || row.LatencyMS != -1 || row.Status != string(model.ProxyNodeFailed) || row.Error == "" {
			t.Fatalf("row %d should be failed: %#v", i, row)
		}
	}
	if rows[0].Node != nodeName(9) {
		t.Errorf("fastest row = %q, want %q", rows[0].Node, nodeName(9))
	}
	mu.Lock()
	gotMax, gotURLs := maxActive, append([]string(nil), urls...)
	mu.Unlock()
	if gotMax > 8 || gotMax < 2 {
		t.Errorf("test-all concurrency = %d, want 2..8", gotMax)
	}
	if len(gotURLs) != 12 {
		t.Errorf("proxy.test calls = %d, want 12", len(gotURLs))
	}
	for _, got := range gotURLs {
		if got != "https://example.test/ping" {
			t.Errorf("proxy.test URL = %q, want custom URL", got)
		}
	}
}

func TestCollectProxyTestTargetsFallback(t *testing.T) {
	groups := []model.ProxyGroup{{
		Name: "GLOBAL", Type: "Selector",
		Nodes: []model.ProxyNode{{Name: "Auto", Type: "URLTest"}, {Name: "Auto", Type: "URLTest"}},
	}}
	targets := collectProxyTestTargets(groups)
	if len(targets) != 1 || targets[0].Node != "Auto" || targets[0].Group != "GLOBAL" {
		t.Fatalf("fallback targets = %#v", targets)
	}
}

func TestCoreStartAutoSelection(t *testing.T) {
	p1 := model.Profile{ID: "p1", Name: "one", CoreType: model.CoreMihomo}
	p2 := model.Profile{ID: "p2", Name: "two", CoreType: model.CoreMihomo}
	cases := []struct {
		name      string
		status    model.Status
		profiles  []model.Profile
		wantRef   string
		wantExit  int
		wantError string
	}{
		{name: "last used", status: model.Status{LastProfileID: "p2"}, profiles: []model.Profile{p1, p2}, wantRef: "p2"},
		{name: "only profile", profiles: []model.Profile{p1}, wantRef: "p1"},
		{name: "ambiguous", profiles: []model.Profile{p1, p2}, wantExit: 2, wantError: "multiple profiles"},
		{name: "no profiles", wantExit: 5, wantError: "no profile to start"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotRef string
			var refMu sync.Mutex
			handler := &stubHandler{fn: func(method string, params json.RawMessage) (any, error) {
				switch method {
				case rpc.MethodStatusGet:
					return tc.status, nil
				case rpc.MethodProfileList:
					return tc.profiles, nil
				case rpc.MethodCoreStart:
					p, err := decodeParam[rpc.RefParams](params)
					if err != nil {
						return nil, apperr.New(apperr.CodeInvalidArgument, "decode params: %s", err)
					}
					refMu.Lock()
					gotRef = p.Ref
					refMu.Unlock()
					return model.ActiveInfo{Core: model.CoreMihomo, ProfileID: p.Ref, ProfileName: p.Ref, PID: 1, APIAddr: "127.0.0.1:9000", Version: "v1"}, nil
				default:
					return nil, apperr.New(apperr.CodeInvalidArgument, "unexpected method %s", method)
				}
			}}
			sock := startStubDaemon(t, handler)
			code, out, errOut := runCLI(t, "--socket", sock, "core", "start")
			if code != tc.wantExit {
				t.Fatalf("exit=%d, want %d; out=%q stderr=%q", code, tc.wantExit, out, errOut)
			}
			if tc.wantExit != 0 {
				if !strings.Contains(errOut, tc.wantError) || !strings.Contains(errOut, "Hint:") {
					t.Fatalf("error output missing %q or hint: %q", tc.wantError, errOut)
				}
				return
			}
			refMu.Lock()
			got := gotRef
			refMu.Unlock()
			if got != tc.wantRef || !strings.Contains(out, "Started mihomo") {
				t.Fatalf("started ref=%q, want %q; output=%q", got, tc.wantRef, out)
			}
		})
	}
}

func nodeName(i int) string {
	return "node-" + string(rune('A'+i))
}
