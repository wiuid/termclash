package cli

import (
	"fmt"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
)

// cmdEnv prints shell commands that point proxy-aware tools in the *current*
// shell at the active core's local HTTP/SOCKS listener. Child processes inherit
// the environment; other already-open terminals do not. A child process can
// never change its parent's environment, which is why this is an explicit
// `eval "$(sudo termclash env)"` helper rather than magic in `core start`.
func (a *cliApp) cmdEnv(args []string) error {
	if len(args) != 0 {
		return apperr.New(apperr.CodeInvalidArgument, "env takes no arguments")
	}
	var ep model.ProxyEndpoint
	if err := a.client.CallTimeout(a.context(), rpc.MethodProxyEndpoint, nil, &ep); err != nil {
		return err
	}
	if ep.HTTP == "" && ep.SOCKS == "" {
		return apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active profile exposes no local HTTP or SOCKS inbound"),
			"Make sure the profile has a local mixed/http/socks listener, or rely on a TUN configuration configured by the profile itself.")
	}
	if a.opts.json {
		return a.emitJSON(ep)
	}
	fmt.Fprintln(a.out, "# TermClash: proxy environment for this shell (child processes inherit it).")
	fmt.Fprintln(a.out, "# Load it with: eval \"$(sudo termclash env)\"")
	if ep.HTTP != "" {
		q := shellQuote(ep.HTTP)
		fmt.Fprintf(a.out, "export HTTP_PROXY=%s HTTPS_PROXY=%s http_proxy=%s https_proxy=%s\n", q, q, q, q)
	}
	if ep.SOCKS != "" {
		q := shellQuote(ep.SOCKS)
		fmt.Fprintf(a.out, "export ALL_PROXY=%s all_proxy=%s\n", q, q)
	}
	q := shellQuote("localhost,127.0.0.1,::1")
	fmt.Fprintf(a.out, "export NO_PROXY=%s no_proxy=%s\n", q, q)
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
