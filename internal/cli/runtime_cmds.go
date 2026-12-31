package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/textutil"
)

type dashboardOutput struct {
	Status    model.Status             `json:"status"`
	Dashboard *model.DashboardSnapshot `json:"dashboard,omitempty"`
}

func (a *cliApp) cmdDashboard(args []string) error {
	if len(args) != 0 {
		return apperr.New(apperr.CodeInvalidArgument, "dashboard takes no arguments")
	}
	var status model.Status
	if err := a.client.CallTimeout(a.context(), rpc.MethodStatusGet, nil, &status); err != nil {
		return err
	}
	var dashboard *model.DashboardSnapshot
	if status.Active != nil {
		var snapshot model.DashboardSnapshot
		if err := a.client.CallTimeout(a.context(), rpc.MethodDashboardSnapshot, nil, &snapshot); err != nil {
			return err
		}
		dashboard = &snapshot
	}
	if a.opts.json {
		return a.emitJSON(dashboardOutput{Status: status, Dashboard: dashboard})
	}

	fmt.Fprintf(a.out, "TermClash %s  ·  daemon started %s\n", status.Version, formatTime(status.StartedAt))
	if status.Active != nil {
		name := status.Active.ProfileName
		if name == "" {
			name = status.Active.ProfileID
		}
		fmt.Fprintf(a.out, "Core      running %s %s\n", status.Active.Core, status.Active.Version)
		fmt.Fprintf(a.out, "Profile   %s (%s)\n", truncateCell(name, 60), status.Active.ProfileID)
		fmt.Fprintf(a.out, "Process   pid %d  ·  API %s (loopback only)\n", status.Active.PID, status.Active.APIAddr)
	} else {
		fmt.Fprintln(a.out, "Core      stopped")
	}
	fmt.Fprintf(a.out, "Profiles  %d\n", status.ProfileCount)
	if dashboard == nil {
		fmt.Fprintf(a.out, "System proxy  %s\n", formatSystemProxyState(status.SystemProxy))
		return nil
	}

	fmt.Fprintf(a.out, "Mode      %s\n", formatProxyMode(dashboard.Mode))
	fmt.Fprintf(a.out, "System proxy  %s\n", formatSystemProxyState(dashboard.SystemProxy))
	if dashboard.ConnectionsError != "" {
		fmt.Fprintln(a.out, "Traffic and connections unavailable")
		return nil
	}
	fmt.Fprintf(a.out, "Traffic   up %s/s  down %s/s  ·  peak up %s  down %s\n",
		humanBytes(dashboard.Traffic.Up), humanBytes(dashboard.Traffic.Down),
		humanBytes(dashboard.Traffic.UpPeak), humanBytes(dashboard.Traffic.DownPeak))
	fmt.Fprintf(a.out, "Totals    up %s  down %s  ·  connections %d\n",
		humanBytes(dashboard.Connections.UploadTotal), humanBytes(dashboard.Connections.DownloadTotal),
		len(dashboard.Connections.Connections))
	if len(dashboard.Connections.Connections) > 0 {
		fmt.Fprintln(a.out, "Recent connections:")
		limit := len(dashboard.Connections.Connections)
		if limit > 5 {
			limit = 5
		}
		for _, c := range dashboard.Connections.Connections[:limit] {
			fmt.Fprintf(a.out, "  %s -> %s  (up %s, down %s)\n",
				truncateCell(connectionTarget(c), 48), truncateCell(connectionExit(c), 28),
				humanBytes(c.Upload), humanBytes(c.Download))
		}
	}
	return nil
}

