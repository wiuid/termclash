// Package core manages installed core binaries, the single active proxy
// process, health checks and transactional core/profile switching.
package core

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/profile"
	"github.com/termclash/termclash/internal/safety"
)

const (
	defaultHealthTimeout = 15 * time.Second
	defaultStopTimeout   = 10 * time.Second
)

type persistedState struct {
	Active        *model.ActiveRuntime `json:"active,omitempty"`
	LastExit      *model.LastExit      `json:"last_exit,omitempty"`
	SystemProxy   bool                 `json:"system_proxy,omitempty"`
	LastProfileID string               `json:"last_profile_id,omitempty"`
}

type running struct {
	proc     Process
	active   model.ActiveRuntime
	stopping bool
}

type launchPlan struct {
	backup      string
	until       int64
	routed      bool
	revision    int64
	core        model.CoreType
	profileID   string
	profileName string
	runtimePath string
	apiAddr     string
	secret      string
	binaryPath  string
	version     string
}

// Manager is the daemon-side owner of the single active core process.
type Manager struct {
	p         paths.Paths
	profiles  *profile.Manager
	installer *Installer
	adapters  map[model.CoreType]adapter.Adapter
	logger    *slog.Logger
	now       func() time.Time
	starter   Starter

	healthTimeout time.Duration
	stopTimeout   time.Duration

	// systemProxyPath is where the managed login-shell env file is written.
	// It is a field so tests can point it at a temp file instead of /etc.
	systemProxyPath string
	// systemProxyErr records why the last automatic env-file application
	// failed, so SystemProxyStatus can explain Enabled&&!Applied.
	systemProxyErr string
	// traffic is the in-memory dashboard traffic history for the active runtime.
	traffic trafficTracker

	mu      sync.Mutex
	current *running
	state   persistedState
}

// NewManager constructs the manager and reconciles a possibly stale state
// file from a previous daemon process.
func NewManager(p paths.Paths, profiles *profile.Manager, installer *Installer, adapters map[model.CoreType]adapter.Adapter, logger *slog.Logger) (*Manager, error) {
	if profiles == nil || installer == nil {
		return nil, errors.New("core manager requires profile manager and installer")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if err := p.Ensure(); err != nil {
		return nil, err
	}
	m := &Manager{
		p:               p,
		profiles:        profiles,
		installer:       installer,
		adapters:        adapters,
		logger:          logger,
		now:             time.Now,
		starter:         startRealProcess,
		healthTimeout:   defaultHealthTimeout,
		stopTimeout:     defaultStopTimeout,
		systemProxyPath: DefaultSystemProxyPath,
	}
	if p.Root != paths.DefaultRoot {
		m.systemProxyPath = filepath.Join(p.Root, "profile.d", "termclash-proxy.sh")
	}
	if err := m.loadStateLocked(); err != nil {
		return nil, err
	}
	if err := m.recoverOnStartup(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) loadStateLocked() error {
	data, err := os.ReadFile(m.p.StateFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read daemon state: %w", err)
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("parse daemon state %s: %w", m.p.StateFile, err)
	}
	if st.Active != nil {
		a := st.Active
		if !a.Core.Valid() || a.PID <= 0 || a.APIAddr == "" || a.APISecret == "" || a.ConfigPath == "" || a.BinaryPath == "" {
			return fmt.Errorf("daemon state %s contains an invalid active runtime", m.p.StateFile)
		}
		// Older state files did not record the last profile separately; an
		// active runtime is the best available answer.
		if st.LastProfileID == "" {
			st.LastProfileID = a.ProfileID
		}
	}
	m.state = st
	return nil
}

func (m *Manager) saveStateLocked() error {
	data, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WriteFileAtomic(m.p.StateFile, data, 0o600)
}

func (m *Manager) recoverOnStartup() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.state.Active
	if a == nil {
		// No active runtime after a restart: keep the persisted preference but
		// drop any stale managed env file so it cannot point at a dead listener.
		m.applySystemProxyLocked()
		return nil
	}
	ad := m.adapters[a.Core]
	reattach := false
	if ad != nil && processAlive(a.PID) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := ad.Health(ctx, a.APIAddr, a.APISecret)
		cancel()
		reattach = err == nil
	}
	if reattach {
		proc := newExternalProcess(a.PID)
		rp := &running{proc: proc, active: *a}
		m.current = rp
		go m.watch(rp)
		m.scheduleTUNLocked()
		// The reattached runtime is healthy: re-apply the persisted env file, or
		// remove a stale file when the preference is disabled.
		m.applySystemProxyLocked()
		m.logger.Info("reattached to a running core", "core", a.Core, "profile", a.ProfileID, "pid", a.PID)
		return nil
	}
	// If the PID still belongs to our installed binary, it is a leftover managed
	// core that did not answer its authenticated API. Stop it to preserve the
	// single-core invariant. Never signal a PID that no longer matches.
	if processMatchesBinary(a.PID, a.BinaryPath) {
		_ = terminatePID(a.PID)
		deadline := time.Now().Add(3 * time.Second)
		for processAlive(a.PID) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		if processAlive(a.PID) && processMatchesBinary(a.PID, a.BinaryPath) {
			_ = killPID(a.PID)
		}
	}
	m.state.Active = nil
	m.state.LastExit = &model.LastExit{
		Core:      a.Core,
		ProfileID: a.ProfileID,
		PID:       a.PID,
		At:        m.now().UTC(),
		Reason:    "previous managed core was not reachable after daemon restart",
		Abnormal:  true,
	}
	m.applySystemProxyLocked()
	if err := m.saveStateLocked(); err != nil {
		m.logger.Error("could not save reconciled daemon state", "error", safety.SafeErr(err))
	}
	m.logger.Warn("discarded stale active runtime after restart", "core", a.Core, "profile", a.ProfileID, "pid", a.PID)
	return nil
}

