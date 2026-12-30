package cli

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/safety"
	"github.com/termclash/termclash/internal/textutil"
)

// proxyNodeRow is the flat JSON/human row for 'proxy nodes'.
type proxyNodeRow struct {
	Group   string `json:"group"`
	Node    string `json:"node"`
	Type    string `json:"type"`
	Latency int    `json:"latency_ms"`
	Alive   bool   `json:"alive"`
	Status  string `json:"status"`
	Current bool   `json:"current"`
}

func (a *cliApp) cmdProxy(args []string) error {
	if len(args) == 0 {
		return a.showHelpPath([]string{"proxy"})
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "groups":
		if len(rest) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "proxy groups takes no arguments")
		}
		var snapshot model.ProxySnapshot
		if err := a.client.CallTimeout(a.context(), rpc.MethodProxyGroups, nil, &snapshot); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(snapshot)
		}
		if len(snapshot.Groups) == 0 {
			fmt.Fprintln(a.out, "The active core reports no proxy groups.")
			return nil
		}
		rows := make([][]string, 0, len(snapshot.Groups))
		for _, g := range snapshot.Groups {
			selectable := "no"
			if g.Selectable {
				selectable = "yes"
			}
			nodeCount, groupCount := model.CountProxyNodes(g.Nodes)
			rows = append(rows, []string{
				truncateCell(g.Name, 24),
				g.Type,
				truncateCell(g.Now, 24),
				fmt.Sprintf("%d", nodeCount),
				fmt.Sprintf("%d", groupCount),
				selectable,
			})
		}
		fmt.Fprint(a.out, renderTable([]string{"GROUP", "TYPE", "NOW", "NODES", "GROUPS", "SELECTABLE"}, rows))
		fmt.Fprintln(a.out, "Only groups marked SELECTABLE accept 'proxy select'; automatic URL-test groups stay automatic.")
		return nil

	case "nodes":
		fs := flag.NewFlagSet("proxy nodes", flag.ContinueOnError)
		groupFilter := fs.String("group", "", "only show nodes in this group")
		allGroups := fs.Bool("all", false, "show nodes from every group")
		full := fs.Bool("full", false, "show full names and current-node markers in human output")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash proxy nodes [--group NAME] [--all] [--full]")
		}
		if *groupFilter != "" && *allGroups {
			return apperr.New(apperr.CodeInvalidArgument, "--group and --all cannot be used together")
		}
		var snapshot model.ProxySnapshot
		if err := a.client.CallTimeout(a.context(), rpc.MethodProxyGroups, nil, &snapshot); err != nil {
			return err
		}
		groups, foundGroup := selectProxyOutputGroups(snapshot.Groups, *groupFilter, *allGroups)
		if *groupFilter != "" && !foundGroup {
			return apperr.New(apperr.CodeNotFound, "proxy group %q was not reported by the active core", *groupFilter)
		}
		rows := make([]proxyNodeRow, 0)
		for _, g := range groups {
			for _, n := range g.Nodes {
				status := string(n.EffectiveStatus())
				if model.IsProxyGroupType(n.Type) {
					status = "group"
				}
				rows = append(rows, proxyNodeRow{
					Group: g.Name, Node: n.Name, Type: n.Type, Latency: n.Latency,
					Alive: n.Alive, Status: status, Current: n.Name == g.Now,
				})
			}
		}
		if a.opts.json {
			return a.emitJSON(rows)
		}
		if len(rows) == 0 {
			fmt.Fprintln(a.out, "No proxy nodes in the selected groups.")
			return nil
		}
		table := make([][]string, 0, len(rows))
		for _, r := range rows {
			latency := "-"
			if r.Latency >= 0 {
				latency = fmt.Sprintf("%d ms", r.Latency)
			}
			if *full {
				table = append(table, []string{
					textutil.Sanitize(r.Group), textutil.Sanitize(r.Node), r.Type, latency,
					proxyNodeStateLabel(r.Status, true), yesNo(r.Current),
				})
				continue
			}
			table = append(table, []string{
				truncateCell(r.Group, 20), truncateCell(r.Node, 32), r.Type, latency,
				proxyNodeStateLabel(r.Status, false),
			})
		}
		if *full {
			fmt.Fprint(a.out, renderTable([]string{"GROUP", "NODE", "TYPE", "LATENCY", "STATE", "CURRENT"}, table))
			return nil
		}
		fmt.Fprint(a.out, renderTable([]string{"GROUP", "NODE", "TYPE", "LATENCY", "STATE"}, table))
		return nil

	case "select":
		if len(rest) != 2 || strings.TrimSpace(rest[0]) == "" || strings.TrimSpace(rest[1]) == "" {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash proxy select <group> <node>")
		}
		var result rpc.SelectResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodProxySelect, rpc.ProxySelectParams{Group: rest[0], Node: rest[1]}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Selected %q in proxy group %q.\n", result.Node, result.Group)
		return nil

	case "test":
		fs := flag.NewFlagSet("proxy test", flag.ContinueOnError)
		testURL := fs.String("url", "", "latency test URL (default "+model.DefaultProxyTestURL+")")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 2 || strings.TrimSpace(pos[0]) == "" || strings.TrimSpace(pos[1]) == "" {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash proxy test <group> <node> [--url URL]")
		}
		var result rpc.TestResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodProxyTest, rpc.ProxyTestParams{Group: pos[0], Node: pos[1], URL: *testURL}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "%s / %s: %d ms via %s\n", textutil.Sanitize(result.Group), textutil.Sanitize(result.Node), result.LatencyMS, textutil.Sanitize(result.URL))
		return nil

	case "test-all":
		fs := flag.NewFlagSet("proxy test-all", flag.ContinueOnError)
		testURL := fs.String("url", "", "latency test URL (default "+model.DefaultProxyTestURL+")")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash proxy test-all [--url URL]")
		}
		rows, err := a.testAllProxyNodes(*testURL)
		if err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(rows)
		}
		table := make([][]string, 0, len(rows))
		succeeded := 0
		for _, row := range rows {
			latency := "-"
			if row.LatencyMS >= 0 {
				latency = fmt.Sprintf("%d ms", row.LatencyMS)
			}
			if row.Alive {
				succeeded++
			}
			table = append(table, []string{
				truncateCell(row.Group, 20), truncateCell(row.Node, 32), row.Type, latency,
				proxyNodeStateLabel(row.Status, false), truncateCell(row.Error, 60),
			})
		}
		fmt.Fprint(a.out, renderTable([]string{"GROUP", "NODE", "TYPE", "LATENCY", "STATE", "ERROR"}, table))
		fmt.Fprintf(a.out, "Tested %d nodes: %d succeeded, %d failed (sorted by latency).\n", len(rows), succeeded, len(rows)-succeeded)
		return nil

	case "mode":
		if len(rest) > 1 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash proxy mode [rule|global|direct]")
		}
		if len(rest) == 0 {
			var snapshot model.DashboardSnapshot
			if err := a.client.CallTimeout(a.context(), rpc.MethodDashboardSnapshot, nil, &snapshot); err != nil {
				return err
			}
			if a.opts.json {
				return a.emitJSON(snapshot.Mode)
			}
			if snapshot.Mode.Supported {
				fmt.Fprintf(a.out, "Proxy mode: %s (available: %s)\n", textutil.Sanitize(snapshot.Mode.Mode), strings.Join(snapshot.Mode.Modes, ", "))
			} else {
				fmt.Fprintf(a.out, "Proxy mode: unsupported")
				if snapshot.Mode.Reason != "" {
					fmt.Fprintf(a.out, " - %s", textutil.Sanitize(snapshot.Mode.Reason))
				}
				fmt.Fprintln(a.out)
			}
			return nil
		}
		mode := strings.ToLower(strings.TrimSpace(rest[0]))
		if !model.ValidProxyMode(mode) {
			return apperr.New(apperr.CodeInvalidArgument, "proxy mode must be one of rule, global or direct")
		}
		var result model.OperationResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodProxyModeSet, rpc.ModeParams{Mode: mode}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Proxy mode switched to %s.\n", mode)
		return nil

	case "help":
		return a.showHelpPath(append([]string{"proxy"}, rest...))
	default:
		return apperr.New(apperr.CodeInvalidArgument, "unknown proxy subcommand %q", sub)
	}
}

