// Package cli implements the scriptable termclash client. It never initialises
// the TUI for management commands and supports --json plus documented exit codes.
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/textutil"
	"github.com/termclash/termclash/internal/version"
)

type globalOpts struct {
	socket string
	json   bool
	lang   string
}

type cliApp struct {
	opts   globalOpts
	client *rpc.Client
	out    io.Writer
	errOut io.Writer
}

// Run executes the CLI and returns the process exit code. It is separated from
// main so script-facing behaviour can be unit tested.
func Run(args []string, stdout, stderr io.Writer) int {
	opts, rest, err := extractGlobals(args)
	app := &cliApp{opts: opts, client: rpc.NewClient(opts.socket), out: stdout, errOut: stderr}
	if err != nil {
		return app.fail(err)
	}
	if len(rest) == 0 {
		if opts.json {
			return app.fail(apperr.New(apperr.CodeInvalidArgument, "a command is required with --json"))
		}
		if interactiveTTY() {
			return app.runTUI()
		}
		app.printGlobalHelp()
		return 0
	}
	if rest[0] == "help" {
		if cmdErr := app.cmdHelp(rest[1:]); cmdErr != nil {
			return app.fail(cmdErr)
		}
		return 0
	}
	if hasHelpFlag(rest) {
		if cmdErr := app.showHelpPath(rest); cmdErr != nil {
			return app.fail(cmdErr)
		}
		return 0
	}
	cmd, cmdArgs := rest[0], rest[1:]
	var cmdErr error
	switch cmd {
	case "version", "--version":
		cmdErr = app.cmdVersion(cmdArgs)
	case "status":
		cmdErr = app.cmdStatus(cmdArgs)
	case "doctor":
		cmdErr = app.cmdDoctor(cmdArgs)
	case "dns", "logs", "rules":
		cmdErr = app.inspect(cmd, cmdArgs)
	case "backup":
		cmdErr = app.cmdBackup(cmdArgs)
	case "tun":
		cmdErr = app.cmdTUN(cmdArgs)
	case "dashboard":
		cmdErr = app.cmdDashboard(cmdArgs)
	case "core", "cores":
		cmdErr = app.cmdCore(cmdArgs)
	case "profile", "profiles":
		cmdErr = app.cmdProfile(cmdArgs)
	case "proxy", "proxies":
		cmdErr = app.cmdProxy(cmdArgs)
	case "requests", "connections":
		cmdErr = app.cmdRequests(cmdArgs)
	case "traffic":
		cmdErr = app.cmdTraffic(cmdArgs)
	case "system-proxy", "sysproxy":
		cmdErr = app.cmdSystemProxy(cmdArgs)
	case "env":
		cmdErr = app.cmdEnv(cmdArgs)
	case "tui":
		return app.cmdTUI(cmdArgs)
	default:
		cmdErr = apperr.New(apperr.CodeInvalidArgument, "unknown command %q; run 'termclash help'", cmd)
	}
	if cmdErr != nil {
		return app.fail(cmdErr)
	}
	return 0
}

func extractGlobals(args []string) (globalOpts, []string, error) {
	opts := globalOpts{socket: paths.DefaultSocketFromEnv()}
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			opts.json = true
		case a == "--socket":
			if i+1 >= len(args) {
				return opts, nil, apperr.New(apperr.CodeInvalidArgument, "--socket requires a path")
			}
			i++
			opts.socket = args[i]
		case strings.HasPrefix(a, "--socket="):
			opts.socket = strings.TrimPrefix(a, "--socket=")
		case a == "--lang":
			if i+1 >= len(args) {
				return opts, nil, apperr.New(apperr.CodeInvalidArgument, "--lang requires zh or en")
			}
			i++
			opts.lang = args[i]
		case strings.HasPrefix(a, "--lang="):
			opts.lang = strings.TrimPrefix(a, "--lang=")
		default:
			rest = append(rest, a)
		}
	}
	if strings.TrimSpace(opts.socket) == "" {
		return opts, nil, apperr.New(apperr.CodeInvalidArgument, "--socket must not be empty")
	}
	if opts.lang != "" {
		switch strings.ToLower(opts.lang) {
		case "zh", "zh-cn", "zh_cn", "chinese", "中文":
			opts.lang = "zh"
		case "en", "en-us", "en_us", "english":
			opts.lang = "en"
		default:
			return opts, nil, apperr.New(apperr.CodeInvalidArgument, "--lang must be zh or en")
		}
	}
	return opts, rest, nil
}