func activeInfo(a model.ActiveRuntime) *model.ActiveInfo {
	return &model.ActiveInfo{
		ManagedTUN: a.TUNBackup != "", TrialUntil: a.TrialUntil, Routed: a.Routed,
		Core:        a.Core,
		ProfileID:   a.ProfileID,
		ProfileName: a.ProfileName,
		PID:         a.PID,
		APIAddr:     a.APIAddr,
		Version:     a.Version,
		StartedAt:   a.StartedAt,
	}
}

// ActiveInfo returns a client-safe snapshot of the active runtime, if any.
func (m *Manager) ActiveInfo() *model.ActiveInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeInfoLocked()
}

func (m *Manager) activeInfoLocked() *model.ActiveInfo {
	if m.current == nil {
		return nil
	}
	a := m.current.active
	info := activeInfo(a)
	info.Pending = a.Revision != m.profiles.Revision(model.Profile{ID: a.ProfileID, CoreType: a.Core})
	return info
}

// ActiveProfileID returns the profile currently in use, or "".
func (m *Manager) ActiveProfileID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return ""
	}
	return m.current.active.ProfileID
}

// LastExit returns a copy of the last exit record, if any.
func (m *Manager) LastExit() *model.LastExit {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.LastExit == nil {
		return nil
	}
	cp := *m.state.LastExit
	return &cp
}

// BinaryFor resolves the newest installed core binary.
func (m *Manager) BinaryFor(coreType model.CoreType) (string, error) {
	bin, _, err := m.installer.BinaryFor(coreType)
	return bin, err
}

// ListInfos summarises installed cores and their versions.
func (m *Manager) ListInfos() []model.CoreInfo {
	m.mu.Lock()
	var activeCore model.CoreType
	var activeVer string
	if m.current != nil {
		activeCore = m.current.active.Core
		activeVer = m.current.active.Version
	}
	m.mu.Unlock()
	out := make([]model.CoreInfo, 0, len(model.SupportedCores))
	for _, c := range model.SupportedCores {
		info := model.CoreInfo{Core: c, Versions: []string{}}
		versions, err := m.installer.ListVersions(c)
		if err != nil {
			m.logger.Warn("could not list core versions", "core", c, "error", safety.SafeErr(err))
		} else {
			info.Versions = versions
			info.Installed = len(versions) > 0
		}
		if activeCore == c {
			info.ActiveVersion = activeVer
		}
		out = append(out, info)
	}
	return out
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate API secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate loopback API port: %w", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	return addr.Port, nil
}

func portFromAddr(addr string) (int, error) {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, fmt.Errorf("invalid active API address %q", addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid active API port in %q", addr)
	}
	return port, nil
}

func (m *Manager) rotateCoreLogLocked() {
	info, err := os.Stat(m.p.CoreLog)
	if err != nil || info.Size() < 10<<20 {
		return
	}
	rotated := m.p.CoreLog + ".1"
	_ = os.Remove(rotated)
	if err := os.Rename(m.p.CoreLog, rotated); err != nil {
		m.logger.Warn("could not rotate core log", "error", safety.SafeErr(err))
	}
}

func (m *Manager) runtimePath(coreType model.CoreType, profileID string) (string, error) {
	rnd, err := fsutil.RandomHex(4)
	if err != nil {
		return "", err
	}
	ext := "yaml"
	if coreType == model.CoreSingBox {
		ext = "json"
	}
	return filepath.Join(m.p.RunDir, fmt.Sprintf("runtime-%s-%s-%s.%s", coreType, profileID, rnd, ext)), nil
}

