package core

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

const wantBothProxyEnv = "# Managed by TermClash. Do not edit; toggle from the dashboard.\n" +
	"export HTTP_PROXY='http://127.0.0.1:7890'\n" +
	"export HTTPS_PROXY='http://127.0.0.1:7890'\n" +
	"export http_proxy='http://127.0.0.1:7890'\n" +
	"export https_proxy='http://127.0.0.1:7890'\n" +
	"export ALL_PROXY='socks5h://127.0.0.1:7890'\n" +
	"export all_proxy='socks5h://127.0.0.1:7890'\n" +
	"export NO_PROXY='localhost,127.0.0.1,::1'\n" +
	"export no_proxy='localhost,127.0.0.1,::1'\n" +
	"export TERMCLASH_PROXY_ACTIVE=1\n"

func newSystemProxyEnv(t *testing.T) (*coreEnv, string) {
	t.Helper()
	env := newCoreEnv(t)
	path := filepath.Join(t.TempDir(), "etc", "profile.d", "termclash-proxy.sh")
	env.m.systemProxyPath = path
	t.Cleanup(func() { _ = env.m.Shutdown(context.Background()) })
	return env, path
}

func setFakeEndpoint(t *testing.T, f *fakeCoreAdapter, ep model.ProxyEndpoint) {
	t.Helper()
	f.mu.Lock()
	f.endpoint = ep
	f.endpointErr = nil
	f.mu.Unlock()
}

func readPersistedState(t *testing.T, env *coreEnv) persistedState {
	t.Helper()
	data, err := os.ReadFile(env.p.StateFile)
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatalf("parse state file: %v", err)
	}
	return st
}

func writePersistedState(t *testing.T, env *coreEnv, st persistedState) {
	t.Helper()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(env.p.StateFile, data, 0o600); err != nil {
		t.Fatalf("write state file: %v", err)
	}
}

func TestRenderSystemProxyEnv(t *testing.T) {
	both := model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"}
	got, err := renderSystemProxyEnv(both)
	if err != nil {
		t.Fatalf("render both: %v", err)
	}
	if string(got) != wantBothProxyEnv {
		t.Fatalf("both protocols env =\n%s\nwant:\n%s", got, wantBothProxyEnv)
	}

	httpOnly, err := renderSystemProxyEnv(model.ProxyEndpoint{HTTP: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatalf("render http only: %v", err)
	}
	for _, line := range []string{
		"export HTTP_PROXY='http://127.0.0.1:8080'",
		"export HTTPS_PROXY='http://127.0.0.1:8080'",
		"export http_proxy='http://127.0.0.1:8080'",
		"export https_proxy='http://127.0.0.1:8080'",
		"export NO_PROXY='localhost,127.0.0.1,::1'",
		"export no_proxy='localhost,127.0.0.1,::1'",
		"export TERMCLASH_PROXY_ACTIVE=1",
	} {
		if !strings.Contains(string(httpOnly), line+"\n") {
			t.Errorf("HTTP-only env missing %q:\n%s", line, httpOnly)
		}
	}
	if strings.Contains(string(httpOnly), "ALL_PROXY") || strings.Contains(string(httpOnly), "all_proxy") {
		t.Errorf("HTTP-only env must omit SOCKS lines:\n%s", httpOnly)
	}

	socksOnly, err := renderSystemProxyEnv(model.ProxyEndpoint{SOCKS: "socks5h://127.0.0.1:1080"})
	if err != nil {
		t.Fatalf("render socks only: %v", err)
	}
	for _, line := range []string{
		"export ALL_PROXY='socks5h://127.0.0.1:1080'",
		"export all_proxy='socks5h://127.0.0.1:1080'",
		"export NO_PROXY='localhost,127.0.0.1,::1'",
		"export no_proxy='localhost,127.0.0.1,::1'",
		"export TERMCLASH_PROXY_ACTIVE=1",
	} {
		if !strings.Contains(string(socksOnly), line+"\n") {
			t.Errorf("SOCKS-only env missing %q:\n%s", line, socksOnly)
		}
	}
	for _, forbidden := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		if strings.Contains(string(socksOnly), forbidden) {
			t.Errorf("SOCKS-only env must omit %s:\n%s", forbidden, socksOnly)
		}
	}

	// Localhost and IPv6 loopback URLs are allowed; the result is still quoted.
	for _, ep := range []model.ProxyEndpoint{
		{HTTP: "http://localhost:7890"},
		{HTTP: "http://[::1]:7890"},
		{SOCKS: "socks5://[::1]:1080"},
	} {
		if _, err := renderSystemProxyEnv(ep); err != nil {
			t.Errorf("renderSystemProxyEnv(%#v) = %v, want valid loopback", ep, err)
		}
	}
}