func (a *cliApp) fail(err error) int {
	ae := apperr.From(err)
	if a.opts.json {
		_ = writeJSON(a.errOut, ae)
	} else {
		fmt.Fprintf(a.errOut, "Error: %s\n", textutil.Sanitize(ae.Message))
		if ae.Hint != "" {
			fmt.Fprintf(a.errOut, "Hint: %s\n", textutil.Sanitize(ae.Hint))
		}
	}
	return apperr.ExitCode(ae)
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func (a *cliApp) emitJSON(v any) error {
	// A subscription may carry credentials in its path as well as its query.
	switch x := v.(type) {
	case model.Profile:
		x.SourceURL = ""
		v = x
	case []model.Profile:
		profiles := make([]model.Profile, len(x))
		copy(profiles, x)
		for i := range profiles {
			profiles[i].SourceURL = ""
		}
		v = profiles
	}
	if err := writeJSON(a.out, v); err != nil {
		return apperr.Wrap(apperr.CodeInternal, err, "write JSON output")
	}
	return nil
}

func interactiveTTY() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

func (a *cliApp) context() context.Context { return context.Background() }

// parseInterspersed lets flags appear before or after positional arguments,
// unlike flag.FlagSet.Parse. Only long flags are used by TermClash commands.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var flagArgs, positionals []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			trimmed := strings.TrimLeft(a, "-")
			name := trimmed
			if idx := strings.IndexByte(trimmed, '='); idx >= 0 {
				name = trimmed[:idx]
			}
			f := fs.Lookup(name)
			if f == nil {
				return nil, apperr.New(apperr.CodeInvalidArgument, "unknown flag %s", a)
			}
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") {
				isBool := false
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
					isBool = bf.IsBoolFlag()
				}
				if !isBool {
					if i+1 >= len(args) {
						return nil, apperr.New(apperr.CodeInvalidArgument, "flag %s requires a value", a)
					}
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		positionals = append(positionals, a)
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, apperr.Wrap(apperr.CodeInvalidArgument, err, "invalid flags")
	}
	return positionals, nil
}

func (a *cliApp) cmdVersion(args []string) error {
	if len(args) > 0 {
		return apperr.New(apperr.CodeInvalidArgument, "version takes no arguments")
	}
	if a.opts.json {
		return a.emitJSON(map[string]string{"version": version.Version, "commit": version.Commit, "build_date": version.BuildDate})
	}
	fmt.Fprintf(a.out, "termclash %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildDate)
	return nil
}

func renderTable(headers []string, rows [][]string) string {
	cols := len(headers)
	widths := make([]int, cols)
	for i, h := range headers {
		widths[i] = textutil.Width(h)
	}
	for _, row := range rows {
		for i := 0; i < cols && i < len(row); i++ {
			if w := textutil.Width(row[i]); w > widths[i] {
				widths[i] = w
			}
		}
	}
	var b strings.Builder
	writeRow := func(row []string) {
		for i := 0; i < cols; i++ {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			b.WriteString(textutil.PadRight(cell, widths[i]))
			if i < cols-1 {
				b.WriteString("  ")
			}
		}
		b.WriteString("\n")
	}
	writeRow(headers)
	for i := range headers {
		b.WriteString(strings.Repeat("-", widths[i]))
		if i < cols-1 {
			b.WriteString("  ")
		}
	}
	b.WriteString("\n")
	for _, row := range rows {
		writeRow(row)
	}
	return strings.TrimRight(b.String(), " \n") + "\n"
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func formatTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "never"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func truncateCell(s string, max int) string {
	return textutil.Truncate(strings.Join(strings.Fields(s), " "), max)
}