func (m *Manager) preparePlanLocked(ctx context.Context, p model.Profile, apiPort int, secret string) (launchPlan, error) {
	ad := m.adapters[p.CoreType]
	if ad == nil {
		return launchPlan{}, apperr.New(apperr.CodeUnsupported, "no adapter registered for core %s", p.CoreType)
	}
	binaryPath, ver, err := m.installer.BinaryFor(p.CoreType)
	if err != nil {
		return launchPlan{}, err
	}
	runtimePath, err := m.runtimePath(p.CoreType, p.ID)
	if err != nil {
		return launchPlan{}, err
	}
	data, revision, err := m.profiles.Effective(p)
	if err != nil {
		return launchPlan{}, err
	}
	src := runtimePath + ".source"
	if err = fsutil.WriteFileAtomic(src, data, 0600); err != nil {
		return launchPlan{}, err
	}
	defer os.Remove(src)
	if err := ad.BuildRuntime(src, runtimePath, apiPort, secret); err != nil {
		_ = os.Remove(runtimePath)
		return launchPlan{}, apperr.Wrap(apperr.CodeValidationFailed, err, "could not prepare %s runtime configuration", p.CoreType)
	}
	if err := ad.Validate(ctx, binaryPath, runtimePath); err != nil {
		_ = os.Remove(runtimePath)
		return launchPlan{}, err
	}
	return launchPlan{
		revision: revision, core: p.CoreType,
		profileID:   p.ID,
		profileName: p.Name,
		runtimePath: runtimePath,
		apiAddr:     fmt.Sprintf("127.0.0.1:%d", apiPort),
		secret:      secret,
		binaryPath:  binaryPath,
		version:     ver,
	}, nil
}

func (m *Manager) chooseTargetProfileLocked(ctx context.Context, coreType model.CoreType, profileRef string) (model.Profile, error) {
	if !coreType.Valid() {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "unsupported core %q", coreType)
	}
	if strings.TrimSpace(profileRef) != "" {
		p, err := m.profiles.Resolve(ctx, profileRef)
		if err != nil {
			return model.Profile{}, err
		}
		if p.CoreType != coreType {
			return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "profile %q targets %s, not %s", p.ID, p.CoreType, coreType)
		}
		return p, nil
	}
	profiles, err := m.profiles.List(ctx)
	if err != nil {
		return model.Profile{}, err
	}
	var best model.Profile
	found := false
	for _, p := range profiles {
		if p.CoreType != coreType {
			continue
		}
		if !found || p.UpdatedAt.After(best.UpdatedAt) || (p.UpdatedAt.Equal(best.UpdatedAt) && p.CreatedAt.After(best.CreatedAt)) {
			best = p
			found = true
		}
	}
	if !found {
		return model.Profile{}, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "there is no %s profile to start", coreType),
			fmt.Sprintf("Add one first: termclash profile add-url --name NAME --url URL --core %s", coreType))
	}
	return best, nil
}

// Start launches a profile when no core is active.
func (m *Manager) Start(ctx context.Context, profileRef string) (model.ActiveInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		return model.ActiveInfo{}, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "a core is already running (%s, profile %s)", m.current.active.Core, m.current.active.ProfileID),
			"Use 'termclash core switch <core>' to change profiles, or 'termclash core restart'.")
	}
	p, err := m.profiles.Resolve(ctx, profileRef)
	if err != nil {
		return model.ActiveInfo{}, err
	}
	port, err := allocateLoopbackPort()
	if err != nil {
		return model.ActiveInfo{}, err
	}
	secret, err := newSecret()
	if err != nil {
		return model.ActiveInfo{}, err
	}
	plan, err := m.preparePlanLocked(ctx, p, port, secret)
	if err != nil {
		return model.ActiveInfo{}, err
	}
	_, active, err := m.launchPreparedLocked(ctx, plan)
	if err != nil {
		_ = os.Remove(plan.runtimePath)
		return model.ActiveInfo{}, err
	}
	return *activeInfo(active), nil
}

func startupExitError(err error) error {
	if err == nil {
		return errors.New("process exited during startup")
	}
	return err
}

func (m *Manager) waitHealthyLocked(ctx context.Context, proc Process, ad adapter.Adapter, active model.ActiveRuntime, logPath string) error {
	deadline := time.NewTimer(m.healthTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		err := ad.Health(probeCtx, active.APIAddr, active.APISecret)
		cancel()
		if err == nil {
			select {
			case exitErr := <-proc.Done():
				return fmt.Errorf("%s exited during startup: %s", active.Core, safety.SafeErr(startupExitError(exitErr)))
			default:
				return nil
			}
		}
		lastErr = err
		select {
		case exitErr := <-proc.Done():
			reason := safety.SafeErr(startupExitError(exitErr))
			return fmt.Errorf("%s exited during startup: %s%s", active.Core, reason, logTailHint(logPath))
		case <-ctx.Done():
			return fmt.Errorf("startup cancelled while waiting for %s health: %w", active.Core, ctx.Err())
		case <-deadline.C:
			return fmt.Errorf("%s API on %s was not healthy within %s: %s%s", active.Core, active.APIAddr, m.healthTimeout, safety.SafeErr(lastErr), logTailHint(logPath))
		case <-ticker.C:
		}
	}
}

