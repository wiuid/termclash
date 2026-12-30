package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/core"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/profile"
	"github.com/termclash/termclash/internal/rpc"
)

func errorCode(err error) apperr.Code {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// stubCores embeds *core.Manager so it satisfies coreAPI, then overrides only
// the three new request methods exercised by these dispatch tests.
type stubCores struct {
	*core.Manager
	snapshot    model.ConnectionSnapshot
	snapshotErr error
	closeErr    error
	closedIDs   []string
	endpoint    model.ProxyEndpoint
	endpointErr error

	activeInfo       *model.ActiveInfo
	lastExit         *model.LastExit
	coreInfos        []model.CoreInfo
	lastProfileID    string
	systemProxy      model.SystemProxyStatus
	systemProxyCalls []bool
	systemProxyErr   error
	dashboard        model.DashboardSnapshot
	dashboardErr     error
	setModes         []string
	setProxyModeErr  error
}

func (s *stubCores) Connections(context.Context) (model.ConnectionSnapshot, error) {
	if s.snapshotErr != nil {
		return model.ConnectionSnapshot{}, s.snapshotErr
	}
	return s.snapshot, nil
}

func (s *stubCores) CloseConnection(_ context.Context, id string) error {
	if s.closeErr != nil {
		return s.closeErr
	}
	s.closedIDs = append(s.closedIDs, id)
	return nil
}

func (s *stubCores) ProxyEndpoint(context.Context) (model.ProxyEndpoint, error) {
	if s.endpointErr != nil {
		return model.ProxyEndpoint{}, s.endpointErr
	}
	return s.endpoint, nil
}

func (s *stubCores) ActiveInfo() *model.ActiveInfo { return s.activeInfo }
func (s *stubCores) LastExit() *model.LastExit     { return s.lastExit }
func (s *stubCores) ListInfos() []model.CoreInfo   { return s.coreInfos }
func (s *stubCores) LastProfileID() string         { return s.lastProfileID }

func (s *stubCores) SystemProxyStatus() model.SystemProxyStatus { return s.systemProxy }

func (s *stubCores) SetSystemProxy(enabled bool) (model.SystemProxyStatus, error) {
	if s.systemProxyErr != nil {
		return model.SystemProxyStatus{}, s.systemProxyErr
	}
	s.systemProxyCalls = append(s.systemProxyCalls, enabled)
	return s.systemProxy, nil
}

func (s *stubCores) Dashboard(context.Context) (model.DashboardSnapshot, error) {
	if s.dashboardErr != nil {
		return model.DashboardSnapshot{}, s.dashboardErr
	}
	return s.dashboard, nil
}

func (s *stubCores) SetProxyMode(_ context.Context, mode string) error {
	if s.setProxyModeErr != nil {
		return s.setProxyModeErr
	}
	// Mirror core.Manager validation so service dispatch can be tested without a core.
	if !model.ValidProxyMode(strings.TrimSpace(mode)) {
		return apperr.New(apperr.CodeInvalidArgument, "proxy mode must be one of rule, global or direct")
	}
	s.setModes = append(s.setModes, strings.TrimSpace(mode))
	return nil
}

func TestDispatchRequestsSnapshotCloseAndProxyEndpoint(t *testing.T) {
	start := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	wantSnap := model.ConnectionSnapshot{
		UploadTotal:   11,
		DownloadTotal: 22,
		Connections: []model.Connection{{
			ID: "conn/1", Network: "tcp", Host: "example.com", Upload: 3, Download: 4, Start: start,
		}},
	}
	wantEndpoint := model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"}
	stub := &stubCores{snapshot: wantSnap, endpoint: wantEndpoint}
	svc := &Service{cores: stub, logger: quietLogger()}
	ctx := context.Background()

	got, err := svc.Dispatch(ctx, rpc.MethodRequestsSnapshot, nil)
	if err != nil {
		t.Fatalf("requests.snapshot: %v", err)
	}
	snap, ok := got.(model.ConnectionSnapshot)
	if !ok {
		t.Fatalf("requests.snapshot result type = %T, want model.ConnectionSnapshot", got)
	}
	if !reflect.DeepEqual(snap, wantSnap) {
		t.Errorf("requests.snapshot = %#v, want %#v", snap, wantSnap)
	}

	got, err = svc.Dispatch(ctx, rpc.MethodRequestsClose, json.RawMessage(`{"id":"conn/1"}`))
	if err != nil {
		t.Fatalf("requests.close: %v", err)
	}
	wantResult := model.OperationResult{Message: "connection closed", Changed: true}
	if got != wantResult {
		t.Errorf("requests.close = %#v, want %#v", got, wantResult)
	}
	if len(stub.closedIDs) != 1 || stub.closedIDs[0] != "conn/1" {
		t.Errorf("close ids passed to core manager = %v, want [conn/1]", stub.closedIDs)
	}

	got, err = svc.Dispatch(ctx, rpc.MethodProxyEndpoint, nil)
	if err != nil {
		t.Fatalf("proxy.endpoint: %v", err)
	}
	endpoint, ok := got.(model.ProxyEndpoint)
	if !ok {
		t.Fatalf("proxy.endpoint result type = %T, want model.ProxyEndpoint", got)
	}
	if endpoint != wantEndpoint {
		t.Errorf("proxy.endpoint = %#v, want %#v", endpoint, wantEndpoint)
	}
}

func TestDispatchNewRequestMethodsValidateCloseID(t *testing.T) {
	stub := &stubCores{}
	svc := &Service{cores: stub, logger: quietLogger()}
	ctx := context.Background()
	for _, raw := range []json.RawMessage{
		nil,
		json.RawMessage(`null`),
		json.RawMessage(`{}`),
		json.RawMessage(`{"id":""}`),
		json.RawMessage(`{"id":"   "}`),
	} {
		if _, err := svc.Dispatch(ctx, rpc.MethodRequestsClose, raw); errorCode(err) != apperr.CodeInvalidArgument {
			t.Errorf("requests.close params %q: got %v, want invalid_argument", raw, err)
		}
	}
	if _, err := svc.Dispatch(ctx, rpc.MethodRequestsClose, json.RawMessage(`{`)); errorCode(err) != apperr.CodeInvalidArgument {
		t.Errorf("malformed requests.close params: got %v, want invalid_argument", err)
	}
	if len(stub.closedIDs) != 0 {
		t.Errorf("invalid requests.close calls reached the core manager: %v", stub.closedIDs)
	}
}

func TestDispatchNewRequestMethodsPropagateCoreErrors(t *testing.T) {
	stub := &stubCores{
		snapshotErr: apperr.New(apperr.CodeFailedPrecondition, "snapshot failed"),
		closeErr:    apperr.New(apperr.CodeNotFound, "connection not found"),
		endpointErr: apperr.New(apperr.CodeUnsupported, "no local endpoint"),
	}
	svc := &Service{cores: stub, logger: quietLogger()}
	ctx := context.Background()

	if _, err := svc.Dispatch(ctx, rpc.MethodRequestsSnapshot, nil); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("requests.snapshot error = %v, want failed_precondition", err)
	}
	if _, err := svc.Dispatch(ctx, rpc.MethodRequestsClose, json.RawMessage(`{"id":"gone"}`)); errorCode(err) != apperr.CodeNotFound {
		t.Errorf("requests.close error = %v, want not_found", err)
	}
	if _, err := svc.Dispatch(ctx, rpc.MethodProxyEndpoint, nil); errorCode(err) != apperr.CodeUnsupported {
		t.Errorf("proxy.endpoint error = %v, want unsupported", err)
	}
}

