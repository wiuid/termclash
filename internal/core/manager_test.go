package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/profile"
)

// fakeCoreAdapter is a real Adapter implementation with a deterministic health
// switch. Building a runtime from a config containing FAIL_HEALTH registers
// that secret as unhealthy, which lets tests force only the target launch to
// fail while the rollback launch (different secret, old config) succeeds.
type fakeCoreAdapter struct {
	core           model.CoreType
	mu             sync.Mutex
	failingSecrets map[string]bool
	validateCalls  int

	// Optional capability state used by the connection/endpoint tests.
	connections    model.ConnectionSnapshot
	connectionsErr error
	closeErr       error
	closedIDs      []string
	endpoint       model.ProxyEndpoint
	endpointErr    error
	endpointPaths  []string
}

func newFakeCoreAdapter(c model.CoreType) *fakeCoreAdapter {
	return &fakeCoreAdapter{core: c, failingSecrets: map[string]bool{}}
}

func (f *fakeCoreAdapter) Core() model.CoreType { return f.core }
func (f *fakeCoreAdapter) ConfigExtension() string {
	if f.core == model.CoreSingBox {
		return "json"
	}
	return "yaml"
}
func (f *fakeCoreAdapter) Validate(ctx context.Context, binary, configPath string) error {
	f.mu.Lock()
	f.validateCalls++
	f.mu.Unlock()
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if strings.Contains(string(data), "INVALID") {
		return apperr.New(apperr.CodeValidationFailed, "fake core rejected the configuration")
	}
	return nil
}
func (f *fakeCoreAdapter) BuildRuntime(sourcePath, destPath string, apiPort int, secret string) error {
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return err
	}
	if strings.Contains(string(data), "FAIL_HEALTH") {
		f.mu.Lock()
		f.failingSecrets[secret] = true
		f.mu.Unlock()
	}
	out := append([]byte(nil), data...)
	if strings.Contains(string(data), "FAIL_RUNTIME_VALIDATE") {
		out = append(out, []byte("\nINVALID runtime marker\n")...)
	}
	out = append(out, []byte("\n# runtime "+secret+"\n")...)
	return os.WriteFile(destPath, out, 0o600)
}
func (f *fakeCoreAdapter) RunArgs(runtimePath, workDir string) []string {
	return []string{"fake", runtimePath, workDir}
}
func (f *fakeCoreAdapter) VersionArgs() []string { return []string{"version"} }
func (f *fakeCoreAdapter) Version(ctx context.Context, binary string) (string, error) {
	return "fake " + f.core.String(), nil
}
func (f *fakeCoreAdapter) Health(ctx context.Context, addr, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failingSecrets[secret] {
		return errors.New("simulated failing health check")
	}
	return nil
}
func (f *fakeCoreAdapter) ProxyGroups(ctx context.Context, addr, secret string) (model.ProxySnapshot, error) {
	return model.ProxySnapshot{Available: true, Groups: []model.ProxyGroup{{
		Name: "GLOBAL", Type: "Selector", Now: "DIRECT", Selectable: true,
		Nodes: []model.ProxyNode{{Name: "DIRECT", Type: "Direct", Latency: -1}},
	}}}, nil
}
func (f *fakeCoreAdapter) SelectProxy(ctx context.Context, addr, secret, group, node string) error {
	return nil
}
func (f *fakeCoreAdapter) TestProxy(ctx context.Context, addr, secret, name, testURL string) (int, error) {
	return 42, nil
}
func (f *fakeCoreAdapter) Connections(ctx context.Context, addr, secret string) (model.ConnectionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connectionsErr != nil {
		return model.ConnectionSnapshot{}, f.connectionsErr
	}
	return f.connections, nil
}
func (f *fakeCoreAdapter) CloseConnection(ctx context.Context, addr, secret, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closeErr != nil {
		return f.closeErr
	}
	f.closedIDs = append(f.closedIDs, id)
	return nil
}
func (f *fakeCoreAdapter) LocalEndpoint(runtimePath string) (model.ProxyEndpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endpointPaths = append(f.endpointPaths, runtimePath)
	if f.endpointErr != nil {
		return model.ProxyEndpoint{}, f.endpointErr
	}
	return f.endpoint, nil
}