func logTailHint(logPath string) string {
	info, err := os.Stat(logPath)
	if err != nil || info.Size() == 0 {
		return ""
	}
	return " (see the core log at " + logPath + ")"
}

func (m *Manager) forceStopProcess(proc Process) {
	select {
	case <-proc.Done():
		return
	default:
	}
	_ = proc.Terminate()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-proc.Done():
		return
	case <-timer.C:
	}
	_ = proc.Kill()
	timer2 := time.NewTimer(2 * time.Second)
	defer timer2.Stop()
	select {
	case <-proc.Done():
	case <-timer2.C:
	}
}

func (m *Manager) launchPreparedLocked(ctx context.Context, plan launchPlan) (*running, model.ActiveRuntime, error) {
	ad := m.adapters[plan.core]
	if ad == nil {
		return nil, model.ActiveRuntime{}, apperr.New(apperr.CodeUnsupported, "no adapter registered for core %s", plan.core)
	}
	if m.current != nil {
		return nil, model.ActiveRuntime{}, apperr.New(apperr.CodeFailedPrecondition, "a core is already running")
	}
	if err := os.MkdirAll(m.p.CoreRunDir, 0o700); err != nil {
		return nil, model.ActiveRuntime{}, err
	}
	m.rotateCoreLogLocked()
	args := ad.RunArgs(plan.runtimePath, m.p.CoreRunDir)
	proc, err := m.starter(plan.binaryPath, args, m.p.CoreRunDir, m.p.CoreLog)
	if err != nil {
		return nil, model.ActiveRuntime{}, apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not start %s", plan.core)
	}
	active := model.ActiveRuntime{
		TUNBackup: plan.backup, TrialUntil: plan.until, Routed: plan.routed,
		Revision: plan.revision, Core: plan.core,
		ProfileID:   plan.profileID,
		ProfileName: plan.profileName,
		PID:         proc.PID(),
		APIAddr:     plan.apiAddr,
		APISecret:   plan.secret,
		ConfigPath:  plan.runtimePath,
		BinaryPath:  plan.binaryPath,
		Version:     plan.version,
		StartedAt:   m.now().UTC(),
	}
	if err := m.waitHealthyLocked(ctx, proc, ad, active, m.p.CoreLog); err != nil {
		m.forceStopProcess(proc)
		return nil, model.ActiveRuntime{}, apperr.Hint(apperr.Wrap(apperr.CodeFailedPrecondition, err, "%s failed its startup health check", plan.core),
			"The process was stopped. Inspect the core log and validate the profile.")
	}
	rp := &running{proc: proc, active: active}
	m.current = rp
	a := active
	prevProfileID := m.state.LastProfileID
	m.state.Active = &a
	m.state.LastExit = nil
	m.state.LastProfileID = a.ProfileID
	if err := m.saveStateLocked(); err != nil {
		m.current = nil
		m.state.Active = nil
		m.state.LastProfileID = prevProfileID
		m.forceStopProcess(proc)
		return nil, model.ActiveRuntime{}, apperr.Wrap(apperr.CodeInternal, err, "core started but state could not be persisted; it was stopped")
	}
	go m.watch(rp)
	// The core is healthy and persisted; apply the system-proxy preference as a
	// best-effort follow-up. Failures are surfaced via SystemProxyStatus.Reason.
	m.applySystemProxyLocked()
	m.logger.Info("core started", "core", plan.core, "profile", plan.profileID, "pid", proc.PID(), "api", plan.apiAddr)
	return rp, active, nil
}

func (m *Manager) watch(rp *running) {
	exitErr := <-rp.proc.Done()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != rp {
		return
	}
	if rp.stopping {
		// Stop() owns state cleanup while it is in progress.
		return
	}
	m.current = nil
	a := rp.active
	m.state.Active = nil
	reason := "process exited unexpectedly"
	if exitErr != nil {
		reason = safety.SafeErr(exitErr)
	}
	m.state.LastExit = &model.LastExit{
		Core:      a.Core,
		ProfileID: a.ProfileID,
		PID:       a.PID,
		At:        m.now().UTC(),
		Reason:    reason,
		Abnormal:  true,
	}
	// The managed listener is gone: remove the env file but keep the persisted
	// preference so the next start re-applies it.
	m.applySystemProxyLocked()
	if err := m.saveStateLocked(); err != nil {
		m.logger.Error("could not persist core exit state", "error", safety.SafeErr(err))
	}
	_ = os.Remove(a.ConfigPath)
	if a.TUNBackup != "" {
		_ = os.Remove(a.TUNBackup)
	}
	m.logger.Warn("managed core exited unexpectedly", "core", a.Core, "profile", a.ProfileID, "pid", a.PID, "error", reason)
}