func TestRenderSystemProxyEnvRejectsUnsafeOrMissingEndpoints(t *testing.T) {
	cases := []struct {
		name string
		ep   model.ProxyEndpoint
	}{
		{name: "no endpoint", ep: model.ProxyEndpoint{}},
		{name: "LAN HTTP address", ep: model.ProxyEndpoint{HTTP: "http://192.168.1.50:7890"}},
		{name: "remote SOCKS host", ep: model.ProxyEndpoint{SOCKS: "socks5h://proxy.example.com:1080"}},
		{name: "HTTP field with SOCKS scheme", ep: model.ProxyEndpoint{HTTP: "socks5h://127.0.0.1:7890"}},
		{name: "SOCKS field with HTTP scheme", ep: model.ProxyEndpoint{SOCKS: "http://127.0.0.1:7890"}},
		{name: "URL credentials", ep: model.ProxyEndpoint{HTTP: "http://user:pass@127.0.0.1:7890"}},
		{name: "malformed URL", ep: model.ProxyEndpoint{HTTP: "://127.0.0.1:7890"}},
		{name: "missing host", ep: model.ProxyEndpoint{HTTP: "http:///7890"}},
		{name: "unsupported scheme", ep: model.ProxyEndpoint{HTTP: "file://127.0.0.1/etc/passwd"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := renderSystemProxyEnv(tc.ep); err == nil {
				t.Fatalf("renderSystemProxyEnv(%#v) succeeded with %q, want error", tc.ep, got)
			}
		})
	}
}