// adapterWithoutOptional exposes only the mandatory Adapter method set, so
// tests can verify the optional-capability fallbacks even though the fake
// adapter itself implements them.
type adapterWithoutOptional struct{ adapter.Adapter }

type fakeProcess struct {
	pid  int
	done chan error
	once sync.Once
}

func newFakeProcess(pid int) *fakeProcess {
	return &fakeProcess{pid: pid, done: make(chan error, 1)}
}
func (p *fakeProcess) PID() int           { return p.pid }
func (p *fakeProcess) Done() <-chan error { return p.done }
func (p *fakeProcess) finish(err error) {
	p.once.Do(func() {
		p.done <- err
		close(p.done)
	})
}
func (p *fakeProcess) Terminate() error {
	p.finish(nil)
	return nil
}
func (p *fakeProcess) Kill() error {
	p.finish(errors.New("killed"))
	return nil
}

type startRecorder struct {
	mu    sync.Mutex
	procs []*fakeProcess
}

func (s *startRecorder) start(binary string, args []string, workDir, logPath string) (Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := newFakeProcess(1000 + len(s.procs) + 1)
	s.procs = append(s.procs, p)
	return p, nil
}
func (s *startRecorder) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.procs)
}
func (s *startRecorder) proc(i int) *fakeProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs[i]
}

type coreEnv struct {
	p         paths.Paths
	profiles  *profile.Manager
	installer *Installer
	m         *Manager
	adapters  map[model.CoreType]adapter.Adapter
	starter   *startRecorder
	mihomo    *fakeCoreAdapter
	singbox   *fakeCoreAdapter
}