func TestNewRequestMethodsWithoutActiveCore(t *testing.T) {
	app, err := NewApp(paths.New(t.TempDir(), ""), quietLogger())
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	ctx := context.Background()

	if _, err := app.Service.Dispatch(ctx, rpc.MethodRequestsSnapshot, nil); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("requests.snapshot without active core: got %v, want failed_precondition", err)
	}
	if _, err := app.Service.Dispatch(ctx, rpc.MethodRequestsClose, json.RawMessage(`{"id":"conn-1"}`)); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("requests.close without active core: got %v, want failed_precondition", err)
	}
	if _, err := app.Service.Dispatch(ctx, rpc.MethodProxyEndpoint, nil); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("proxy.endpoint without active core: got %v, want failed_precondition", err)
	}
	// The id check runs before the active-core lookup.
	if _, err := app.Service.Dispatch(ctx, rpc.MethodRequestsClose, json.RawMessage(`{"id":""}`)); errorCode(err) != apperr.CodeInvalidArgument {
		t.Errorf("requests.close with empty id: got %v, want invalid_argument", err)
	}
	// The new methods are on the allowlist; unrelated methods stay rejected.
	if _, err := app.Service.Dispatch(ctx, rpc.MethodRequestsClose, json.RawMessage(`{`)); errorCode(err) != apperr.CodeInvalidArgument {
		t.Errorf("requests.close with malformed params: got %v, want invalid_argument", err)
	}
	// Snapshot/endpoint do not spuriously accept a close-style body: they ignore
	// params and still fail on the missing active core.
	if _, err := app.Service.Dispatch(ctx, rpc.MethodRequestsSnapshot, json.RawMessage(`{"id":"x"}`)); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("requests.snapshot with extra params: got %v, want failed_precondition", err)
	}
}

