package core

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

type blockingInspector struct {
	*fakeCoreAdapter
	started chan struct{}
	release chan struct{}
}

func (a *blockingInspector) Connections(ctx context.Context, addr, secret string) (model.ConnectionSnapshot, error) {
	select {
	case <-a.started:
	default:
		close(a.started)
	}
	select {
	case <-a.release:
		return model.ConnectionSnapshot{}, nil
	case <-ctx.Done():
		return model.ConnectionSnapshot{}, ctx.Err()
	}
}

// modeCapableAdapter adds adapter.ModeController to the shared core test fake.
// Only the mihomo adapter is wrapped, mirroring production where sing-box does
// not implement mode switching.
type modeCapableAdapter struct {
	*fakeCoreAdapter
	mode       string
	modeErr    error
	setModeErr error
	setModes   []string
	modeCalls  int
	setCalls   int
}

func (a *modeCapableAdapter) Mode(ctx context.Context, addr, secret string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modeCalls++
	if a.modeErr != nil {
		return "", a.modeErr
	}
	return a.mode, nil
}

func (a *modeCapableAdapter) SetMode(ctx context.Context, addr, secret, mode string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.setCalls++
	if a.setModeErr != nil {
		return a.setModeErr
	}
	a.setModes = append(a.setModes, mode)
	return nil
}

func (a *modeCapableAdapter) setModesSnapshot() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.setModes...)
}

func (a *modeCapableAdapter) counts() (modeCalls, setCalls int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.modeCalls, a.setCalls
}

func TestProxyModeWithoutActiveCore(t *testing.T) {
	env := newCoreEnv(t)
	t.Cleanup(func() { _ = env.m.Shutdown(context.Background()) })
	ctx := context.Background()

	if _, err := env.m.ProxyMode(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("ProxyMode without active core = %v, want failed_precondition", err)
	}
	if codeOf(env.m.SetProxyMode(ctx, "rule")) != apperr.CodeFailedPrecondition {
		t.Errorf("SetProxyMode(rule) without active core should be failed_precondition")
	}
	// Mode validation is pure argument checking and runs before the active-core lookup.
	for _, bad := range []string{"", "Rule", "GLOBAL", "script", " rules"} {
		err := env.m.SetProxyMode(ctx, bad)
		if codeOf(err) != apperr.CodeInvalidArgument {
			t.Errorf("SetProxyMode(%q) = %v, want invalid_argument", bad, err)
		}
	}
}

func TestProxyModeAndSetProxyMode(t *testing.T) {
	env := newCoreEnv(t)
	t.Cleanup(func() { _ = env.m.Shutdown(context.Background()) })
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)

	// The base fake does not implement ModeController, like sing-box.
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	mode, err := env.m.ProxyMode(ctx)
	if err != nil {
		t.Fatalf("ProxyMode without ModeController: %v", err)
	}
	if mode.Supported {
		t.Errorf("ProxyMode.Supported = true for an adapter without ModeController")
	}
	if mode.Mode != "" {
		t.Errorf("ProxyMode.Mode = %q, want empty", mode.Mode)
	}
	if !reflect.DeepEqual(mode.Modes, model.ProxyModes) {
		t.Errorf("ProxyMode.Modes = %v, want %v", mode.Modes, model.ProxyModes)
	}
	if mode.Reason == "" {
		t.Error("ProxyMode.Reason is empty for an unsupported core")
	}
	if err := env.m.SetProxyMode(ctx, "global"); codeOf(err) != apperr.CodeUnsupported {
		t.Errorf("SetProxyMode without ModeController = %v, want unsupported", err)
	}

	// Install mode support on the mihomo adapter.
	mc := &modeCapableAdapter{fakeCoreAdapter: env.mihomo, mode: "rule"}
	env.m.adapters[model.CoreMihomo] = mc
	mode, err = env.m.ProxyMode(ctx)
	if err != nil {
		t.Fatalf("ProxyMode: %v", err)
	}
	if !mode.Supported || mode.Mode != "rule" || mode.Reason != "" {
		t.Errorf("supported ProxyMode = %#v", mode)
	}
	if !reflect.DeepEqual(mode.Modes, model.ProxyModes) {
		t.Errorf("ProxyMode.Modes = %v, want %v", mode.Modes, model.ProxyModes)
	}

	if err := env.m.SetProxyMode(ctx, "global"); err != nil {
		t.Fatalf("SetProxyMode(global): %v", err)
	}
	if got := mc.setModesSnapshot(); !reflect.DeepEqual(got, []string{"global"}) {
		t.Errorf("adapter received modes %v, want [global]", got)
	}
	// Surrounding whitespace is trimmed; the validated lowercase mode reaches the adapter.
	if err := env.m.SetProxyMode(ctx, "  direct  "); err != nil {
		t.Fatalf("SetProxyMode( direct ): %v", err)
	}
	if got := mc.setModesSnapshot(); !reflect.DeepEqual(got, []string{"global", "direct"}) {
		t.Errorf("adapter received modes %v, want [global direct]", got)
	}

	_, before := mc.counts()
	for _, bad := range []string{"", "Rule", "GLOBAL", "script", " rules", "rule;rm"} {
		if err := env.m.SetProxyMode(ctx, bad); codeOf(err) != apperr.CodeInvalidArgument {
			t.Errorf("SetProxyMode(%q) = %v, want invalid_argument", bad, err)
		}
	}
	if _, after := mc.counts(); after != before {
		t.Errorf("invalid modes reached the adapter: %d calls became %d", before, after)
	}

	// Adapter read/write errors propagate unchanged.
	mc.mu.Lock()
	mc.modeErr = apperr.New(apperr.CodeFailedPrecondition, "simulated mode read failure")
	mc.setModeErr = apperr.New(apperr.CodeFailedPrecondition, "simulated mode write failure")
	mc.mu.Unlock()
	if _, err := env.m.ProxyMode(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("ProxyMode read failure = %v, want failed_precondition", err)
	}
	if err := env.m.SetProxyMode(ctx, "rule"); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("SetProxyMode write failure = %v, want failed_precondition", err)
	}
}