func (a *cliApp) cmdTraffic(args []string) error {
	if len(args) > 0 && args[0] == "history" {
		return a.inspect("history", args[1:])
	}
	if len(args) != 0 {
		return apperr.New(apperr.CodeInvalidArgument, "traffic takes no arguments")
	}
	var snapshot model.ConnectionSnapshot
	if err := a.client.CallTimeout(a.context(), rpc.MethodRequestsSnapshot, nil, &snapshot); err != nil {
		return err
	}
	if a.opts.json {
		return a.emitJSON(snapshot)
	}
	fmt.Fprintf(a.out, "Downloaded: %s  Uploaded: %s  Active connections: %d\n",
		humanBytes(snapshot.DownloadTotal), humanBytes(snapshot.UploadTotal), len(snapshot.Connections))
	writeTrafficBreakdown(a.out, "Active connections - by target:", aggregateConnectionTraffic(&snapshot, true))
	fmt.Fprintln(a.out)
	writeTrafficBreakdown(a.out, "Active connections - by exit:", aggregateConnectionTraffic(&snapshot, false))
	return nil
}

func (a *cliApp) cmdRequests(args []string) error {
	if len(args) == 0 {
		return a.requestsList(nil)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "watch":
		if len(rest) > 0 || a.opts.json {
			return apperr.New(apperr.CodeInvalidArgument, "connections watch takes no arguments or --json")
		}
		for {
			if err := a.requestsList(nil); err != nil {
				return err
			}
			time.Sleep(2 * time.Second)
		}
	case "list":
		return a.requestsList(rest)
	case "close":
		fs := flag.NewFlagSet("requests close", flag.ContinueOnError)
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash requests close <connection-id>")
		}
		id := strings.TrimSpace(pos[0])
		var result model.OperationResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodRequestsClose, rpc.IDParams{ID: id}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Connection closed: %s\n", textutil.Sanitize(id))
		return nil
	case "help":
		return a.showHelpPath(append([]string{"requests"}, rest...))
	default:
		return apperr.New(apperr.CodeInvalidArgument, "unknown requests subcommand %q", sub)
	}
}

func (a *cliApp) requestsList(args []string) error {
	fs := flag.NewFlagSet("requests list", flag.ContinueOnError)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return apperr.New(apperr.CodeInvalidArgument, "usage: termclash requests [list]")
	}
	var snapshot model.ConnectionSnapshot
	if err := a.client.CallTimeout(a.context(), rpc.MethodRequestsSnapshot, nil, &snapshot); err != nil {
		return err
	}
	if a.opts.json {
		return a.emitJSON(snapshot)
	}
	fmt.Fprintf(a.out, "Connections: %d  ·  up %s  ·  down %s\n",
		len(snapshot.Connections), humanBytes(snapshot.UploadTotal), humanBytes(snapshot.DownloadTotal))
	if len(snapshot.Connections) == 0 {
		fmt.Fprintln(a.out, "No active connections.")
		return nil
	}
	rows := make([][]string, 0, len(snapshot.Connections))
	for _, c := range snapshot.Connections {
		rows = append(rows, []string{
			textutil.Sanitize(c.ID),
			truncateCell(connectionTarget(c), 48),
			truncateCell(connectionNetwork(c), 16),
			truncateCell(connectionChains(c), 36),
			humanBytes(c.Upload),
			humanBytes(c.Download),
			truncateCell(connectionRule(c), 32),
		})
	}
	fmt.Fprint(a.out, renderTable([]string{"ID", "TARGET", "NETWORK", "CHAINS", "UPLOAD", "DOWNLOAD", "RULE"}, rows))
	fmt.Fprintln(a.out, "Use 'termclash requests close <id>' with the full ID shown above.")
	return nil
}

func (a *cliApp) cmdSystemProxy(args []string) error {
	if len(args) == 0 || (len(args) == 1 && strings.EqualFold(args[0], "status")) {
		var status model.Status
		if err := a.client.CallTimeout(a.context(), rpc.MethodStatusGet, nil, &status); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(status.SystemProxy)
		}
		a.printSystemProxyStatus(status.SystemProxy)
		return nil
	}
	if len(args) != 1 {
		return apperr.New(apperr.CodeInvalidArgument, "usage: termclash system-proxy [status|on|off]")
	}
	arg := strings.ToLower(strings.TrimSpace(args[0]))
	if arg == "help" {
		return a.showHelpPath([]string{"system-proxy"})
	}
	var enabled bool
	switch arg {
	case "on", "enable", "enabled", "true":
		enabled = true
	case "off", "disable", "disabled", "false":
		enabled = false
	default:
		return apperr.New(apperr.CodeInvalidArgument, "usage: termclash system-proxy [status|on|off]")
	}
	var status model.SystemProxyStatus
	if err := a.client.CallTimeout(a.context(), rpc.MethodSystemProxySet, rpc.SetSystemProxyParams{Enabled: enabled}, &status); err != nil {
		return err
	}
	if a.opts.json {
		return a.emitJSON(status)
	}
	a.printSystemProxyStatus(status)
	return nil
}