func TestDispatchDashboardAndV2Setters(t *testing.T) {
	start := time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)
	wantDashboard := model.DashboardSnapshot{
		Traffic: model.TrafficMonitor{
			Up: 10, Down: 20, UpPeak: 30, DownPeak: 40, UpTotal: 50, DownTotal: 60,
			Samples: []model.TrafficSample{{Time: start, Up: 10, Down: 20}},
		},
		Connections: model.ConnectionSnapshot{
			UploadTotal: 50, DownloadTotal: 60,
			Connections: []model.Connection{{ID: "c1", Host: "example.com"}},
		},
		Mode:        model.ProxyMode{Supported: true, Mode: "rule", Modes: []string{"rule", "global", "direct"}},
		SystemProxy: model.SystemProxyStatus{Enabled: true, Applied: true, Path: "/etc/profile.d/termclash-proxy.sh"},
	}
	wantSystemProxy := model.SystemProxyStatus{Enabled: true, Applied: false, Path: "/tmp/termclash-proxy.sh", Reason: "no active core"}
	stub := &stubCores{dashboard: wantDashboard, systemProxy: wantSystemProxy}
	svc := &Service{cores: stub, logger: quietLogger()}
	ctx := context.Background()

	got, err := svc.Dispatch(ctx, rpc.MethodDashboardSnapshot, nil)
	if err != nil {
		t.Fatalf("dashboard.snapshot: %v", err)
	}
	dashboard, ok := got.(model.DashboardSnapshot)
	if !ok {
		t.Fatalf("dashboard.snapshot result type = %T, want model.DashboardSnapshot", got)
	}
	if !reflect.DeepEqual(dashboard, wantDashboard) {
		t.Errorf("dashboard.snapshot = %#v, want %#v", dashboard, wantDashboard)
	}

	got, err = svc.Dispatch(ctx, rpc.MethodProxyModeSet, json.RawMessage(`{"mode":"global"}`))
	if err != nil {
		t.Fatalf("proxy.mode.set: %v", err)
	}
	wantModeResult := model.OperationResult{Message: "proxy mode updated", Changed: true}
	if got != wantModeResult {
		t.Errorf("proxy.mode.set = %#v, want %#v", got, wantModeResult)
	}
	if !reflect.DeepEqual(stub.setModes, []string{"global"}) {
		t.Errorf("modes passed to core manager = %v, want [global]", stub.setModes)
	}

	got, err = svc.Dispatch(ctx, rpc.MethodSystemProxySet, json.RawMessage(`{"enabled":true}`))
	if err != nil {
		t.Fatalf("system.proxy.set(true): %v", err)
	}
	status, ok := got.(model.SystemProxyStatus)
	if !ok {
		t.Fatalf("system.proxy.set result type = %T, want model.SystemProxyStatus", got)
	}
	if status != wantSystemProxy {
		t.Errorf("system.proxy.set(true) = %#v, want %#v", status, wantSystemProxy)
	}

	// enabled is not omitempty: an explicit false must reach SetSystemProxy(false).
	if _, err := svc.Dispatch(ctx, rpc.MethodSystemProxySet, json.RawMessage(`{"enabled":false}`)); err != nil {
		t.Fatalf("system.proxy.set(false): %v", err)
	}
	// Missing or null params decode to the zero value (disabled).
	if _, err := svc.Dispatch(ctx, rpc.MethodSystemProxySet, nil); err != nil {
		t.Fatalf("system.proxy.set(nil): %v", err)
	}
	if !reflect.DeepEqual(stub.systemProxyCalls, []bool{true, false, false}) {
		t.Errorf("SetSystemProxy calls = %v, want [true false false]", stub.systemProxyCalls)
	}
}