func proxyNodeStateLabel(status string, full bool) string {
	if full {
		if status == "" {
			return "unknown"
		}
		return status
	}
	switch status {
	case "alive":
		return "yes"
	case "failed":
		return "no"
	case "group":
		return "group"
	default:
		return "-"
	}
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

type proxyTestTarget struct {
	Group string
	Node  string
	Type  string
}

type proxyTestAllRow struct {
	Group     string `json:"group"`
	Node      string `json:"node"`
	Type      string `json:"type,omitempty"`
	LatencyMS int    `json:"latency_ms"`
	Alive     bool   `json:"alive"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
}

// collectProxyTestTargets mirrors the TUI's full-test selection: every unique
// concrete node across all groups, skipping nested strategy-group entries.
// If a snapshot contains only nested groups, those entries are used as a
// fallback so a full test never becomes a silent no-op.
func collectProxyTestTargets(groups []model.ProxyGroup) []proxyTestTarget {
	anchor := ""
	for _, g := range groups {
		if name := strings.TrimSpace(g.Name); name != "" {
			anchor = name
			break
		}
	}
	seen := make(map[string]bool)
	targets := make([]proxyTestTarget, 0)
	for _, g := range groups {
		groupName := strings.TrimSpace(g.Name)
		if groupName == "" {
			groupName = anchor
		}
		for _, n := range g.Nodes {
			if n.Name == "" || seen[n.Name] || model.IsProxyGroupType(n.Type) {
				continue
			}
			seen[n.Name] = true
			targets = append(targets, proxyTestTarget{Group: groupName, Node: n.Name, Type: n.Type})
		}
	}
	if len(targets) > 0 {
		return targets
	}
	for _, g := range groups {
		groupName := strings.TrimSpace(g.Name)
		if groupName == "" {
			groupName = anchor
		}
		for _, n := range g.Nodes {
			if n.Name == "" || seen[n.Name] {
				continue
			}
			seen[n.Name] = true
			targets = append(targets, proxyTestTarget{Group: groupName, Node: n.Name, Type: n.Type})
		}
	}
	return targets
}

func proxyTestAllTimeout(nodeCount int) time.Duration {
	timeout := time.Duration((nodeCount+7)/8)*6*time.Second + 20*time.Second
	if timeout < 30*time.Second {
		timeout = 30 * time.Second
	}
	if timeout > 6*time.Minute {
		timeout = 6 * time.Minute
	}
	return timeout
}

func (a *cliApp) testAllProxyNodes(testURL string) ([]proxyTestAllRow, error) {
	var snapshot model.ProxySnapshot
	if err := a.client.CallTimeout(a.context(), rpc.MethodProxyGroups, nil, &snapshot); err != nil {
		return nil, err
	}
	targets := collectProxyTestTargets(snapshot.Groups)
	if len(targets) == 0 {
		return nil, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active core reports no proxy nodes to test"),
			"Start a profile with proxy nodes first, or check the subscription configuration.")
	}
	rows := make([]proxyTestAllRow, len(targets))
	ctx, cancel := context.WithTimeout(a.context(), proxyTestAllTimeout(len(targets)))
	defer cancel()
	const workers = 8
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, target := range targets {
		rows[i] = proxyTestAllRow{
			Group: target.Group, Node: target.Node, Type: target.Type,
			LatencyMS: -1, Status: string(model.ProxyNodeFailed),
		}
		wg.Add(1)
		go func(index int, target proxyTestTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				rows[index].Error = safety.SafeErr(ctx.Err())
				return
			}
			var result rpc.TestResult
			err := a.client.Call(ctx, rpc.MethodProxyTest, rpc.ProxyTestParams{
				Group: target.Group, Node: target.Node, URL: testURL,
			}, &result)
			if err != nil {
				rows[index].Error = safety.SafeErr(err)
				return
			}
			if result.LatencyMS <= 0 {
				rows[index].Error = "test returned no valid latency"
				return
			}
			rows[index].LatencyMS = result.LatencyMS
			rows[index].Alive = true
			rows[index].Status = string(model.ProxyNodeAlive)
		}(i, target)
	}
	wg.Wait()
	sort.SliceStable(rows, func(i, j int) bool {
		measuredI := rows[i].Status == string(model.ProxyNodeAlive)
		measuredJ := rows[j].Status == string(model.ProxyNodeAlive)
		if measuredI != measuredJ {
			return measuredI
		}
		if measuredI && rows[i].LatencyMS != rows[j].LatencyMS {
			return rows[i].LatencyMS < rows[j].LatencyMS
		}
		return false
	})
	return rows, nil
}

// selectProxyOutputGroups limits `proxy nodes` to one group by default so the
// node list is not duplicated across every strategy group. Use --group to
// select a specific group or --all to retain the flat all-groups view.
func selectProxyOutputGroups(groups []model.ProxyGroup, groupFilter string, allGroups bool) ([]model.ProxyGroup, bool) {
	if groupFilter != "" {
		for _, g := range groups {
			if g.Name == groupFilter {
				return []model.ProxyGroup{g}, true
			}
		}
		return nil, false
	}
	if allGroups || len(groups) == 0 {
		return groups, true
	}
	return groups[:1], true
}
