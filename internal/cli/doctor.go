package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
)

// The user may opt in to an end-to-end check. Never fall back to a direct
// connection or echo a target containing private query parameters.
func probe(ctx context.Context, ep model.ProxyEndpoint, target *url.URL) string {
	addr := ep.HTTP
	if addr == "" {
		addr = ep.SOCKS
	}
	proxy, err := url.Parse(addr)
	if err != nil || !net.ParseIP(proxy.Hostname()).IsLoopback() || proxy.Port() == "" {
		return "WARN  no loopback proxy endpoint"
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "WARN  invalid probe request"
	}
	resp, err := client.Do(req)
	if err != nil {
		return "WARN  proxy connection failed"
	}
	resp.Body.Close()
	state := "WARN"
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		state = "OK"
	}
	return fmt.Sprintf("%-5s proxy HTTP %d", state, resp.StatusCode)
}

func (a *cliApp) cmdDoctor(args []string) error {
	var target *url.URL
	if len(args) > 0 {
		if len(args) != 2 || args[0] != "--probe" {
			return apperr.New(apperr.CodeInvalidArgument, "usage: doctor [--probe URL]")
		}
		var err error
		target, err = url.Parse(args[1])
		if err != nil || target.User != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") {
			return apperr.New(apperr.CodeInvalidArgument, "expected an HTTP(S) probe target without credentials")
		}
	}
	var rows []string
	if err := a.client.CallTimeout(a.context(), rpc.MethodInspect, rpc.InspectParams{Kind: "doctor"}, &rows); err != nil {
		return err
	}
	var ep model.ProxyEndpoint
	if err := a.client.CallTimeout(a.context(), rpc.MethodProxyEndpoint, nil, &ep); err == nil {
		match := false
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			if v := os.Getenv(k); v != "" && (v == ep.HTTP || v == ep.SOCKS) {
				match = true
			}
		}
		rows = append(rows, fmt.Sprintf("INFO  client proxy environment matches=%t", match))
	}
	if target != nil {
		rows = append(rows, probe(a.context(), ep, target))
	}
	if a.opts.json {
		return a.emitJSON(rows)
	}
	for _, s := range rows {
		fmt.Fprintln(a.out, s)
	}
	return nil
}