func TestDispatchV2SettersValidateParams(t *testing.T) {
	stub := &stubCores{}
	svc := &Service{cores: stub, logger: quietLogger()}
	ctx := context.Background()
	for _, raw := range []json.RawMessage{
		nil,
		json.RawMessage(`null`),
		json.RawMessage(`{}`),
		json.RawMessage(`{"mode":""}`),
		json.RawMessage(`{"mode":"RULE"}`),
		json.RawMessage(`{"mode":"script"}`),
	} {
		if _, err := svc.Dispatch(ctx, rpc.MethodProxyModeSet, raw); errorCode(err) != apperr.CodeInvalidArgument {
			t.Errorf("proxy.mode.set params %q: got %v, want invalid_argument", raw, err)
		}
	}
	if _, err := svc.Dispatch(ctx, rpc.MethodProxyModeSet, json.RawMessage(`{`)); errorCode(err) != apperr.CodeInvalidArgument {
		t.Errorf("malformed proxy.mode.set params: got %v, want invalid_argument", err)
	}
	if len(stub.setModes) != 0 {
		t.Errorf("invalid proxy.mode.set calls reached the core manager: %v", stub.setModes)
	}

	for _, raw := range []json.RawMessage{
		json.RawMessage(`{`),
		json.RawMessage(`[]`),
		json.RawMessage(`{"enabled":"yes"}`),
	} {
		if _, err := svc.Dispatch(ctx, rpc.MethodSystemProxySet, raw); errorCode(err) != apperr.CodeInvalidArgument {
			t.Errorf("system.proxy.set params %q: got %v, want invalid_argument", raw, err)
		}
	}
	if len(stub.systemProxyCalls) != 0 {
		t.Errorf("invalid system.proxy.set calls reached the core manager: %v", stub.systemProxyCalls)
	}
}

func TestDispatchV2MethodsPropagateCoreErrors(t *testing.T) {
	stub := &stubCores{
		dashboardErr:    apperr.New(apperr.CodeFailedPrecondition, "dashboard failed"),
		setProxyModeErr: apperr.New(apperr.CodeUnsupported, "mode unsupported"),
		systemProxyErr:  apperr.New(apperr.CodeFailedPrecondition, "no local listener"),
	}
	svc := &Service{cores: stub, logger: quietLogger()}
	ctx := context.Background()

	if _, err := svc.Dispatch(ctx, rpc.MethodDashboardSnapshot, nil); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("dashboard.snapshot error = %v, want failed_precondition", err)
	}
	if _, err := svc.Dispatch(ctx, rpc.MethodProxyModeSet, json.RawMessage(`{"mode":"rule"}`)); errorCode(err) != apperr.CodeUnsupported {
		t.Errorf("proxy.mode.set error = %v, want unsupported", err)
	}
	if _, err := svc.Dispatch(ctx, rpc.MethodSystemProxySet, json.RawMessage(`{"enabled":true}`)); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("system.proxy.set error = %v, want failed_precondition", err)
	}
}

