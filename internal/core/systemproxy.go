package core

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/safety"
)

// DefaultSystemProxyPath is the login-shell environment file managed by
// TermClash. Rocky Linux sources /etc/profile.d/*.sh for new login shells.
const DefaultSystemProxyPath = "/etc/profile.d/termclash-proxy.sh"

const (
	systemProxyNoActiveReason   = "no active core"
	systemProxyNoListenerReason = "profile exposes no local HTTP/SOCKS listener"
)

// shellSingleQuote quotes s as one POSIX sh single-quoted word. A single quote
// inside s is written as '\” (close quote, escaped quote, reopen quote).
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// validateProxyURL ensures only credential-free loopback proxy URLs ever reach
// the world-readable login-shell env file.
func validateProxyURL(raw, protocol string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("invalid %s proxy URL %q", protocol, raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if protocol == "HTTP" {
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("HTTP proxy URL %q must use http or https", raw)
		}
	} else if scheme != "socks" && scheme != "socks4" && scheme != "socks4a" && scheme != "socks5" && scheme != "socks5h" {
		return fmt.Errorf("SOCKS proxy URL %q has unsupported scheme %q", raw, u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("%s proxy URL must not contain credentials", protocol)
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%s proxy URL %q is not loopback", protocol, raw)
	}
	return nil
}

// renderSystemProxyEnv builds the POSIX sh env file contents for endpoint.
// Protocol blocks with no endpoint are omitted; NO_PROXY is always written.
func renderSystemProxyEnv(ep model.ProxyEndpoint) ([]byte, error) {
	if ep.HTTP == "" && ep.SOCKS == "" {
		return nil, fmt.Errorf("no local HTTP or SOCKS proxy endpoint is available")
	}
	if ep.HTTP != "" {
		if err := validateProxyURL(ep.HTTP, "HTTP"); err != nil {
			return nil, err
		}
	}
	if ep.SOCKS != "" {
		if err := validateProxyURL(ep.SOCKS, "SOCKS"); err != nil {
			return nil, err
		}
	}
	var b strings.Builder
	b.WriteString("# Managed by TermClash. Do not edit; toggle from the dashboard.\n")
	if ep.HTTP != "" {
		q := shellSingleQuote(ep.HTTP)
		fmt.Fprintf(&b, "export HTTP_PROXY=%s\n", q)
		fmt.Fprintf(&b, "export HTTPS_PROXY=%s\n", q)
		fmt.Fprintf(&b, "export http_proxy=%s\n", q)
		fmt.Fprintf(&b, "export https_proxy=%s\n", q)
	}
	if ep.SOCKS != "" {
		q := shellSingleQuote(ep.SOCKS)
		fmt.Fprintf(&b, "export ALL_PROXY=%s\n", q)
		fmt.Fprintf(&b, "export all_proxy=%s\n", q)
	}
	b.WriteString("export NO_PROXY='localhost,127.0.0.1,::1'\n")
	b.WriteString("export no_proxy='localhost,127.0.0.1,::1'\n")
	b.WriteString("export TERMCLASH_PROXY_ACTIVE=1\n")
	return []byte(b.String()), nil
}

// activeEndpointLocked resolves the loopback proxy endpoint of the active
// runtime. Callers must already hold m.mu.
func (m *Manager) activeEndpointLocked() (model.ProxyEndpoint, error) {
	a, ad, err := m.activeAdapterLocked()
	if err != nil {
		return model.ProxyEndpoint{}, err
	}
	provider, ok := ad.(adapter.LocalEndpointProvider)
	if !ok {
		return model.ProxyEndpoint{}, apperr.New(apperr.CodeUnsupported, "%s does not support local proxy endpoint discovery", a.Core)
	}
	if strings.TrimSpace(a.ConfigPath) == "" {
		return model.ProxyEndpoint{}, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active core has no runtime config path"),
			"Restart the core so TermClash regenerates its runtime config.")
	}
	return provider.LocalEndpoint(a.ConfigPath)
}