func TestShellSingleQuote(t *testing.T) {
	cases := map[string]string{
		"":                 "''",
		"abc":              "'abc'",
		"a'b":              `'a'\''b'`,
		"a'b'c":            `'a'\''b'\''c'`,
		"http://127.0.0.1": "'http://127.0.0.1'",
		"with space":       "'with space'",
	}
	for in, want := range cases {
		if got := shellSingleQuote(in); got != want {
			t.Errorf("shellSingleQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSetSystemProxyWritesEnvFileAndStopRemovesIt(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	ctx := context.Background()
	both := model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"}
	setFakeEndpoint(t, env.mihomo, both)
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	st := env.m.SystemProxyStatus()
	if st.Enabled || st.Applied || st.Reason != "" || st.Path != path {
		t.Fatalf("initial SystemProxyStatus = %#v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("env file exists before enabling: %v", err)
	}

	st, err := env.m.SetSystemProxy(true)
	if err != nil {
		t.Fatalf("SetSystemProxy(true): %v", err)
	}
	if !st.Enabled || !st.Applied || st.Reason != "" || st.Path != path {
		t.Fatalf("enabled status = %#v", st)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read env file: %v", err)
	}
	if string(data) != wantBothProxyEnv {
		t.Errorf("env file content =\n%s\nwant:\n%s", data, wantBothProxyEnv)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("env file mode = %o, want 644", info.Mode().Perm())
		}
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if !dirInfo.IsDir() || dirInfo.Mode().Perm()&0o700 != 0o700 {
			t.Errorf("env parent dir mode = %o, want a traversable 0755 directory", dirInfo.Mode().Perm())
		}
	}
	if persisted := readPersistedState(t, env); !persisted.SystemProxy {
		t.Errorf("state.SystemProxy was not persisted as true")
	}
	if got := env.m.SystemProxyStatus(); got != st {
		t.Errorf("SystemProxyStatus = %#v, want %#v", got, st)
	}

	// Stopping removes the file but keeps the preference so the next start reapplies it.
	stopped, err := env.m.Stop(ctx)
	if err != nil || !stopped {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file remains after Stop: %v", err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || st.Applied || st.Reason != "no active core" || st.Path != path {
		t.Errorf("status after Stop = %#v", st)
	}
	if persisted := readPersistedState(t, env); !persisted.SystemProxy || persisted.LastProfileID != p.ID {
		t.Errorf("state after Stop = %#v", persisted)
	}

	// Starting again re-applies the env file automatically.
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after restart = %#v", st)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != wantBothProxyEnv {
		t.Errorf("env file was not re-applied on start: data=%q err=%v", data, err)
	}
	if got := env.m.LastProfileID(); got != p.ID {
		t.Errorf("LastProfileID = %q, want %q", got, p.ID)
	}

	// Disabling removes the file and persists the flag even while the core runs.
	st, err = env.m.SetSystemProxy(false)
	if err != nil {
		t.Fatalf("SetSystemProxy(false): %v", err)
	}
	if st.Enabled || st.Applied || st.Reason != "" || st.Path != path {
		t.Errorf("disabled status = %#v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file remains after disabling: %v", err)
	}
	persisted := readPersistedState(t, env)
	if persisted.SystemProxy {
		t.Errorf("state.SystemProxy was not persisted as false")
	}
	if persisted.LastProfileID != p.ID {
		t.Errorf("disabling system proxy cleared LastProfileID: %#v", persisted)
	}
}

func TestSetSystemProxyWhileStoppedDefersUntilStart(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	ctx := context.Background()
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)

	st, err := env.m.SetSystemProxy(true)
	if err != nil {
		t.Fatalf("enable while stopped: %v", err)
	}
	if !st.Enabled || st.Applied || st.Reason != "no active core" || st.Path != path {
		t.Fatalf("enabled-while-stopped status = %#v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("env file written with no active core: %v", err)
	}
	if persisted := readPersistedState(t, env); !persisted.SystemProxy {
		t.Fatalf("pending system-proxy preference was not persisted")
	}

	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after Start = %#v", st)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != wantBothProxyEnv {
		t.Errorf("env file after Start = %q, err=%v", data, err)
	}

	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || st.Applied || st.Reason != "no active core" {
		t.Errorf("status after Stop = %#v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file remains after Stop: %v", err)
	}
}

func TestSetSystemProxyRejectsUnusableEndpointAndKeepsPriorState(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// No listener configured on the fake adapter: enabling must fail and leave state untouched.
	if _, err := env.m.SetSystemProxy(true); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("enable with empty endpoint = %v, want failed_precondition", err)
	}
	st := env.m.SystemProxyStatus()
	if st.Enabled || st.Applied {
		t.Errorf("failed enable changed status to %#v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("failed enable wrote an env file: %v", err)
	}
	if persisted := readPersistedState(t, env); persisted.SystemProxy {
		t.Errorf("failed enable persisted SystemProxy=true")
	}

	both := model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"}
	setFakeEndpoint(t, env.mihomo, both)
	if _, err := env.m.SetSystemProxy(true); err != nil {
		t.Fatalf("enable with endpoint: %v", err)
	}
	baseline, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read baseline env file: %v", err)
	}
	if string(baseline) != wantBothProxyEnv {
		t.Fatalf("baseline env file wrong: %q", baseline)
	}

	assertPriorUnchanged := func(t *testing.T, label string) {
		t.Helper()
		st := env.m.SystemProxyStatus()
		if !st.Enabled || !st.Applied || st.Reason != "" {
			t.Errorf("%s: status changed to %#v", label, st)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(baseline) {
			t.Errorf("%s: env file changed: data=%q err=%v", label, data, err)
		}
	}

	// Empty endpoint while already enabled.
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{})
	if _, err := env.m.SetSystemProxy(true); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("re-enable with empty endpoint = %v, want failed_precondition", err)
	}
	assertPriorUnchanged(t, "empty endpoint")

	// Provider error while already enabled.
	env.mihomo.mu.Lock()
	env.mihomo.endpointErr = apperr.New(apperr.CodeFailedPrecondition, "simulated endpoint failure")
	env.mihomo.mu.Unlock()
	if _, err := env.m.SetSystemProxy(true); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("re-enable with provider error = %v, want failed_precondition", err)
	}
	assertPriorUnchanged(t, "provider error")

	// A non-loopback endpoint is refused before writing anything.
	env.mihomo.mu.Lock()
	env.mihomo.endpointErr = nil
	env.mihomo.endpoint = model.ProxyEndpoint{HTTP: "http://192.168.1.50:7890"}
	env.mihomo.mu.Unlock()
	if _, err := env.m.SetSystemProxy(true); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("re-enable with non-loopback endpoint = %v, want failed_precondition", err)
	}
	assertPriorUnchanged(t, "non-loopback endpoint")

	// An adapter without LocalEndpointProvider is unsupported.
	env.m.adapters[model.CoreMihomo] = adapterWithoutOptional{Adapter: env.mihomo}
	if _, err := env.m.SetSystemProxy(true); codeOf(err) != apperr.CodeUnsupported {
		t.Errorf("re-enable without LocalEndpointProvider = %v, want unsupported", err)
	}
	env.m.adapters[model.CoreMihomo] = env.mihomo
	assertPriorUnchanged(t, "no local endpoint provider")

	// A write failure while disabled leaves the flag disabled.
	setFakeEndpoint(t, env.mihomo, both)
	if _, err := env.m.SetSystemProxy(false); err != nil {
		t.Fatalf("disable baseline: %v", err)
	}
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.m.systemProxyPath = filepath.Join(blocker, "termclash-proxy.sh")
	if _, err := env.m.SetSystemProxy(true); codeOf(err) != apperr.CodeFailedPrecondition {
		t.Errorf("write failure = %v, want failed_precondition", err)
	}
	if st := env.m.SystemProxyStatus(); st.Enabled || st.Applied {
		t.Errorf("write failure changed status to %#v", st)
	}
	if persisted := readPersistedState(t, env); persisted.SystemProxy {
		t.Errorf("write failure persisted SystemProxy=true")
	}
}