// stopLocked stops the active core and records a normal-user stop. It returns
// true when a process was stopped.
func (m *Manager) stopLocked(ctx context.Context, reason string) (bool, error) {
	rp := m.current
	if rp == nil {
		return false, nil
	}
	// Capture the last partial minute before graceful stop, reload or switch.
	if inspector, ok := m.adapters[rp.active.Core].(adapter.Inspector); ok {
		sampleCtx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
		snap, err := inspector.Connections(sampleCtx, rp.active.APIAddr, rp.active.APISecret)
		cancel()
		if err == nil {
			if _, err = m.ledgerLocked(rp.active.StartedAt, snap); err != nil {
				m.logger.Warn("final traffic sample could not be saved")
			}
		}
	}
	rp.stopping = true
	select {
	case <-rp.proc.Done():
		// It exited just before we signalled it.
	default:
		if err := rp.proc.Terminate(); err != nil {
			select {
			case <-rp.proc.Done():
			default:
				rp.stopping = false
				return false, apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not signal %s process %d", rp.active.Core, rp.active.PID)
			}
		}
	}
	waitTimer := time.NewTimer(m.stopTimeout)
	defer waitTimer.Stop()
	select {
	case <-rp.proc.Done():
	case <-ctx.Done():
		rp.stopping = false
		return false, ctx.Err()
	case <-waitTimer.C:
		_ = rp.proc.Kill()
		killTimer := time.NewTimer(2 * time.Second)
		defer killTimer.Stop()
		select {
		case <-rp.proc.Done():
		case <-killTimer.C:
			rp.stopping = false
			return false, apperr.New(apperr.CodeFailedPrecondition, "%s process %d did not stop even after SIGKILL", rp.active.Core, rp.active.PID)
		}
	}
	m.current = nil
	a := rp.active
	m.state.Active = nil
	m.state.LastExit = &model.LastExit{
		Core:      a.Core,
		ProfileID: a.ProfileID,
		PID:       a.PID,
		At:        m.now().UTC(),
		Reason:    reason,
		Abnormal:  false,
	}
	// Keep the persisted preference; remove the file now that no listener is
	// active. The next successful start re-applies it automatically.
	m.applySystemProxyLocked()
	_ = os.Remove(a.ConfigPath)
	if a.TUNBackup != "" && reason != "TUN restore" {
		_ = os.Remove(a.TUNBackup)
	}
	if err := m.saveStateLocked(); err != nil {
		m.logger.Error("core stopped but state could not be saved", "error", safety.SafeErr(err))
		return true, apperr.Wrap(apperr.CodeInternal, err, "core stopped but daemon state could not be saved")
	}
	m.logger.Info("core stopped", "core", a.Core, "profile", a.ProfileID, "pid", a.PID, "reason", reason)
	return true, nil
}

// Stop stops the active core. Stopping when nothing runs is a no-op.
func (m *Manager) Stop(ctx context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopLocked(ctx, "stopped by user")
}

// Shutdown stops the managed core during daemon shutdown.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.stopLocked(ctx, "daemon shutting down")
	return err
}

func (m *Manager) rollbackPlanLocked(a model.ActiveRuntime) (launchPlan, error) {
	rnd, err := fsutil.RandomHex(4)
	if err != nil {
		return launchPlan{}, err
	}
	ext := "yaml"
	if a.Core == model.CoreSingBox {
		ext = "json"
	}
	dest := filepath.Join(m.p.RunDir, fmt.Sprintf("rollback-%s-%s.%s", a.ProfileID, rnd, ext))
	if err := fsutil.CopyFileAtomic(a.ConfigPath, dest, 0o600); err != nil {
		return launchPlan{}, apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not back up the current runtime before switching")
	}
	return launchPlan{
		revision: a.Revision, core: a.Core,
		profileID:   a.ProfileID,
		profileName: a.ProfileName,
		runtimePath: dest,
		apiAddr:     a.APIAddr,
		secret:      a.APISecret,
		binaryPath:  a.BinaryPath,
		version:     a.Version,
	}, nil
}

// Switch transactionally changes the running core/profile. The target runtime
// is fully prepared and validated before the old core is stopped. If the target
// fails to start or become healthy, the old runtime is restarted from a byte
// copy with its original profile, API address, secret, binary and version.
func (m *Manager) Switch(ctx context.Context, coreType model.CoreType, profileRef string) (model.ActiveInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.switchLocked(ctx, coreType, profileRef)
}