func TestDashboardRequiresActiveCoreAndInspector(t *testing.T) {
	env := newCoreEnv(t)
	t.Cleanup(func() { _ = env.m.Shutdown(context.Background()) })
	ctx := context.Background()

	if _, err := env.m.Dashboard(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("Dashboard without active core = %v, want failed_precondition", err)
	}

	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	env.mihomo.mu.Lock()
	env.mihomo.connections = model.ConnectionSnapshot{
		UploadTotal: 5, DownloadTotal: 6,
		Connections: []model.Connection{{ID: "c1", Host: "example.com"}},
	}
	env.mihomo.mu.Unlock()
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// An adapter without Inspector is reported as unsupported.
	env.m.adapters[model.CoreMihomo] = adapterWithoutOptional{Adapter: env.mihomo}
	if _, err := env.m.Dashboard(ctx); codeOf(err) != apperr.CodeUnsupported {
		t.Errorf("Dashboard without Inspector = %v, want unsupported", err)
	}
	env.m.adapters[model.CoreMihomo] = env.mihomo

	// Connections errors preserve other fields and do not add a traffic sample.
	env.mihomo.mu.Lock()
	env.mihomo.connectionsErr = apperr.New(apperr.CodeFailedPrecondition, "simulated connections failure")
	env.mihomo.mu.Unlock()
	if snap, err := env.m.Dashboard(ctx); err != nil || snap.ConnectionsError == "" {
		t.Errorf("missing partial dashboard: %#v %v", snap, err)
	}
	env.mihomo.mu.Lock()
	env.mihomo.connectionsErr = nil
	env.mihomo.mu.Unlock()
	if len(env.m.traffic.samples) != 0 {
		t.Errorf("failed Dashboard call still recorded traffic samples: %#v", env.m.traffic.samples)
	}

	// A plain dashboard works even though the base fake lacks mode support:
	// mode is reported as unsupported inside the snapshot, not as an error.
	got, err := env.m.Dashboard(ctx)
	if err != nil {
		t.Fatalf("Dashboard: %v", err)
	}
	if got.Traffic.UpTotal != 5 || got.Traffic.DownTotal != 6 || got.Traffic.Up != 0 || got.Traffic.Down != 0 {
		t.Errorf("Traffic = %#v, want first zero-rate sample with totals 5/6", got.Traffic)
	}
	if len(got.Connections.Connections) != 1 || got.Connections.Connections[0].ID != "c1" {
		t.Errorf("Connections = %#v", got.Connections)
	}
	if got.Mode.Supported || got.Mode.Reason == "" || !reflect.DeepEqual(got.Mode.Modes, model.ProxyModes) {
		t.Errorf("Mode = %#v, want unsupported with reason and known modes", got.Mode)
	}
	if got.SystemProxy.Enabled || got.SystemProxy.Applied || got.SystemProxy.Path == "" {
		t.Errorf("SystemProxy = %#v, want disabled status with path", got.SystemProxy)
	}
}