func TestSystemProxyRegeneratesOnRestartAndSwitch(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	ctx := context.Background()
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})
	setFakeEndpoint(t, env.singbox, model.ProxyEndpoint{HTTP: "http://127.0.0.1:8080", SOCKS: "socks5h://127.0.0.1:1080"})
	p1 := env.add(t, "mihomo", "mode: rule\n", model.CoreMihomo)
	p2 := env.add(t, "singbox", `{"inbounds":[]}`, model.CoreSingBox)

	if _, err := env.m.Start(ctx, p1.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := env.m.SetSystemProxy(true); err != nil {
		t.Fatalf("SetSystemProxy(true): %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != wantBothProxyEnv {
		t.Fatalf("initial env file = %q", data)
	}

	// Restart re-reads the new endpoint from the same runtime and regenerates.
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7999"})
	if _, err := env.m.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read env after restart: %v", err)
	}
	if !strings.Contains(string(data), "export HTTP_PROXY='http://127.0.0.1:7999'") {
		t.Errorf("restart did not regenerate env file from new endpoint:\n%s", data)
	}
	if strings.Contains(string(data), "7890") || strings.Contains(string(data), "ALL_PROXY") {
		t.Errorf("restart kept stale HTTP/SOCKS lines:\n%s", data)
	}
	if st := env.m.SystemProxyStatus(); !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after Restart = %#v", st)
	}

	// Switching cores regenerates the file for the new active endpoint.
	if _, err := env.m.Switch(ctx, model.CoreSingBox, p2.ID); err != nil {
		t.Fatalf("Switch to sing-box: %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("read env after switch: %v", err)
	}
	if !strings.Contains(string(data), "export HTTP_PROXY='http://127.0.0.1:8080'") ||
		!strings.Contains(string(data), "export ALL_PROXY='socks5h://127.0.0.1:1080'") {
		t.Errorf("switch did not regenerate env file for sing-box:\n%s", data)
	}
	if strings.Contains(string(data), "7999") {
		t.Errorf("switch kept the old core's endpoint:\n%s", data)
	}
	if st := env.m.SystemProxyStatus(); !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after switch = %#v", st)
	}
	if got := env.m.LastProfileID(); got != p2.ID {
		t.Errorf("LastProfileID after switch = %q, want %q", got, p2.ID)
	}

	// Switching back restores the mihomo endpoint.
	if _, err := env.m.Switch(ctx, model.CoreMihomo, p1.ID); err != nil {
		t.Fatalf("Switch back: %v", err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "http://127.0.0.1:7999") {
		t.Errorf("switch back did not regenerate env file:\n%s", data)
	}
	if got := env.m.LastProfileID(); got != p1.ID {
		t.Errorf("LastProfileID after switching back = %q, want %q", got, p1.ID)
	}

	// Stop removes the file but keeps the preference.
	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file remains after Stop: %v", err)
	}
	if st := env.m.SystemProxyStatus(); !st.Enabled || st.Applied || st.Reason != "no active core" {
		t.Errorf("status after Stop = %#v", st)
	}
}