// Reload checks the expected ID under the switch lock so a concurrent switch
// cannot silently bring back an older profile.
func (m *Manager) Reload(ctx context.Context, expected string) (model.ActiveInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil || (expected != "" && expected != m.current.active.ProfileID) {
		return model.ActiveInfo{}, apperr.New(apperr.CodeFailedPrecondition, "requested profile is not active")
	}
	a := m.current.active
	return m.switchLocked(ctx, a.Core, a.ProfileID)
}
func (m *Manager) switchLocked(ctx context.Context, coreType model.CoreType, profileRef string) (model.ActiveInfo, error) {
	if m.current != nil && m.current.active.TUNBackup != "" {
		return model.ActiveInfo{}, apperr.New(apperr.CodeFailedPrecondition, "disable managed TUN before switching")
	}
	if !coreType.Valid() {
		return model.ActiveInfo{}, apperr.New(apperr.CodeInvalidArgument, "unsupported core %q", coreType)
	}
	target, err := m.chooseTargetProfileLocked(ctx, coreType, profileRef)
	if err != nil {
		return model.ActiveInfo{}, err
	}
	var old *model.ActiveRuntime
	var oldPlan launchPlan
	port := 0
	if m.current != nil {
		a := m.current.active
		old = &a
		port, err = portFromAddr(a.APIAddr)
		if err != nil {
			return model.ActiveInfo{}, err
		}
	}
	if port == 0 {
		port, err = allocateLoopbackPort()
		if err != nil {
			return model.ActiveInfo{}, err
		}
	}
	secret, err := newSecret()
	if err != nil {
		return model.ActiveInfo{}, err
	}
	plan, err := m.preparePlanLocked(ctx, target, port, secret)
	if err != nil {
		return model.ActiveInfo{}, err
	}
	if old == nil {
		_, active, launchErr := m.launchPreparedLocked(ctx, plan)
		if launchErr != nil {
			_ = os.Remove(plan.runtimePath)
			return model.ActiveInfo{}, launchErr
		}
		return *activeInfo(active), nil
	}
	oldPlan, err = m.rollbackPlanLocked(*old)
	if err != nil {
		_ = os.Remove(plan.runtimePath)
		return model.ActiveInfo{}, err
	}
	stopped, stopErr := m.stopLocked(ctx, "stopped for core switch")
	if stopErr != nil {
		_ = os.Remove(plan.runtimePath)
		_ = os.Remove(oldPlan.runtimePath)
		return model.ActiveInfo{}, stopErr
	}
	if !stopped {
		_ = os.Remove(plan.runtimePath)
		_ = os.Remove(oldPlan.runtimePath)
		return model.ActiveInfo{}, apperr.New(apperr.CodeInternal, "switch could not locate the previously active core")
	}
	_, active, startErr := m.launchPreparedLocked(ctx, plan)
	if startErr == nil {
		_ = os.Remove(oldPlan.runtimePath)
		return *activeInfo(active), nil
	}
	_ = os.Remove(plan.runtimePath)
	// Rollback must not inherit a cancelled switch context.
	rollbackCtx, cancel := context.WithTimeout(context.Background(), m.healthTimeout+30*time.Second)
	defer cancel()
	_, rollbackActive, rbErr := m.launchPreparedLocked(rollbackCtx, oldPlan)
	if rbErr != nil {
		_ = os.Remove(oldPlan.runtimePath)
		message := fmt.Sprintf("switch to %s failed: %s; rollback to %s also failed: %s", coreType, safety.SafeErr(startErr), old.Core, safety.SafeErr(rbErr))
		return model.ActiveInfo{}, &apperr.Error{
			Code:    apperr.CodeSwitchFailed,
			Message: message,
			Hint:    "No core is running. Inspect the core log, then use 'termclash core start <profile>'.",
			Details: map[string]any{"rolled_back": false, "target_core": coreType, "previous_core": old.Core},
		}
	}
	message := fmt.Sprintf("switch to %s failed: %s; rolled back to %s profile %q", coreType, safety.SafeErr(startErr), old.Core, old.ProfileName)
	if old.ProfileName == "" {
		message = fmt.Sprintf("switch to %s failed: %s; rolled back to %s profile %s", coreType, safety.SafeErr(startErr), old.Core, old.ProfileID)
	}
	return model.ActiveInfo{}, &apperr.Error{
		Code:    apperr.CodeSwitchFailed,
		Message: message,
		Hint:    "The previous runtime is running again with its original config, port and secret.",
		Details: map[string]any{"rolled_back": true, "active": activeInfo(rollbackActive)},
	}
}

// Restart stops and starts the current runtime from an exact copy of its
// already-validated runtime config, preserving the API port and secret.
func (m *Manager) Restart(ctx context.Context) (model.ActiveInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return model.ActiveInfo{}, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "no core is running"), "Start one with 'termclash core start <profile>'.")
	}
	old := m.current.active
	if old.TUNBackup != "" {
		return model.ActiveInfo{}, apperr.New(apperr.CodeFailedPrecondition, "disable managed TUN before restarting")
	}
	plan, err := m.rollbackPlanLocked(old)
	if err != nil {
		return model.ActiveInfo{}, err
	}
	if _, err := m.stopLocked(ctx, "stopped for restart"); err != nil {
		_ = os.Remove(plan.runtimePath)
		return model.ActiveInfo{}, err
	}
	_, active, startErr := m.launchPreparedLocked(ctx, plan)
	if startErr != nil {
		_ = os.Remove(plan.runtimePath)
		return model.ActiveInfo{}, &apperr.Error{
			Code:    apperr.CodeFailedPrecondition,
			Message: fmt.Sprintf("restart of %s failed; no core is running: %s", old.Core, safety.SafeErr(startErr)),
			Hint:    "Inspect the core log, fix the configuration with 'termclash profile edit', then start a profile again.",
		}
	}
	return *activeInfo(active), nil
}