func newCoreEnv(t *testing.T) *coreEnv {
	t.Helper()
	p := paths.New(t.TempDir(), "")
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mihomo := newFakeCoreAdapter(model.CoreMihomo)
	singbox := newFakeCoreAdapter(model.CoreSingBox)
	adapters := map[model.CoreType]adapter.Adapter{
		model.CoreMihomo:  mihomo,
		model.CoreSingBox: singbox,
	}
	installer := NewInstaller(p, adapters, logger)
	installTestCore(t, installer, model.CoreMihomo, "v9.9.9")
	installTestCore(t, installer, model.CoreSingBox, "v8.8.8")
	var cm *Manager
	profiles, err := profile.NewManager(p, adapters, func(coreType model.CoreType) (string, error) {
		bin, _, err := installer.BinaryFor(coreType)
		return bin, err
	}, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	cm, err = NewManager(p, profiles, installer, adapters, logger)
	if err != nil {
		t.Fatal(err)
	}
	rec := &startRecorder{}
	cm.starter = rec.start
	cm.healthTimeout = 350 * time.Millisecond
	cm.stopTimeout = 300 * time.Millisecond
	return &coreEnv{p: p, profiles: profiles, installer: installer, m: cm, adapters: adapters, starter: rec, mihomo: mihomo, singbox: singbox}
}

func installTestCore(t *testing.T, inst *Installer, c model.CoreType, ver string) {
	t.Helper()
	dir := inst.versionDir(c, ver)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inst.binaryPath(c, ver), []byte("#!/bin/fake\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := installedMeta{Core: c, Version: ver, BinarySHA256: strings.Repeat("0", 64)}
	data, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(inst.versionDir(c, ver)+"/meta.json", data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e *coreEnv) add(t *testing.T, name, content string, coreType model.CoreType) model.Profile {
	t.Helper()
	p, err := e.profiles.Import(context.Background(), name, name+".yaml", []byte(content), coreType)
	if err != nil {
		t.Fatalf("import %s: %v", name, err)
	}
	return p
}

func (e *coreEnv) activeState(t *testing.T) *model.ActiveRuntime {
	t.Helper()
	data, err := os.ReadFile(e.p.StateFile)
	if err != nil {
		return nil
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatalf("state is not valid JSON: %v", err)
	}
	return st.Active
}

func codeOf(err error) apperr.Code {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met before timeout")
}

func TestStartStopPersistsOnlyOneActiveCore(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\nrules:\n  - MATCH,DIRECT\n", model.CoreMihomo)
	info, err := env.m.Start(ctx, p.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if info.Core != model.CoreMihomo || info.ProfileID != p.ID || info.ProfileName != "home" || info.PID <= 0 {
		t.Fatalf("unexpected active info: %#v", info)
	}
	if !strings.HasPrefix(info.APIAddr, "127.0.0.1:") {
		t.Fatalf("API is not loopback: %s", info.APIAddr)
	}
	if env.starter.count() != 1 {
		t.Fatalf("started %d processes, want 1", env.starter.count())
	}
	stored := env.activeState(t)
	if stored == nil || stored.APISecret == "" || stored.PID != info.PID || stored.APIAddr != info.APIAddr {
		t.Fatalf("active runtime was not persisted: %#v", stored)
	}
	data, err := os.ReadFile(stored.ConfigPath)
	if err != nil || !strings.Contains(string(data), "runtime "+stored.APISecret) {
		t.Fatalf("runtime copy missing/invalid: %q err=%v", data, err)
	}
	source, _ := os.ReadFile(env.profiles.ConfigPath(p))
	if strings.Contains(string(source), stored.APISecret) {
		t.Fatal("source profile contains the injected API secret")
	}
	if _, err := env.m.Start(ctx, p.ID); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("second Start error=%v, want failed_precondition", err)
	}
	if env.starter.count() != 1 {
		t.Fatal("second Start launched another process")
	}
	stopped, err := env.m.Stop(ctx)
	if err != nil || !stopped {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	if env.m.ActiveInfo() != nil || env.activeState(t) != nil {
		t.Fatal("active runtime remained after Stop")
	}
	le := env.m.LastExit()
	if le == nil || le.Abnormal || le.ProfileID != p.ID || le.Core != model.CoreMihomo {
		t.Fatalf("unexpected LastExit after normal stop: %#v", le)
	}
	stopped, err = env.m.Stop(ctx)
	if err != nil || stopped {
		t.Fatalf("second Stop = %v, %v; want false, nil", stopped, err)
	}
	if _, err := os.Stat(stored.ConfigPath); !os.IsNotExist(err) {
		t.Errorf("runtime secret copy was not removed after Stop: %v", err)
	}
}

func TestFailedSwitchRollsBackExactOriginalRuntime(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	old := env.add(t, "old", "old: true\n", model.CoreMihomo)
	target := env.add(t, "target", "mode: config\nFAIL_HEALTH\n", model.CoreSingBox)
	first, err := env.m.Start(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := env.activeState(t)
	if before == nil {
		t.Fatal("no active state after Start")
	}
	_, err = env.m.Switch(ctx, model.CoreSingBox, target.ID)
	if codeOf(err) != apperr.CodeSwitchFailed {
		t.Fatalf("Switch error = %v (code %s), want switch_failed", err, codeOf(err))
	}
	ae, _ := apperr.As(err)
	if ae == nil || !strings.Contains(strings.ToLower(ae.Message), "rolled back") {
		t.Fatalf("error should state that rollback succeeded: %v", err)
	}
	if details, ok := ae.Details.(map[string]any); !ok || details["rolled_back"] != true {
		t.Errorf("details should record rolled_back=true: %#v", ae.Details)
	}
	after := env.m.ActiveInfo()
	if after == nil {
		t.Fatal("no active core after rollback")
	}
	if after.Core != model.CoreMihomo || after.ProfileID != old.ID || after.ProfileName != "old" {
		t.Fatalf("rolled-back core/profile differs: %#v", after)
	}
	if after.APIAddr != first.APIAddr {
		t.Errorf("rollback changed API port: before=%s after=%s", first.APIAddr, after.APIAddr)
	}
	if after.PID == first.PID {
		t.Errorf("rollback did not launch a fresh process: pid=%d", after.PID)
	}
	stateAfter := env.activeState(t)
	if stateAfter == nil || stateAfter.APISecret != before.APISecret {
		t.Errorf("rollback changed the original API secret")
	}
	if !strings.Contains(string(mustRead(t, stateAfter.ConfigPath)), "old: true") {
		t.Errorf("rollback runtime does not contain the original config")
	}
	if env.starter.count() != 3 {
		t.Fatalf("expected old, failed target and rollback starts; got %d", env.starter.count())
	}
	if env.mihomo.validateCalls < 1 || env.singbox.validateCalls < 1 {
		t.Errorf("switch did not validate target runtime before stopping the old core")
	}
	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatalf("stop after rollback: %v, %v", stopped, err)
	}
}

func TestSuccessfulSwitchStartsTargetAndStopsOld(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	old := env.add(t, "old", "old: true\n", model.CoreMihomo)
	target := env.add(t, "new", "{\"new\":true}\n", model.CoreSingBox)
	first, err := env.m.Start(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := env.m.Switch(ctx, model.CoreSingBox, target.ID)
	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if got.Core != model.CoreSingBox || got.ProfileID != target.ID || got.APIAddr != first.APIAddr || got.PID == first.PID {
		t.Fatalf("unexpected switched runtime: before=%#v after=%#v", first, got)
	}
	if env.starter.count() != 2 {
		t.Fatalf("start count = %d, want 2", env.starter.count())
	}
	if le := env.m.LastExit(); le != nil {
		t.Errorf("successful switch should clear the old stopped record: %#v", le)
	}
	if err := env.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStartHealthFailureCleansUp(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	bad := env.add(t, "bad", "FAIL_HEALTH\n", model.CoreMihomo)
	_, err := env.m.Start(ctx, bad.ID)
	if codeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("Start error=%v, want failed_precondition", err)
	}
	if env.m.ActiveInfo() != nil || env.activeState(t) != nil {
		t.Fatal("failed startup left an active runtime")
	}
	if env.starter.count() != 1 {
		t.Fatal("health-failing core was not started once")
	}
	select {
	case <-env.starter.proc(0).Done():
	default:
		t.Fatal("health-failing core process was not terminated")
	}
	entries, _ := os.ReadDir(env.p.RunDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "runtime-") {
			t.Errorf("failed startup left runtime config %s", e.Name())
		}
	}
}

func TestRestartPreservesPortAndSecret(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	before, err := env.m.Start(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeState := env.activeState(t)
	after, err := env.m.Restart(ctx)
	if err != nil {
		t.Fatalf("Restart: %v", err)
	}
	afterState := env.activeState(t)
	if after.ProfileID != p.ID || after.APIAddr != before.APIAddr || after.PID == before.PID {
		t.Fatalf("restart did not preserve the runtime identity: before=%#v after=%#v", before, after)
	}
	if afterState == nil || beforeState == nil || afterState.APISecret != beforeState.APISecret {
		t.Error("restart changed the API secret")
	}
	if env.starter.count() != 2 {
		t.Errorf("restart start count = %d, want 2", env.starter.count())
	}
	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatal(err)
	}
}

func TestUnexpectedExitIsDetected(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	env.starter.proc(0).finish(errors.New("simulated crash"))
	waitUntil(t, 2*time.Second, func() bool { return env.m.ActiveInfo() == nil })
	le := env.m.LastExit()
	if le == nil || !le.Abnormal || le.ProfileID != p.ID || !strings.Contains(le.Reason, "simulated crash") {
		t.Fatalf("unexpected LastExit: %#v", le)
	}
	if env.activeState(t) != nil {
		t.Fatal("state file still has an active runtime after crash")
	}
}

func TestProfileContentIsValidatedBeforeStop(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	old := env.add(t, "old", "old: true\n", model.CoreMihomo)
	target := env.add(t, "target", "FAIL_RUNTIME_VALIDATE\n", model.CoreSingBox)
	if _, err := env.m.Start(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	_, err := env.m.Switch(ctx, model.CoreSingBox, target.ID)
	if codeOf(err) != apperr.CodeValidationFailed {
		t.Fatalf("Switch error=%v, want validation_failed", err)
	}
	if env.m.ActiveInfo() == nil || env.m.ActiveInfo().ProfileID != old.ID {
		t.Fatal("old core was stopped even though target validation failed")
	}
	if env.starter.count() != 1 {
		t.Fatalf("target process should not start after validation failure; starts=%d", env.starter.count())
	}
	_ = env.m.Shutdown(ctx)
}

func TestSwitchWithoutActiveCoreStartsTarget(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	target := env.add(t, "new", "fresh: true\n", model.CoreMihomo)
	info, err := env.m.Switch(ctx, model.CoreMihomo, target.ID)
	if err != nil {
		t.Fatalf("Switch with no active core: %v", err)
	}
	if info.ProfileID != target.ID || info.Core != model.CoreMihomo {
		t.Fatalf("unexpected active info: %#v", info)
	}
	_ = env.m.Shutdown(ctx)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func TestConnectionsCloseAndProxyEndpointUseActiveAdapter(t *testing.T) {
	env := newCoreEnv(t)
	t.Cleanup(func() { _ = env.m.Shutdown(context.Background()) })
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)

	// Without an active core every capability reports a precondition failure;
	// the empty id check is a pure argument validation and comes first.
	if _, err := env.m.Connections(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("Connections without active core: got %v, want failed_precondition", err)
	}
	if err := env.m.CloseConnection(ctx, "id-1"); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("CloseConnection without active core: got %v, want failed_precondition", err)
	}
	if _, err := env.m.ProxyEndpoint(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("ProxyEndpoint without active core: got %v, want failed_precondition", err)
	}
	if err := env.m.CloseConnection(ctx, "  "); codeOf(err) != apperr.CodeInvalidArgument {
		t.Errorf("CloseConnection with empty id: got %v, want invalid_argument", err)
	}
	env.mihomo.mu.Lock()
	closedBeforeStart := len(env.mihomo.closedIDs)
	env.mihomo.mu.Unlock()
	if closedBeforeStart != 0 {
		t.Fatalf("adapter was called without an active core: %v", env.mihomo.closedIDs)
	}

	start := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	wantSnap := model.ConnectionSnapshot{
		UploadTotal:   50,
		DownloadTotal: 60,
		Connections: []model.Connection{{
			ID: "id-1", Network: "tcp", Type: "HTTP", Host: "example.com", Start: start,
		}},
	}
	wantEndpoint := model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"}
	env.mihomo.mu.Lock()
	env.mihomo.connections = wantSnap
	env.mihomo.endpoint = wantEndpoint
	env.mihomo.mu.Unlock()
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	active := env.activeState(t)
	if active == nil || active.ConfigPath == "" {
		t.Fatal("active state has no runtime config path")
	}

	snap, err := env.m.Connections(ctx)
	if err != nil {
		t.Fatalf("Connections: %v", err)
	}
	if !reflect.DeepEqual(snap, wantSnap) {
		t.Errorf("Connections = %#v, want %#v", snap, wantSnap)
	}

	if err := env.m.CloseConnection(ctx, "id-1"); err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	env.mihomo.mu.Lock()
	closed := append([]string(nil), env.mihomo.closedIDs...)
	env.mihomo.mu.Unlock()
	if len(closed) != 1 || closed[0] != "id-1" {
		t.Errorf("adapter received ids %v, want [id-1]", closed)
	}
	for _, blank := range []string{"", "   "} {
		if err := env.m.CloseConnection(ctx, blank); codeOf(err) != apperr.CodeInvalidArgument {
			t.Errorf("CloseConnection(%q) = %v, want invalid_argument", blank, err)
		}
	}
	env.mihomo.mu.Lock()
	closed = append([]string(nil), env.mihomo.closedIDs...)
	env.mihomo.mu.Unlock()
	if len(closed) != 1 {
		t.Errorf("blank ids reached the adapter: %v", closed)
	}

	ep, err := env.m.ProxyEndpoint(ctx)
	if err != nil {
		t.Fatalf("ProxyEndpoint: %v", err)
	}
	if ep != wantEndpoint {
		t.Errorf("ProxyEndpoint = %#v, want %#v", ep, wantEndpoint)
	}
	env.mihomo.mu.Lock()
	endpointPaths := append([]string(nil), env.mihomo.endpointPaths...)
	env.mihomo.mu.Unlock()
	if len(endpointPaths) != 1 || endpointPaths[0] != active.ConfigPath {
		t.Errorf("LocalEndpoint paths = %v, want the active runtime config %q", endpointPaths, active.ConfigPath)
	}

	// Coded adapter errors pass through unchanged to the caller.
	env.mihomo.mu.Lock()
	env.mihomo.connectionsErr = apperr.New(apperr.CodeFailedPrecondition, "simulated connections failure")
	env.mihomo.closeErr = apperr.New(apperr.CodeNotFound, "connection not found")
	env.mihomo.endpointErr = apperr.New(apperr.CodeValidationFailed, "simulated endpoint failure")
	env.mihomo.mu.Unlock()
	if _, err := env.m.Connections(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("Connections error = %v, want adapter error propagated", err)
	}
	if err := env.m.CloseConnection(ctx, "gone"); codeOf(err) != apperr.CodeNotFound {
		t.Errorf("CloseConnection error = %v, want adapter error propagated", err)
	}
	if _, err := env.m.ProxyEndpoint(ctx); codeOf(err) != apperr.CodeValidationFailed {
		t.Errorf("ProxyEndpoint error = %v, want adapter error propagated", err)
	}
	env.mihomo.mu.Lock()
	env.mihomo.connectionsErr = nil
	env.mihomo.closeErr = nil
	env.mihomo.endpointErr = nil
	env.mihomo.mu.Unlock()

	// An adapter that only implements Adapter is reported as unsupported, not
	// as an empty success.
	env.m.adapters[model.CoreMihomo] = adapterWithoutOptional{Adapter: env.mihomo}
	if _, err := env.m.Connections(ctx); codeOf(err) != apperr.CodeUnsupported {
		t.Errorf("Connections without Inspector: got %v, want unsupported", err)
	}
	if err := env.m.CloseConnection(ctx, "id-1"); codeOf(err) != apperr.CodeUnsupported {
		t.Errorf("CloseConnection without Inspector: got %v, want unsupported", err)
	}
	if _, err := env.m.ProxyEndpoint(ctx); codeOf(err) != apperr.CodeUnsupported {
		t.Errorf("ProxyEndpoint without LocalEndpointProvider: got %v, want unsupported", err)
	}
	env.m.adapters[model.CoreMihomo] = env.mihomo
}

func TestProxyEndpointRejectsEmptyRuntimeConfigPath(t *testing.T) {
	env := newCoreEnv(t)
	t.Cleanup(func() { _ = env.m.Shutdown(context.Background()) })
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	env.mihomo.mu.Lock()
	env.mihomo.endpoint = model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890"}
	env.mihomo.mu.Unlock()
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	env.m.mu.Lock()
	cfgPath := env.m.current.active.ConfigPath
	env.m.current.active.ConfigPath = ""
	env.m.mu.Unlock()
	t.Cleanup(func() {
		env.m.mu.Lock()
		if env.m.current != nil {
			env.m.current.active.ConfigPath = cfgPath
		}
		env.m.mu.Unlock()
	})

	ep, err := env.m.ProxyEndpoint(ctx)
	if codeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("ProxyEndpoint without runtime path: got %v, want failed_precondition", err)
	}
	if ep != (model.ProxyEndpoint{}) {
		t.Errorf("ProxyEndpoint on error = %#v, want zero value", ep)
	}
	env.mihomo.mu.Lock()
	calls := len(env.mihomo.endpointPaths)
	env.mihomo.mu.Unlock()
	if calls != 0 {
		t.Errorf("LocalEndpoint was called %d times without a runtime config path", calls)
	}
}

func TestReloadUsesSavedOverrideAndProtectsActiveProfile(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	p := env.add(t, "local", "mode: rule\nrules: [MATCH]\n", model.CoreMihomo)
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := env.profiles.SetOverride(ctx, p.ID, []byte("mode: direct\nprepend-rules: [first]\n")); err != nil {
		t.Fatal(err)
	}
	if !env.m.ActiveInfo().Pending {
		t.Fatal("no pending change")
	}
	if _, err := env.m.Reload(ctx, "different"); err == nil {
		t.Fatal("changed wrong profile")
	}
	if _, err := env.m.Reload(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if env.m.ActiveInfo().Pending {
		t.Fatal("still pending")
	}
	data, err := os.ReadFile(env.activeState(t).ConfigPath)
	if err != nil || !strings.Contains(string(data), "mode: direct") || !strings.Contains(string(data), "first") {
		t.Fatal("override missing")
	}
	if err := env.profiles.SetOverride(ctx, p.ID, []byte("mode: INVALID")); err == nil {
		t.Fatal("invalid override saved")
	}
	_, data, err = env.profiles.Content(ctx, p.ID)
	if err != nil || !strings.Contains(string(data), "mode: rule") {
		t.Fatal("source changed")
	}
	if err := env.profiles.SetOverride(ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.profiles.Replace(ctx, p.ID, []byte("mode: global\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := env.m.Reload(ctx, ""); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(env.activeState(t).ConfigPath)
	if err != nil || !strings.Contains(string(data), "mode: global") {
		t.Fatal("reload missed changes")
	}
}