func TestSystemProxyReappliesAfterFailedSwitchRollback(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	ctx := context.Background()
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})
	old := env.add(t, "old", "old: true\n", model.CoreMihomo)
	target := env.add(t, "target", "mode: config\nFAIL_HEALTH\n", model.CoreSingBox)
	if _, err := env.m.Start(ctx, old.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := env.m.SetSystemProxy(true); err != nil {
		t.Fatalf("SetSystemProxy(true): %v", err)
	}

	if _, err := env.m.Switch(ctx, model.CoreSingBox, target.ID); codeOf(err) != apperr.CodeSwitchFailed {
		t.Fatalf("Switch error = %v, want switch_failed", err)
	}
	if env.m.ActiveInfo() == nil || env.m.ActiveInfo().ProfileID != old.ID {
		t.Fatalf("rollback did not restore the old core: %#v", env.m.ActiveInfo())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("env file missing after rollback: %v", err)
	}
	if string(data) != wantBothProxyEnv {
		t.Errorf("env file after rollback =\n%s\nwant:\n%s", data, wantBothProxyEnv)
	}
	st := env.m.SystemProxyStatus()
	if !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after rollback = %#v", st)
	}
	if got := env.m.LastProfileID(); got != old.ID {
		t.Errorf("LastProfileID after rollback = %q, want %q", got, old.ID)
	}
}

