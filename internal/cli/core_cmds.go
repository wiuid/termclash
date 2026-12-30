package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
)

func (a *cliApp) cmdCore(args []string) error {
	if len(args) == 0 {
		return a.showHelpPath([]string{"core"})
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		if len(rest) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "core list takes no arguments")
		}
		var infos []model.CoreInfo
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreList, nil, &infos); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(infos)
		}
		rows := make([][]string, 0, len(infos))
		for _, info := range infos {
			installed := "no"
			if info.Installed {
				installed = "yes"
			}
			versions := "-"
			if len(info.Versions) > 0 {
				versions = strings.Join(info.Versions, ", ")
			}
			active := info.ActiveVersion
			if active == "" {
				active = "-"
			}
			rows = append(rows, []string{string(info.Core), installed, versions, active})
		}
		fmt.Fprint(a.out, renderTable([]string{"CORE", "INSTALLED", "VERSIONS", "ACTIVE"}, rows))
		return nil

	case "install":
		fs := flag.NewFlagSet("core install", flag.ContinueOnError)
		versionArg := fs.String("version", "latest", "release version: latest or a tag such as v1.2.3")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash core install <mihomo|sing-box> [--version latest|vX.Y.Z]")
		}
		coreType, err := parseCore(coreTypeArg(pos[0]))
		if err != nil {
			return err
		}
		var result model.InstallResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreInstall, rpc.InstallParams{Core: string(coreType), Version: *versionArg}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		if result.AlreadyInstalled {
			fmt.Fprintf(a.out, "%s %s is already installed and verified.\n", result.Core, result.Version)
		} else {
			fmt.Fprintf(a.out, "Installed %s %s\n", result.Core, result.Version)
		}
		fmt.Fprintf(a.out, "Binary: %s\nSHA-256: %s\nVerified: official archive digest and version output\n", result.BinaryPath, result.SHA256)
		return nil

	case "start":
		fs := flag.NewFlagSet("core start", flag.ContinueOnError)
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) > 1 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash core start [<profile-id|name>]")
		}
		ref := ""
		if len(pos) == 1 {
			ref = strings.TrimSpace(pos[0])
			if ref == "" {
				return apperr.New(apperr.CodeInvalidArgument, "profile id or name must not be empty")
			}
		} else {
			ref, err = a.resolveStartRef()
			if err != nil {
				return err
			}
		}
		var info model.ActiveInfo
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreStart, rpc.RefParams{Ref: ref}, &info); err != nil {
			return err
		}
		a.printActive("Started", info)
		return nil

	case "stop":
		if len(rest) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "core stop takes no arguments")
		}
		var result rpc.StopResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreStop, nil, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintln(a.out, result.Message)
		return nil

	case "reload":
		if len(rest) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "core reload takes no arguments")
		}
		var info model.ActiveInfo
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreReload, nil, &info); err != nil {
			return err
		}
		a.printActive("Reloaded", info)
		return nil
	case "restart":
		if len(rest) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "core restart takes no arguments")
		}
		var info model.ActiveInfo
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreRestart, nil, &info); err != nil {
			return err
		}
		a.printActive("Restarted", info)
		return nil

	case "switch":
		fs := flag.NewFlagSet("core switch", flag.ContinueOnError)
		profileRef := fs.String("profile", "", "profile id or name; defaults to the most recently updated profile for the target core")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash core switch <mihomo|sing-box> [--profile <id|name>]")
		}
		coreType, err := parseCore(coreTypeArg(pos[0]))
		if err != nil {
			return err
		}
		var info model.ActiveInfo
		if err := a.client.CallTimeout(a.context(), rpc.MethodCoreSwitch, rpc.SwitchParams{Core: string(coreType), ProfileRef: *profileRef}, &info); err != nil {
			return err
		}
		a.printActive("Switched", info)
		return nil

	case "help":
		return a.showHelpPath(append([]string{"core"}, rest...))
	default:
		return apperr.New(apperr.CodeInvalidArgument, "unknown core subcommand %q", sub)
	}
}

// resolveStartRef mirrors the TUI power control: prefer the last-used profile
// when it still exists, then the only profile. Multiple choices without a
// remembered preference require an explicit argument instead of guessing.
func (a *cliApp) resolveStartRef() (string, error) {
	var st model.Status
	if err := a.client.CallTimeout(a.context(), rpc.MethodStatusGet, nil, &st); err != nil {
		return "", err
	}
	var profiles []model.Profile
	if err := a.client.CallTimeout(a.context(), rpc.MethodProfileList, nil, &profiles); err != nil {
		return "", err
	}
	lastID := strings.TrimSpace(st.LastProfileID)
	if lastID == "" && st.Active != nil {
		lastID = strings.TrimSpace(st.Active.ProfileID)
	}
	if lastID != "" {
		for _, p := range profiles {
			if p.ID == lastID {
				return p.ID, nil
			}
		}
	}
	switch len(profiles) {
	case 0:
		return "", apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "there is no profile to start"),
			"Add one first: termclash profile add-url --name NAME --url URL --core CORE")
	case 1:
		return profiles[0].ID, nil
	default:
		return "", apperr.Hint(apperr.New(apperr.CodeInvalidArgument, "multiple profiles are available; specify one to start"),
			"Run 'termclash profile list', then 'termclash core start <id|name>'.")
	}
}

func coreTypeArg(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func parseCore(s string) (model.CoreType, error) {
	c, err := model.ParseCore(s)
	if err != nil {
		return "", apperr.New(apperr.CodeInvalidArgument, "%s", err.Error())
	}
	return c, nil
}

func (a *cliApp) printActive(verb string, info model.ActiveInfo) {
	if a.opts.json {
		_ = a.emitJSON(info)
		return
	}
	profile := info.ProfileName
	if profile == "" {
		profile = info.ProfileID
	}
	fmt.Fprintf(a.out, "%s %s %s — profile %q (%s), pid %d\n", verb, info.Core, info.Version, profile, info.ProfileID, info.PID)
	fmt.Fprintf(a.out, "Loopback API: %s (authenticated, managed by termclashd)\n", info.APIAddr)
}
