package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/safety"
)

var hostLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")

func validDomain(s string) bool {
	if len(s) > 253 {
		return false
	}
	for _, part := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if !hostLabel.MatchString(part) {
			return false
		}
	}
	return true
}

func (m *Manager) Inspect(ctx context.Context, kind, arg string) ([]string, error) {
	switch kind {
	case "logs":
		return m.logLines()
	case "history":
		return m.history(ctx, arg)
	case "doctor":
		return m.doctor(ctx), nil
	case "dns":
		if !validDomain(arg) {
			return nil, apperr.New(apperr.CodeInvalidArgument, "invalid DNS name")
		}
	case "rules":
		arg = ""
	default:
		return nil, apperr.New(apperr.CodeInvalidArgument, "unknown inspection")
	}
	a, _, err := m.activeAdapter()
	if err != nil {
		return nil, err
	}
	if a.Core != model.CoreMihomo {
		return nil, apperr.New(apperr.CodeUnsupported, "this query requires Mihomo")
	}
	return adapter.InspectMihomo(ctx, a.APIAddr, a.APISecret, arg)
}

var logURL = regexp.MustCompile("(?i)[a-z][a-z0-9+.-]*://[^\\s]+")
var sensitive = regexp.MustCompile("(?i)(authorization|bearer |token|secret|passwd|password|uuid|private.key|api.key|subscription)")

func (m *Manager) logLines() ([]string, error) {
	f, err := os.Open(m.p.CoreLog)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const limit = 64 << 10
	off := max(int64(0), info.Size()-limit)
	data, err := io.ReadAll(io.NewSectionReader(f, off, limit))
	if err != nil {
		return nil, err
	}
	rows := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if off > 0 {
		rows = rows[1:]
	}
	rows = rows[max(0, len(rows)-200):]
	for i, row := range rows {
		if sensitive.MatchString(row) {
			rows[i] = "[REDACTED]"
			continue
		}
		rows[i] = logURL.ReplaceAllString(safety.RedactText(row), "[URL]")
	}
	return rows, nil
}

func (m *Manager) doctor(ctx context.Context) []string {
	out := []string{"OK    daemon"}
	check := func(name string, ok bool) {
		if ok {
			out = append(out, "OK    "+name)
		} else {
			out = append(out, "WARN  "+name)
		}
	}
	a, ad, err := m.activeAdapter()
	if err != nil {
		return append(out, "WARN  no active core; use core start")
	}
	out = append(out, fmt.Sprintf("OK    %s %s", a.Core, a.Version))
	out = append(out, fmt.Sprintf("INFO  managed TUN=%t  auto-route=%t", a.TUNBackup != "", a.Routed))
	check("controller", ad.Health(ctx, a.APIAddr, a.APISecret) == nil)
	_, err = m.Connections(ctx)
	check("connection API", err == nil)
	ep, err := m.ProxyEndpoint(ctx)
	if err != nil || ep.HTTP+ep.SOCKS == "" {
		out = append(out, "WARN  no local proxy endpoint")
	}
	for _, addr := range []string{ep.HTTP, ep.SOCKS} {
		if addr == "" {
			continue
		}
		u, e := url.Parse(addr)
		if e != nil || !net.ParseIP(u.Hostname()).IsLoopback() {
			check("loopback listener", false)
			continue
		}
		d := net.Dialer{Timeout: time.Second}
		conn, e := d.DialContext(ctx, "tcp", u.Host)
		if e == nil {
			conn.Close()
		}
		check(u.Scheme+" "+u.Host, e == nil)
	}
	if info := m.ActiveInfo(); info != nil && info.Pending {
		out = append(out, "WARN  pending configuration; use core reload")
	}
	sys := m.SystemProxyStatus()
	out = append(out, fmt.Sprintf("INFO  shell proxy enabled=%t applied=%t", sys.Enabled, sys.Applied))
	return out
}