func TestSystemProxyAutoApplyFailuresKeepCoreRunning(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	ctx := context.Background()
	p := env.add(t, "home", "mode: rule\n", model.CoreMihomo)

	// Enable while stopped, then start a profile with no local listener.
	if _, err := env.m.SetSystemProxy(true); err != nil {
		t.Fatalf("enable while stopped: %v", err)
	}
	if _, err := env.m.Start(ctx, p.ID); err != nil {
		t.Fatalf("Start must not fail because the env file cannot be applied: %v", err)
	}
	if env.m.ActiveInfo() == nil {
		t.Fatal("core is not active after auto-apply failure")
	}
	st := env.m.SystemProxyStatus()
	if !st.Enabled || st.Applied || st.Reason != "profile exposes no local HTTP/SOCKS listener" {
		t.Errorf("status after missing-listener start = %#v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file written without a listener: %v", err)
	}

	// A Restart picks up the now-available listener and applies the env file.
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})
	if _, err := env.m.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after restart with listener = %#v", st)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != wantBothProxyEnv {
		t.Errorf("env file after restart = %q err=%v", data, err)
	}

	// A write failure during automatic apply is logged and exposed as Reason,
	// but Restart still succeeds and the core keeps running.
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.m.systemProxyPath = filepath.Join(blocker, "termclash-proxy.sh")
	if _, err := env.m.Restart(ctx); err != nil {
		t.Fatalf("Restart must not fail on env-file write failure: %v", err)
	}
	if env.m.ActiveInfo() == nil {
		t.Fatal("core is not active after env-file write failure")
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || st.Applied {
		t.Errorf("status after write failure = %#v", st)
	}
	if !strings.Contains(st.Reason, "could not write system proxy env file") {
		t.Errorf("Reason after write failure = %q, want write error detail", st.Reason)
	}
	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatalf("Stop after failures = %v, %v", stopped, err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || st.Applied || st.Reason != "no active core" {
		t.Errorf("status after Stop = %#v", st)
	}
}

func TestSystemProxyStartupReconciliationRemovesStaleFile(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	writeStale := func(t *testing.T) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("stale env\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("enabled with no active core", func(t *testing.T) {
		writeStale(t)
		env.m.state.SystemProxy = true
		env.m.state.Active = nil
		if err := env.m.recoverOnStartup(); err != nil {
			t.Fatalf("recoverOnStartup: %v", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stale env file remains after startup reconciliation: %v", err)
		}
		st := env.m.SystemProxyStatus()
		if !st.Enabled || st.Applied || st.Reason != "no active core" {
			t.Errorf("status after reconciliation = %#v", st)
		}
	})

	t.Run("disabled with stale file", func(t *testing.T) {
		writeStale(t)
		env.m.state.SystemProxy = false
		env.m.state.Active = nil
		if err := env.m.recoverOnStartup(); err != nil {
			t.Fatalf("recoverOnStartup: %v", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stale env file remains with system proxy disabled: %v", err)
		}
		if st := env.m.SystemProxyStatus(); st.Enabled || st.Applied {
			t.Errorf("disabled status after reconciliation = %#v", st)
		}
	})

	t.Run("stale active runtime is cleared and file removed", func(t *testing.T) {
		writeStale(t)
		stale := persistedState{
			Active: &model.ActiveRuntime{
				Core:       model.CoreMihomo,
				ProfileID:  "p_stale1",
				PID:        1073741824, // definitely not a live process
				APIAddr:    "127.0.0.1:19999",
				APISecret:  "stale-secret",
				ConfigPath: "/nonexistent/runtime.yaml",
				BinaryPath: "/nonexistent/core",
				Version:    "v0",
				StartedAt:  time.Now().UTC(),
			},
			SystemProxy:   true,
			LastProfileID: "p_stale1",
		}
		writePersistedState(t, env, stale)
		if err := env.m.loadStateLocked(); err != nil {
			t.Fatalf("loadStateLocked: %v", err)
		}
		if err := env.m.recoverOnStartup(); err != nil {
			t.Fatalf("recoverOnStartup: %v", err)
		}
		if env.m.ActiveInfo() != nil {
			t.Errorf("stale runtime was treated as active: %#v", env.m.ActiveInfo())
		}
		le := env.m.LastExit()
		if le == nil || !le.Abnormal || le.ProfileID != "p_stale1" {
			t.Errorf("stale runtime exit was not recorded: %#v", le)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stale env file remains after clearing stale runtime: %v", err)
		}
		st := env.m.SystemProxyStatus()
		if !st.Enabled || st.Applied || st.Reason != "no active core" {
			t.Errorf("status after clearing stale runtime = %#v", st)
		}
		if got := env.m.LastProfileID(); got != "p_stale1" {
			t.Errorf("LastProfileID after clearing stale runtime = %q, want p_stale1", got)
		}
	})
}

// TestCoreHelperProcess is not a real test: when re-executed with the helper
// environment variable it just sleeps until the parent kills it. It lets the
// reattach test use a real live PID without signalling the test process itself.
func TestCoreHelperProcess(t *testing.T) {
	if os.Getenv("TERMCLASH_TEST_HELPER_PROCESS") != "1" {
		return
	}
	time.Sleep(2 * time.Minute)
	os.Exit(0)
}

func TestSystemProxyReappliedAfterHealthyReattach(t *testing.T) {
	env, path := newSystemProxyEnv(t)
	env.m.stopTimeout = 3 * time.Second
	setFakeEndpoint(t, env.mihomo, model.ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})

	helper := exec.Command(os.Args[0], "-test.run=TestCoreHelperProcess")
	helper.Env = append(os.Environ(), "TERMCLASH_TEST_HELPER_PROCESS=1")
	if err := helper.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	t.Cleanup(func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	})

	runtimePath := filepath.Join(t.TempDir(), "runtime.yaml")
	if err := os.WriteFile(runtimePath, []byte("mode: rule\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	active := &model.ActiveRuntime{
		Core:        model.CoreMihomo,
		ProfileID:   "p_reattach1",
		ProfileName: "reattach",
		PID:         helper.Process.Pid,
		APIAddr:     "127.0.0.1:19090",
		APISecret:   "reattach-secret",
		ConfigPath:  runtimePath,
		BinaryPath:  "/fake/core",
		Version:     "v1",
		StartedAt:   time.Now().UTC(),
	}
	writePersistedState(t, env, persistedState{Active: active, SystemProxy: true})
	if err := env.m.loadStateLocked(); err != nil {
		t.Fatalf("loadStateLocked: %v", err)
	}
	if err := env.m.recoverOnStartup(); err != nil {
		t.Fatalf("recoverOnStartup: %v", err)
	}
	info := env.m.ActiveInfo()
	if info == nil || info.PID != helper.Process.Pid || info.ProfileID != "p_reattach1" {
		t.Fatalf("reattach did not restore the active runtime: %#v", info)
	}
	if got := env.m.LastProfileID(); got != "p_reattach1" {
		t.Errorf("LastProfileID after reattach = %q, want p_reattach1", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("env file was not re-applied after reattach: %v", err)
	}
	if string(data) != wantBothProxyEnv {
		t.Errorf("env file after reattach =\n%s\nwant:\n%s", data, wantBothProxyEnv)
	}
	st := env.m.SystemProxyStatus()
	if !st.Enabled || !st.Applied || st.Reason != "" {
		t.Errorf("status after reattach = %#v", st)
	}

	// Stop releases the helper process and removes the env file, keeping the flag.
	stopped, err := env.m.Stop(context.Background())
	if err != nil || !stopped {
		t.Fatalf("Stop reattached core = %v, %v", stopped, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file remains after stopping reattached core: %v", err)
	}
	st = env.m.SystemProxyStatus()
	if !st.Enabled || st.Applied || st.Reason != "no active core" {
		t.Errorf("status after stopping reattached core = %#v", st)
	}
}

func TestLastProfileIDPersistsAcrossStopAndUpdatesOnSwitchRestart(t *testing.T) {
	env, _ := newSystemProxyEnv(t)
	ctx := context.Background()
	p1 := env.add(t, "one", "mode: rule\n", model.CoreMihomo)
	p2 := env.add(t, "two", `{"inbounds":[]}`, model.CoreSingBox)

	if got := env.m.LastProfileID(); got != "" {
		t.Fatalf("initial LastProfileID = %q, want empty", got)
	}
	if _, err := env.m.Start(ctx, p1.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := env.m.LastProfileID(); got != p1.ID {
		t.Errorf("LastProfileID after Start = %q, want %q", got, p1.ID)
	}
	if st := readPersistedState(t, env); st.LastProfileID != p1.ID {
		t.Errorf("persisted LastProfileID after Start = %q, want %q", st.LastProfileID, p1.ID)
	}

	if stopped, err := env.m.Stop(ctx); err != nil || !stopped {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	if got := env.m.LastProfileID(); got != p1.ID {
		t.Errorf("Stop cleared LastProfileID: %q", got)
	}
	if st := readPersistedState(t, env); st.LastProfileID != p1.ID {
		t.Errorf("persisted LastProfileID after Stop = %q, want %q", st.LastProfileID, p1.ID)
	}

	// Switch with no active core starts the target and updates LastProfileID.
	if _, err := env.m.Switch(ctx, model.CoreSingBox, p2.ID); err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if got := env.m.LastProfileID(); got != p2.ID {
		t.Errorf("LastProfileID after Switch = %q, want %q", got, p2.ID)
	}
	if st := readPersistedState(t, env); st.LastProfileID != p2.ID {
		t.Errorf("persisted LastProfileID after Switch = %q, want %q", st.LastProfileID, p2.ID)
	}

	if _, err := env.m.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if got := env.m.LastProfileID(); got != p2.ID {
		t.Errorf("LastProfileID after Restart = %q, want %q", got, p2.ID)
	}

	// Reloading the state file keeps the last profile id.
	if err := env.m.loadStateLocked(); err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if got := env.m.LastProfileID(); got != p2.ID {
		t.Errorf("LastProfileID after reload = %q, want %q", got, p2.ID)
	}
}

func TestLoadStateFallsBackToActiveProfileID(t *testing.T) {
	env, _ := newSystemProxyEnv(t)
	stale := persistedState{
		Active: &model.ActiveRuntime{
			Core:       model.CoreMihomo,
			ProfileID:  "p_fromactive",
			PID:        1073741824,
			APIAddr:    "127.0.0.1:19999",
			APISecret:  "sec",
			ConfigPath: "/nonexistent/runtime.yaml",
			BinaryPath: "/nonexistent/core",
			StartedAt:  time.Now().UTC(),
		},
	}
	writePersistedState(t, env, stale)
	if err := env.m.loadStateLocked(); err != nil {
		t.Fatalf("loadStateLocked: %v", err)
	}
	if got := env.m.LastProfileID(); got != "p_fromactive" {
		t.Errorf("LastProfileID fallback = %q, want p_fromactive", got)
	}
}