func (m *Manager) activeAdapterLocked() (model.ActiveRuntime, adapter.Adapter, error) {
	if m.current == nil {
		return model.ActiveRuntime{}, nil, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "no core is running"), "Start a profile first: termclash core start <profile>.")
	}
	a := m.current.active
	ad := m.adapters[a.Core]
	if ad == nil {
		return model.ActiveRuntime{}, nil, apperr.New(apperr.CodeUnsupported, "no adapter registered for %s", a.Core)
	}
	return a, ad, nil
}

func (m *Manager) activeAdapter() (model.ActiveRuntime, adapter.Adapter, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeAdapterLocked()
}

// ProxyGroups fetches live proxy groups from the active core's local API.
func (m *Manager) ProxyGroups(ctx context.Context) (model.ProxySnapshot, error) {
	a, ad, err := m.activeAdapter()
	if err != nil {
		return model.ProxySnapshot{}, err
	}
	snap, err := ad.ProxyGroups(ctx, a.APIAddr, a.APISecret)
	if err != nil {
		return model.ProxySnapshot{}, err
	}
	var order []string
	if orderer, ok := ad.(adapter.ProxyGroupOrderer); ok {
		names, orderErr := orderer.ProxyGroupOrder(a.ConfigPath)
		if orderErr != nil {
			m.logger.Warn("could not read subscription proxy-group order", "error", safety.SafeErr(orderErr))
		} else {
			order = names
		}
	}
	snap.Groups = reorderProxyGroups(snap.Groups, order)
	return snap, nil
}

// reorderProxyGroups puts groups in the subscription's declared order and
// always places the synthetic GLOBAL group last. The Clash /proxies endpoint
// returns a map, so without this the TUI starts on GLOBAL and fills the page
// with every proxy instead of showing the subscription's own first group.
func reorderProxyGroups(groups []model.ProxyGroup, order []string) []model.ProxyGroup {
	if len(groups) == 0 {
		return groups
	}
	byName := make(map[string]model.ProxyGroup, len(groups))
	for _, g := range groups {
		byName[g.Name] = g
	}
	used := make(map[string]bool, len(groups))
	out := make([]model.ProxyGroup, 0, len(groups))
	add := func(name string) {
		if name == "GLOBAL" || used[name] {
			return
		}
		if g, ok := byName[name]; ok {
			out = append(out, g)
			used[name] = true
		}
	}
	for _, name := range order {
		add(name)
	}
	for _, g := range groups {
		add(g.Name)
	}
	if g, ok := byName["GLOBAL"]; ok {
		out = append(out, g)
	}
	return out
}

// SelectProxy switches a real selector group in the active core.
func (m *Manager) SelectProxy(ctx context.Context, group, node string) error {
	if strings.TrimSpace(group) == "" || strings.TrimSpace(node) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "group and node names are required")
	}
	a, ad, err := m.activeAdapter()
	if err != nil {
		return err
	}
	return ad.SelectProxy(ctx, a.APIAddr, a.APISecret, group, node)
}

// TestProxy measures a node or group through the active core.
func (m *Manager) TestProxy(ctx context.Context, group, node, testURL string) (int, error) {
	if strings.TrimSpace(group) == "" || strings.TrimSpace(node) == "" {
		return 0, apperr.New(apperr.CodeInvalidArgument, "group and node names are required")
	}
	if testURL == "" {
		testURL = model.DefaultProxyTestURL
	}
	a, ad, err := m.activeAdapter()
	if err != nil {
		return 0, err
	}
	return ad.TestProxy(ctx, a.APIAddr, a.APISecret, node, testURL)
}

// Connections fetches live connections from the active core's local API. The
// capability is optional: adapters that do not implement adapter.Inspector are
// reported as unsupported rather than synthesising data.
func (m *Manager) Connections(ctx context.Context) (model.ConnectionSnapshot, error) {
	a, ad, err := m.activeAdapter()
	if err != nil {
		return model.ConnectionSnapshot{}, err
	}
	inspector, ok := ad.(adapter.Inspector)
	if !ok {
		return model.ConnectionSnapshot{}, apperr.New(apperr.CodeUnsupported, "%s does not support live connection inspection", a.Core)
	}
	return inspector.Connections(ctx, a.APIAddr, a.APISecret)
}