func (m *Manager) writeSystemProxyFileLocked(content []byte) error {
	path := strings.TrimSpace(m.systemProxyPath)
	if path == "" {
		return errors.New("system proxy env file path is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, content, 0o644)
}

func (m *Manager) removeSystemProxyFileLocked() error {
	path := strings.TrimSpace(m.systemProxyPath)
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (m *Manager) removeSystemProxyFileBestEffortLocked() {
	if err := m.removeSystemProxyFileLocked(); err != nil {
		m.logger.Warn("could not remove system proxy environment file", "path", m.systemProxyPath, "error", safety.SafeErr(err))
	}
}

// SystemProxyStatus reports the persisted system-proxy preference and whether
// the managed env file is currently applied to an active core.
func (m *Manager) SystemProxyStatus() model.SystemProxyStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.systemProxyStatusLocked()
}

// systemProxyStatusLocked derives the status from the persisted flag, the
// active runtime and the managed file. Callers must hold m.mu.
func (m *Manager) systemProxyStatusLocked() model.SystemProxyStatus {
	status := model.SystemProxyStatus{
		Enabled: m.state.SystemProxy,
		Path:    m.systemProxyPath,
	}
	if !status.Enabled {
		return status
	}
	if m.current == nil {
		status.Reason = systemProxyNoActiveReason
		return status
	}
	if m.systemProxyErr != "" {
		status.Reason = m.systemProxyErr
		return status
	}
	info, err := os.Stat(m.systemProxyPath)
	if err == nil && info.Mode().IsRegular() {
		status.Applied = true
		return status
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		status.Reason = "cannot read system proxy env file: " + safety.SafeErr(err)
		return status
	}
	status.Reason = systemProxyNoListenerReason
	return status
}

// applySystemProxyLocked applies the persisted preference to the current
// runtime. It is best-effort: core start/stop/switch must never fail because
// the env file could not be written. Failures become the status Reason.
// Callers must hold m.mu.
func (m *Manager) applySystemProxyLocked() {
	if !m.state.SystemProxy || m.current == nil {
		m.systemProxyErr = ""
		m.removeSystemProxyFileBestEffortLocked()
		return
	}
	ep, err := m.activeEndpointLocked()
	if err != nil {
		m.systemProxyErr = systemProxyNoListenerReason
		m.logger.Warn("could not apply system proxy environment file", "reason", m.systemProxyErr, "error", safety.SafeErr(err))
		m.removeSystemProxyFileBestEffortLocked()
		return
	}
	if ep.HTTP == "" && ep.SOCKS == "" {
		m.systemProxyErr = systemProxyNoListenerReason
		m.logger.Warn("could not apply system proxy environment file", "reason", m.systemProxyErr)
		m.removeSystemProxyFileBestEffortLocked()
		return
	}
	content, err := renderSystemProxyEnv(ep)
	if err != nil {
		m.systemProxyErr = systemProxyNoListenerReason + ": " + safety.SafeErr(err)
		m.logger.Warn("could not apply system proxy environment file", "error", safety.SafeErr(err))
		m.removeSystemProxyFileBestEffortLocked()
		return
	}
	if err := m.writeSystemProxyFileLocked(content); err != nil {
		m.systemProxyErr = "could not write system proxy env file: " + safety.SafeErr(err)
		m.logger.Warn("could not apply system proxy environment file", "error", safety.SafeErr(err))
		m.removeSystemProxyFileBestEffortLocked()
		return
	}
	m.systemProxyErr = ""
}

// SetSystemProxy enables or disables the managed login-shell proxy env file.
// Enabling with an active core writes the file immediately; enabling while
// stopped persists the preference and lets the next core start apply it.
// A missing/unusable endpoint or a write failure returns an error and leaves
// the prior state unchanged.
func (m *Manager) SetSystemProxy(enabled bool) (model.SystemProxyStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !enabled {
		if err := m.removeSystemProxyFileLocked(); err != nil {
			return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not remove system proxy environment file")
		}
		prevEnabled, prevErr := m.state.SystemProxy, m.systemProxyErr
		m.state.SystemProxy = false
		m.systemProxyErr = ""
		if err := m.saveStateLocked(); err != nil {
			m.state.SystemProxy = prevEnabled
			m.systemProxyErr = prevErr
			return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeInternal, err, "could not persist system proxy state")
		}
		return m.systemProxyStatusLocked(), nil
	}

	if m.current == nil {
		// No core yet: remember the preference and drop any stale managed file.
		if err := m.removeSystemProxyFileLocked(); err != nil {
			return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not remove stale system proxy environment file")
		}
		prevEnabled, prevErr := m.state.SystemProxy, m.systemProxyErr
		m.state.SystemProxy = true
		m.systemProxyErr = ""
		if err := m.saveStateLocked(); err != nil {
			m.state.SystemProxy = prevEnabled
			m.systemProxyErr = prevErr
			return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeInternal, err, "could not persist system proxy state")
		}
		return m.systemProxyStatusLocked(), nil
	}

	// Active core: resolve and render before touching state, so a missing
	// listener or bad endpoint leaves the previous preference untouched.
	ep, err := m.activeEndpointLocked()
	if err != nil {
		return m.systemProxyStatusLocked(), err
	}
	if ep.HTTP == "" && ep.SOCKS == "" {
		return m.systemProxyStatusLocked(), apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active profile exposes no local HTTP/SOCKS listener"),
			"Add a mixed, http or socks listener to the profile, then retry.")
	}
	content, err := renderSystemProxyEnv(ep)
	if err != nil {
		return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeFailedPrecondition, err, "the active proxy endpoint is not usable for the env file")
	}
	if err := m.writeSystemProxyFileLocked(content); err != nil {
		return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not write system proxy environment file")
	}
	prevEnabled, prevErr := m.state.SystemProxy, m.systemProxyErr
	m.state.SystemProxy = true
	m.systemProxyErr = ""
	if err := m.saveStateLocked(); err != nil {
		m.state.SystemProxy = prevEnabled
		m.systemProxyErr = prevErr
		if !prevEnabled {
			_ = m.removeSystemProxyFileLocked()
		}
		return m.systemProxyStatusLocked(), apperr.Wrap(apperr.CodeInternal, err, "could not persist system proxy state")
	}
	return m.systemProxyStatusLocked(), nil
}