func (a *cliApp) printSystemProxyStatus(status model.SystemProxyStatus) {
	fmt.Fprintf(a.out, "System proxy: %s\n", formatSystemProxyState(status))
	if status.Path != "" {
		fmt.Fprintf(a.out, "Path: %s\n", textutil.Sanitize(status.Path))
	}
	if status.Reason != "" {
		fmt.Fprintf(a.out, "Reason: %s\n", truncateCell(status.Reason, 180))
	}
}

func formatSystemProxyState(status model.SystemProxyStatus) string {
	switch {
	case status.Enabled && status.Applied:
		return "enabled (applied)"
	case status.Enabled:
		return "enabled (pending)"
	default:
		return "disabled"
	}
}

func formatProxyMode(mode model.ProxyMode) string {
	if !mode.Supported {
		if mode.Reason != "" {
			return "unsupported - " + truncateCell(mode.Reason, 120)
		}
		return "unsupported"
	}
	if len(mode.Modes) == 0 {
		return mode.Mode
	}
	return fmt.Sprintf("%s (available: %s)", mode.Mode, strings.Join(mode.Modes, ", "))
}

func connectionTarget(c model.Connection) string {
	host := connectionHost(c)
	if host == "-" {
		return host
	}
	if c.DestinationPort > 0 {
		return fmt.Sprintf("%s:%d", host, c.DestinationPort)
	}
	return host
}

func connectionHost(c model.Connection) string {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		host = strings.TrimSpace(c.DestinationIP)
	}
	if host == "" {
		host = "-"
	}
	return host
}

func connectionExit(c model.Connection) string {
	for _, chain := range c.Chains {
		if value := strings.TrimSpace(chain); value != "" {
			return value
		}
	}
	return "-"
}

func connectionChains(c model.Connection) string {
	var chains []string
	for _, chain := range c.Chains {
		if value := strings.TrimSpace(chain); value != "" {
			chains = append(chains, value)
		}
	}
	if len(chains) == 0 {
		return "-"
	}
	return strings.Join(chains, " > ")
}

func connectionNetwork(c model.Connection) string {
	network := strings.TrimSpace(c.Network)
	kind := strings.TrimSpace(c.Type)
	switch {
	case network != "" && kind != "" && kind != network:
		return network + "/" + kind
	case network != "":
		return network
	case kind != "":
		return kind
	default:
		return "-"
	}
}

func connectionRule(c model.Connection) string {
	rule := strings.TrimSpace(c.Rule)
	payload := strings.TrimSpace(c.RulePayload)
	switch {
	case rule != "" && payload != "":
		return rule + " " + payload
	case rule != "":
		return rule
	case payload != "":
		return payload
	default:
		return "-"
	}
}

type trafficEntry struct {
	Name  string
	Bytes int64
}

func aggregateConnectionTraffic(snapshot *model.ConnectionSnapshot, byTarget bool) []trafficEntry {
	if snapshot == nil {
		return nil
	}
	totals := make(map[string]int64)
	for _, connection := range snapshot.Connections {
		name := connectionExit(connection)
		if byTarget {
			name = connectionHost(connection)
		}
		if name == "" {
			name = "-"
		}
		totals[name] += connection.Upload + connection.Download
	}
	entries := make([]trafficEntry, 0, len(totals))
	for name, bytes := range totals {
		entries = append(entries, trafficEntry{Name: name, Bytes: bytes})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Bytes == entries[j].Bytes {
			return entries[i].Name < entries[j].Name
		}
		return entries[i].Bytes > entries[j].Bytes
	})
	return entries
}