// CloseConnection terminates one live connection in the active core. An empty
// id is rejected before the adapter is consulted.
func (m *Manager) CloseConnection(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "a connection id is required")
	}
	a, ad, err := m.activeAdapter()
	if err != nil {
		return err
	}
	inspector, ok := ad.(adapter.Inspector)
	if !ok {
		return apperr.New(apperr.CodeUnsupported, "%s does not support closing connections", a.Core)
	}
	return inspector.CloseConnection(ctx, a.APIAddr, a.APISecret, id)
}

// ProxyEndpoint reports the loopback HTTP/SOCKS listener URLs discovered from
// the active runtime config. It does not contact the core.
func (m *Manager) ProxyEndpoint(ctx context.Context) (model.ProxyEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeEndpointLocked()
}

// LastProfileID returns the profile id of the most recent successful core
// start/switch/restart. It survives Stop and daemon restarts.
func (m *Manager) LastProfileID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.LastProfileID
}

// proxyMode reads the active core's routing mode. An adapter without
// ModeController is reported as unsupported with a reason and the known mode
// names, not as an error.
func (m *Manager) proxyMode(ctx context.Context, a model.ActiveRuntime, ad adapter.Adapter) (model.ProxyMode, error) {
	modes := append([]string(nil), model.ProxyModes...)
	controller, ok := ad.(adapter.ModeController)
	if !ok {
		return model.ProxyMode{
			Supported: false,
			Modes:     modes,
			Reason:    "The active core does not expose Clash mode switching",
		}, nil
	}
	mode, err := controller.Mode(ctx, a.APIAddr, a.APISecret)
	if err != nil {
		return model.ProxyMode{}, err
	}
	return model.ProxyMode{
		Supported: true,
		Mode:      strings.ToLower(strings.TrimSpace(mode)),
		Modes:     modes,
	}, nil
}

// ProxyMode reports the active core's routing mode capability. A core that does
// not implement adapter.ModeController is not an error: it returns
// Supported:false, Modes ["rule","global","direct"] and a Reason.
func (m *Manager) ProxyMode(ctx context.Context) (model.ProxyMode, error) {
	a, ad, err := m.activeAdapter()
	if err != nil {
		return model.ProxyMode{}, err
	}
	return m.proxyMode(ctx, a, ad)
}

// SetProxyMode switches the active core's routing mode. Only the lowercase
// Clash modes rule, global and direct are accepted.
func (m *Manager) SetProxyMode(ctx context.Context, mode string) error {
	mode = strings.TrimSpace(mode)
	if !model.ValidProxyMode(mode) {
		return apperr.New(apperr.CodeInvalidArgument, "proxy mode must be one of rule, global or direct")
	}
	a, ad, err := m.activeAdapter()
	if err != nil {
		return err
	}
	controller, ok := ad.(adapter.ModeController)
	if !ok {
		return apperr.New(apperr.CodeUnsupported, "%s does not support proxy mode switching", a.Core)
	}
	return controller.SetMode(ctx, a.APIAddr, a.APISecret, mode)
}

// Dashboard returns one consistent dashboard snapshot for the active core. It
// requires an active core and an adapter that supports Inspector connections.
// Reading the routing mode is best-effort: a failure is reported inside Mode
// instead of failing the whole snapshot.
func (m *Manager) Dashboard(ctx context.Context) (model.DashboardSnapshot, error) {
	a, ad, err := m.activeAdapter()
	if err != nil {
		return model.DashboardSnapshot{}, err
	}
	inspector, ok := ad.(adapter.Inspector)
	if !ok {
		return model.DashboardSnapshot{}, apperr.New(apperr.CodeUnsupported, "%s does not support live connection inspection", a.Core)
	}
	connections, connErr := inspector.Connections(ctx, a.APIAddr, a.APISecret)
	if ctx.Err() != nil {
		return model.DashboardSnapshot{}, ctx.Err()
	}
	mode, modeErr := m.proxyMode(ctx, a, ad)
	if modeErr != nil {
		mode = model.ProxyMode{
			Supported: false,
			Modes:     append([]string(nil), model.ProxyModes...),
			Reason:    "Could not read the active core's routing mode: " + safety.SafeErr(modeErr),
		}
	}
	m.mu.Lock()
	if m.current == nil || m.current.active != a {
		m.mu.Unlock()
		return model.DashboardSnapshot{}, apperr.New(apperr.CodeFailedPrecondition, "the active core changed while loading the dashboard")
	}
	var traffic model.TrafficMonitor
	var warning string
	if connErr == nil {
		traffic = m.traffic.sample(trafficIdentityOf(a), m.now(), connections)
	} else {
		warning = "Connection data unavailable"
	}
	systemProxy := m.systemProxyStatusLocked()
	m.mu.Unlock()
	return model.DashboardSnapshot{
		Traffic: traffic, ConnectionsError: warning,
		Connections: connections,
		Mode:        mode,
		SystemProxy: systemProxy,
	}, nil
}