func TestSlowDashboardCallDoesNotBlockStop(t *testing.T) {
	env := newCoreEnv(t)
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	inspector := &blockingInspector{
		fakeCoreAdapter: env.mihomo,
		started:         make(chan struct{}),
		release:         make(chan struct{}),
	}
	env.m.adapters[model.CoreMihomo] = inspector
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(inspector.release) }) }
	defer release()

	dashboardDone := make(chan error, 1)
	go func() {
		_, err := env.m.Dashboard(ctx)
		dashboardDone <- err
	}()
	select {
	case <-inspector.started:
	case <-time.After(2 * time.Second):
		t.Fatal("Dashboard did not reach the slow core API call")
	}

	stopDone := make(chan error, 1)
	go func() {
		_, err := env.m.Stop(ctx)
		stopDone <- err
	}()
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Stop behind slow Dashboard: %v", err)
		}
	case <-time.After(time.Second):
		release()
		t.Fatal("Stop blocked behind a slow core API call")
	}

	release()
	select {
	case <-dashboardDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Dashboard did not return after the core API call was released")
	}
}

func TestDashboardCombinesTrafficConnectionsModeAndSystemProxy(t *testing.T) {
	env, proxyPath := newSystemProxyEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)
	env.m.now = func() time.Time { return now }

	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})
	mc := &modeCapableAdapter{fakeCoreAdapter: env.mihomo, mode: "rule"}
	env.m.adapters[model.CoreMihomo] = mc
	first := model.ConnectionSnapshot{
		UploadTotal: 1000, DownloadTotal: 2000,
		Connections: []model.Connection{{ID: "c1", Host: "first.example", Upload: 10, Download: 20}},
	}
	env.mihomo.mu.Lock()
	env.mihomo.connections = first
	env.mihomo.mu.Unlock()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := env.m.SetSystemProxy(true); err != nil {
		t.Fatalf("SetSystemProxy(true): %v", err)
	}
	if _, err := os.Stat(proxyPath); err != nil {
		t.Fatalf("system proxy env file missing before dashboard: %v", err)
	}

	// First dashboard call: zero speed, totals from the snapshot, all sections present.
	got, err := env.m.Dashboard(ctx)
	if err != nil {
		t.Fatalf("Dashboard: %v", err)
	}
	if got.Traffic.Up != 0 || got.Traffic.Down != 0 || got.Traffic.UpPeak != 0 || got.Traffic.DownPeak != 0 {
		t.Errorf("first traffic rates = %#v, want zero", got.Traffic)
	}
	if got.Traffic.UpTotal != 1000 || got.Traffic.DownTotal != 2000 {
		t.Errorf("first traffic totals = %d/%d, want 1000/2000", got.Traffic.UpTotal, got.Traffic.DownTotal)
	}
	if len(got.Traffic.Samples) != 1 || !got.Traffic.Samples[0].Time.Equal(now) || got.Traffic.Samples[0].Up != 0 {
		t.Errorf("first traffic samples = %#v", got.Traffic.Samples)
	}
	if !reflect.DeepEqual(got.Connections, first) {
		t.Errorf("Connections = %#v, want %#v", got.Connections, first)
	}
	if !got.Mode.Supported || got.Mode.Mode != "rule" || got.Mode.Reason != "" {
		t.Errorf("Mode = %#v, want supported rule", got.Mode)
	}
	if !got.SystemProxy.Enabled || !got.SystemProxy.Applied || got.SystemProxy.Reason != "" || got.SystemProxy.Path != proxyPath {
		t.Errorf("SystemProxy = %#v", got.SystemProxy)
	}

	// +1s and +300/+600 bytes: the dashboard computes rates and keeps history oldest->newest.
	now = now.Add(time.Second)
	second := model.ConnectionSnapshot{
		UploadTotal: 1300, DownloadTotal: 2600,
		Connections: []model.Connection{{ID: "c2", Host: "second.example", Upload: 30, Download: 60}},
	}
	env.mihomo.mu.Lock()
	env.mihomo.connections = second
	env.mihomo.mu.Unlock()
	got, err = env.m.Dashboard(ctx)
	if err != nil {
		t.Fatalf("second Dashboard: %v", err)
	}
	if got.Traffic.Up != 300 || got.Traffic.Down != 600 {
		t.Errorf("second traffic rates = %d/%d, want 300/600", got.Traffic.Up, got.Traffic.Down)
	}
	if got.Traffic.UpPeak != 300 || got.Traffic.DownPeak != 600 {
		t.Errorf("traffic peaks = %d/%d, want 300/600", got.Traffic.UpPeak, got.Traffic.DownPeak)
	}
	if got.Traffic.UpTotal != 1300 || got.Traffic.DownTotal != 2600 {
		t.Errorf("second traffic totals = %d/%d, want 1300/2600", got.Traffic.UpTotal, got.Traffic.DownTotal)
	}
	if len(got.Traffic.Samples) != 2 || got.Traffic.Samples[0].Up != 0 || got.Traffic.Samples[1].Up != 300 ||
		!got.Traffic.Samples[0].Time.Before(got.Traffic.Samples[1].Time) {
		t.Errorf("second traffic samples = %#v", got.Traffic.Samples)
	}
	if !reflect.DeepEqual(got.Connections, second) {
		t.Errorf("Connections = %#v, want %#v", got.Connections, second)
	}

	// A mode read failure must not fail the whole dashboard: it becomes an
	// unsupported Mode reason while traffic/connections/system-proxy still render.
	now = now.Add(time.Second)
	env.mihomo.mu.Lock()
	env.mihomo.connections = model.ConnectionSnapshot{UploadTotal: 1300, DownloadTotal: 2600}
	mc.modeErr = errors.New("mode boom")
	env.mihomo.mu.Unlock()
	got, err = env.m.Dashboard(ctx)
	if err != nil {
		t.Fatalf("Dashboard with mode error should succeed: %v", err)
	}
	if got.Mode.Supported || !strings.Contains(got.Mode.Reason, "mode boom") {
		t.Errorf("Mode after read failure = %#v, want Supported=false with reason mentioning mode boom", got.Mode)
	}
	if !reflect.DeepEqual(got.Mode.Modes, model.ProxyModes) {
		t.Errorf("Mode.Modes after read failure = %v, want %v", got.Mode.Modes, model.ProxyModes)
	}
	if got.Traffic.Up != 0 || got.Traffic.Down != 0 || len(got.Traffic.Samples) != 3 {
		t.Errorf("traffic after mode failure = %#v, want third zero-rate sample", got.Traffic)
	}
	if got.Traffic.UpPeak != 300 || got.Traffic.DownPeak != 600 {
		t.Errorf("peaks after zero-rate sample = %d/%d, want 300/600 held", got.Traffic.UpPeak, got.Traffic.DownPeak)
	}
	if !got.SystemProxy.Applied {
		t.Errorf("SystemProxy lost after mode failure: %#v", got.SystemProxy)
	}
	env.mihomo.mu.Lock()
	mc.modeErr = nil
	env.mihomo.mu.Unlock()

	// Stopping then starting a new runtime resets traffic history and peaks.
	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	if _, err := env.m.Dashboard(ctx); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("Dashboard after Stop = %v, want failed_precondition", err)
	}
	now = now.Add(time.Minute)
	env.mihomo.mu.Lock()
	env.mihomo.connections = model.ConnectionSnapshot{UploadTotal: 10, DownloadTotal: 20}
	env.mihomo.mu.Unlock()
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	got, err = env.m.Dashboard(ctx)
	if err != nil {
		t.Fatalf("Dashboard after new runtime: %v", err)
	}
	if got.Traffic.Up != 0 || got.Traffic.Down != 0 || got.Traffic.UpPeak != 0 || got.Traffic.DownPeak != 0 {
		t.Errorf("traffic did not reset for a new runtime identity: %#v", got.Traffic)
	}
	if len(got.Traffic.Samples) != 1 || got.Traffic.UpTotal != 10 || got.Traffic.DownTotal != 20 {
		t.Errorf("traffic after new runtime = %#v", got.Traffic)
	}
	// System proxy was automatically re-applied for the new runtime.
	if !got.SystemProxy.Enabled || !got.SystemProxy.Applied {
		t.Errorf("SystemProxy after restart = %#v, want applied", got.SystemProxy)
	}
}