func TestStatusIncludesLastProfileAndSystemProxy(t *testing.T) {
	p := paths.New(t.TempDir(), "")
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	profiles, err := profile.NewManager(p, nil, nil, nil, quietLogger())
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	wantSP := model.SystemProxyStatus{Enabled: true, Applied: true, Path: "/tmp/termclash-proxy.sh"}
	stub := &stubCores{
		activeInfo:    &model.ActiveInfo{Core: model.CoreMihomo, ProfileID: "p_abc123", ProfileName: "home"},
		coreInfos:     []model.CoreInfo{{Core: model.CoreMihomo}, {Core: model.CoreSingBox}},
		lastProfileID: "p_abc123",
		systemProxy:   wantSP,
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc := &Service{profiles: profiles, cores: stub, logger: quietLogger(), startedAt: start, daemonVersion: "test-version"}

	got, err := svc.Dispatch(context.Background(), rpc.MethodStatusGet, nil)
	if err != nil {
		t.Fatalf("status.get: %v", err)
	}
	st, ok := got.(model.Status)
	if !ok {
		t.Fatalf("status.get result type = %T", got)
	}
	if st.LastProfileID != "p_abc123" {
		t.Errorf("Status.LastProfileID = %q, want p_abc123", st.LastProfileID)
	}
	if st.SystemProxy != wantSP {
		t.Errorf("Status.SystemProxy = %#v, want %#v", st.SystemProxy, wantSP)
	}
	if st.Active == nil || st.Active.ProfileID != "p_abc123" {
		t.Errorf("Status.Active = %#v", st.Active)
	}
	if st.Version != "test-version" || !st.StartedAt.Equal(start) || len(st.Cores) != 2 {
		t.Errorf("Status other fields = %#v", st)
	}
}

func TestNewV2MethodsWithoutActiveCore(t *testing.T) {
	app, err := NewApp(paths.New(t.TempDir(), ""), quietLogger())
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	ctx := context.Background()

	if _, err := app.Service.Dispatch(ctx, rpc.MethodDashboardSnapshot, nil); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("dashboard.snapshot without active core: got %v, want failed_precondition", err)
	}
	if _, err := app.Service.Dispatch(ctx, rpc.MethodProxyModeSet, json.RawMessage(`{"mode":"rule"}`)); errorCode(err) != apperr.CodeFailedPrecondition {
		t.Errorf("proxy.mode.set without active core: got %v, want failed_precondition", err)
	}
	if _, err := app.Service.Dispatch(ctx, rpc.MethodProxyModeSet, json.RawMessage(`{"mode":"bogus"}`)); errorCode(err) != apperr.CodeInvalidArgument {
		t.Errorf("proxy.mode.set with invalid mode: got %v, want invalid_argument", err)
	}
	if _, err := app.Service.Dispatch(ctx, rpc.MethodProxyModeSet, json.RawMessage(`{`)); errorCode(err) != apperr.CodeInvalidArgument {
		t.Errorf("proxy.mode.set with malformed params: got %v, want invalid_argument", err)
	}

	// status.get always carries the new fields; a fresh daemon has no last
	// profile and a disabled (not applied) system-proxy status with a path.
	res, err := app.Service.Dispatch(ctx, rpc.MethodStatusGet, nil)
	if err != nil {
		t.Fatalf("status.get: %v", err)
	}
	st := res.(model.Status)
	if st.LastProfileID != "" {
		t.Errorf("fresh Status.LastProfileID = %q, want empty", st.LastProfileID)
	}
	if st.SystemProxy.Enabled || st.SystemProxy.Applied || st.SystemProxy.Reason != "" {
		t.Errorf("fresh Status.SystemProxy = %#v, want disabled and not applied", st.SystemProxy)
	}
	if st.SystemProxy.Path != app.Paths.Root+"/profile.d/termclash-proxy.sh" {
		t.Errorf("fresh Status.SystemProxy.Path = %q, want %q", st.SystemProxy.Path, app.Paths.Root+"/profile.d/termclash-proxy.sh")
	}
}