func writeTrafficBreakdown(w io.Writer, title string, entries []trafficEntry) {
	fmt.Fprintln(w, title)
	if len(entries) == 0 {
		fmt.Fprintln(w, "  (none)")
		return
	}
	limit := len(entries)
	if limit > 10 {
		limit = 10
	}
	for _, entry := range entries[:limit] {
		fmt.Fprintf(w, "  %s  %s\n", textutil.Truncate(entry.Name, 48), humanBytes(entry.Bytes))
	}
	if len(entries) > limit {
		fmt.Fprintf(w, "  ... %d more (use --json for full data)\n", len(entries)-limit)
	}
}

func humanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	if n < 1024*1024*1024 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
	if n < 1024*1024*1024*1024 {
		return fmt.Sprintf("%.1f GiB", float64(n)/(1024*1024*1024))
	}
	return fmt.Sprintf("%.1f TiB", float64(n)/(1024*1024*1024*1024))
}

func (a *cliApp) inspect(kind string, args []string) error {
	p := rpc.InspectParams{Kind: kind}
	follow := false
	switch {
	case kind == "dns" && len(args) == 2 && args[0] == "query" && args[1] != "":
		p.Arg = args[1]
	case kind == "logs" && len(args) == 1 && args[0] == "--follow" && !a.opts.json:
		follow = true
	case kind == "rules" && len(args) == 1 && args[0] == "list":
	case kind == "history" && len(args) == 1:
		p.Arg = args[0]
	case len(args) == 0 && kind != "dns":
	default:
		return apperr.New(apperr.CodeInvalidArgument, "invalid arguments; use help for this command")
	}
	var prev []string
	for {
		var rows []string
		if err := a.client.CallTimeout(a.context(), rpc.MethodInspect, p, &rows); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(rows)
		}
		n := min(len(prev), len(rows))
		for n > 0 && !slices.Equal(prev[len(prev)-n:], rows[:n]) {
			n--
		}
		for _, line := range rows[n:] {
			fmt.Fprintln(a.out, textutil.Sanitize(line))
		}
		if !follow {
			return nil
		}
		prev = rows
		time.Sleep(time.Second)
	}
}

func (a *cliApp) cmdTUN(args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "status" {
		var st model.Status
		if err := a.client.CallTimeout(a.context(), rpc.MethodStatusGet, nil, &st); err != nil {
			return err
		}
		var active model.ActiveInfo
		if st.Active != nil {
			active = *st.Active
		}
		if a.opts.json {
			return a.emitJSON(map[string]any{"managed_tun": active.ManagedTUN, "routed": active.Routed, "trial_until": active.TrialUntil})
		}
		fmt.Fprintf(a.out, "Managed TUN: %t  auto-route: %t\n", active.ManagedTUN, active.Routed)
		if active.TrialUntil != 0 {
			fmt.Fprintln(a.out, "Confirm by", time.Unix(active.TrialUntil, 0))
		}
		return nil
	}
	p := rpc.TUNParams{Action: args[0]}
	if len(args) == 3 && args[1] == "--route" && args[2] != "" && (p.Action == "check" || p.Action == "on") {
		p.Exclude = args[2]
		if fields := strings.Fields(os.Getenv("SSH_CONNECTION")); len(fields) > 0 && fields[0] != p.Exclude {
			return apperr.New(apperr.CodeInvalidArgument, "management IP must match your SSH peer")
		}
	} else if len(args) != 1 {
		return apperr.New(apperr.CodeInvalidArgument, "usage: tun check|on [--route <management-ip>]")
	}
	switch p.Action {
	case "check", "on", "off", "confirm":
	default:
		return apperr.New(apperr.CodeInvalidArgument, "unknown tun command")
	}
	var res model.OperationResult
	if err := a.client.CallTimeout(a.context(), rpc.MethodTUN, p, &res); err != nil {
		return err
	}
	if a.opts.json {
		return a.emitJSON(res)
	}
	fmt.Fprintln(a.out, res.Message)
	return nil
}
