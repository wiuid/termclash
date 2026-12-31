package cli

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/profile"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/safety"
)

func (a *cliApp) cmdProfile(args []string) error {
	if len(args) == 0 {
		return a.showHelpPath([]string{"profile"})
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		if len(rest) != 0 {
			return apperr.New(apperr.CodeInvalidArgument, "profile list takes no arguments")
		}
		var profiles []model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileList, nil, &profiles); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(profiles)
		}
		if len(profiles) == 0 {
			fmt.Fprintln(a.out, "No profiles yet. Add one with 'termclash profile add-url' or 'termclash profile import'.")
			return nil
		}
		rows := make([][]string, 0, len(profiles))
		for _, p := range profiles {
			source := "file"
			if p.SourceType == model.SourceURL {
				source = "url " + safety.SubscriptionHost(p.SourceURL)
			}
			auto := "off"
			if p.AutoUpdate {
				auto = fmt.Sprintf("every %dm", p.UpdateIntervalMinutes)
			}
			rows = append(rows, []string{
				p.ID,
				truncateCell(p.Name, 22),
				string(p.CoreType),
				truncateCell(source, 40),
				formatTime(p.UpdatedAt),
				p.LastUpdateStatus,
				auto,
			})
		}
		fmt.Fprint(a.out, renderTable([]string{"ID", "NAME", "CORE", "SOURCE", "UPDATED", "STATUS", "AUTO"}, rows))
		for _, p := range profiles {
			if p.LastUpdateStatus == profile.StatusFailed && p.LastUpdateError != "" {
				fmt.Fprintf(a.out, "Last update error [%s]: %s\n", p.ID, truncateCell(p.LastUpdateError, 180))
			}
		}
		return nil

	case "add-url":
		fs := flag.NewFlagSet("profile add-url", flag.ContinueOnError)
		name := fs.String("name", "", "profile display name")
		rawURL := fs.String("url", "", "subscription URL (http or https)")
		coreArg := fs.String("core", "", "target core: mihomo or sing-box")
		autoUpdate := fs.Bool("auto-update", false, "enable scheduled updates")
		interval := fs.Int("interval", 0, "update interval in minutes (15–10080; default 1440)")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 0 || strings.TrimSpace(*name) == "" || strings.TrimSpace(*rawURL) == "" || strings.TrimSpace(*coreArg) == "" {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash profile add-url --name NAME --url URL --core CORE [--auto-update] [--interval MINUTES]")
		}
		c, err := parseCore(*coreArg)
		if err != nil {
			return err
		}
		var result model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileAddURL, rpc.AddURLParams{
			Name: *name, URL: *rawURL, Core: string(c), AutoUpdate: *autoUpdate, IntervalMinutes: *interval,
		}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Added profile %s %q for %s (source: %s)\n", result.ID, result.Name, result.CoreType, safety.SubscriptionHost(result.SourceURL))
		if result.AutoUpdate {
			fmt.Fprintf(a.out, "Automatic updates: every %d minutes; next at %s\n", result.UpdateIntervalMinutes, formatTimePtr(result.NextUpdateAt))
		}
		return nil

	case "import":
		fs := flag.NewFlagSet("profile import", flag.ContinueOnError)
		name := fs.String("name", "", "profile display name")
		file := fs.String("file", "", "local YAML (mihomo) or JSON (sing-box) configuration")
		coreArg := fs.String("core", "", "target core: mihomo or sing-box")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 0 || strings.TrimSpace(*name) == "" || strings.TrimSpace(*file) == "" || strings.TrimSpace(*coreArg) == "" {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash profile import --name NAME --file PATH --core CORE")
		}
		c, err := parseCore(*coreArg)
		if err != nil {
			return err
		}
		info, err := os.Stat(*file)
		if err != nil {
			return apperr.New(apperr.CodeInvalidArgument, "cannot read %s: %s", *file, safety.SafeErr(err))
		}
		if info.IsDir() {
			return apperr.New(apperr.CodeInvalidArgument, "%s is a directory, not a configuration file", *file)
		}
		if info.Size() > profile.MaxConfigBytes {
			return apperr.New(apperr.CodeInvalidArgument, "configuration exceeds the %d MiB limit", profile.MaxConfigBytes>>20)
		}
		content, err := os.ReadFile(*file)
		if err != nil {
			return apperr.New(apperr.CodeInvalidArgument, "cannot read %s: %s", *file, safety.SafeErr(err))
		}
		var result model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileImport, rpc.ImportParams{
			Name: *name, Filename: filepath.Base(*file), Core: string(c), Content: content,
		}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Imported profile %s %q for %s (validated with the installed core)\n", result.ID, result.Name, result.CoreType)
		return nil

	case "override":
		if len(rest) != 2 {
			return apperr.New(apperr.CodeInvalidArgument, "profile override <id|name> <file|--clear>")
		}
		var data []byte
		if rest[1] != "--clear" {
			b, err := os.ReadFile(rest[1])
			if err != nil {
				return err
			}
			if len(b) == 0 || len(b) > profile.MaxConfigBytes {
				return apperr.New(apperr.CodeInvalidArgument, "empty or oversized override")
			}
			data = b
		}
		var res model.OperationResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileOverride, rpc.ReplaceParams{ID: rest[0], Content: data}, &res); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(res)
		}
		fmt.Fprintln(a.out, res.Message)
		return nil
	case "update":
		fs := flag.NewFlagSet("profile update", flag.ContinueOnError)
		apply := fs.Bool("apply", false, "apply saved changes to the active profile")
		args, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		ref, err := oneRef(args, "profile update <id|name> [--apply]")
		if err != nil {
			return err
		}
		var result model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileUpdate, rpc.IDParams{ID: ref}, &result); err != nil {
			return err
		}
		if *apply {
			var info model.ActiveInfo
			if err := a.client.CallTimeout(a.context(), rpc.MethodCoreReload, rpc.IDParams{ID: result.ID}, &info); err != nil {
				return err
			}
		}
		if a.opts.json {

			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Saved profile %s %q. Applied: %t.\n", result.ID, result.Name, *apply)
		return nil

	case "validate":
		ref, err := oneRef(rest, "profile validate <id|name>")
		if err != nil {
			return err
		}
		var result model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileValidate, rpc.IDParams{ID: ref}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Configuration is valid: profile %s %q (%s)\n", result.ID, result.Name, result.CoreType)
		return nil

	case "delete":
		ref, err := oneRef(rest, "profile delete <id|name>")
		if err != nil {
			return err
		}
		var result model.OperationResult
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileDelete, rpc.IDParams{ID: ref}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintln(a.out, result.Message)
		return nil

	case "backups":
		ref, err := oneRef(rest, "profile backups <id|name>")
		if err != nil {
			return err
		}
		var backups []model.Backup
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileBackups, rpc.IDParams{ID: ref}, &backups); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(backups)
		}
		if len(backups) == 0 {
			fmt.Fprintln(a.out, "No backups yet. Backups are created before every update, edit or restore.")
			return nil
		}
		rows := make([][]string, 0, len(backups))
		for _, b := range backups {
			rows = append(rows, []string{b.ID, formatTime(b.CreatedAt), fmt.Sprintf("%d B", b.Size)})
		}
		fmt.Fprint(a.out, renderTable([]string{"BACKUP ID", "CREATED", "SIZE"}, rows))
		return nil

	case "restore":
		if len(rest) != 2 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash profile restore <id|name> <backup-id>")
		}
		var result model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileRestore, rpc.RestoreParams{ID: rest[0], Backup: rest[1]}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		fmt.Fprintf(a.out, "Restored profile %s %q to backup %s; validated with %s and the replaced config was backed up.\n", result.ID, result.Name, rest[1], result.CoreType)
		return nil

	case "auto-update":
		fs := flag.NewFlagSet("profile auto-update", flag.ContinueOnError)
		interval := fs.Int("interval", 0, "update interval in minutes (15–10080)")
		pos, err := parseInterspersed(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 2 {
			return apperr.New(apperr.CodeInvalidArgument, "usage: termclash profile auto-update <id|name> <on|off> [--interval MINUTES]")
		}
		var enabled bool
		switch strings.ToLower(pos[1]) {
		case "on", "true", "enable", "enabled":
			enabled = true
		case "off", "false", "disable", "disabled":
			enabled = false
		default:
			return apperr.New(apperr.CodeInvalidArgument, "expected 'on' or 'off', got %q", pos[1])
		}
		var result model.Profile
		if err := a.client.CallTimeout(a.context(), rpc.MethodProfileSetAutoUpdate, rpc.SetAutoUpdateParams{
			ID: pos[0], Enabled: enabled, IntervalMinutes: *interval,
		}, &result); err != nil {
			return err
		}
		if a.opts.json {
			return a.emitJSON(result)
		}
		if enabled {
			fmt.Fprintf(a.out, "Automatic updates enabled for %s %q every %d minutes; next at %s.\n", result.ID, result.Name, result.UpdateIntervalMinutes, formatTimePtr(result.NextUpdateAt))
		} else {
			fmt.Fprintf(a.out, "Automatic updates disabled for %s %q.\n", result.ID, result.Name)
		}
		return nil

	case "edit":
		ref, err := oneRef(rest, "profile edit <id|name>")
		if err != nil {
			return err
		}
		return a.editProfile(ref)
	case "help":
		return a.showHelpPath(append([]string{"profile"}, rest...))
	default:
		return apperr.New(apperr.CodeInvalidArgument, "unknown profile subcommand %q", sub)
	}
}

func oneRef(rest []string, usage string) (string, error) {
	if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "usage: termclash %s", usage)
	}
	return rest[0], nil
}

func (a *cliApp) editProfile(ref string) error {
	var got rpc.ProfileGetResult
	if err := a.client.CallTimeout(a.context(), rpc.MethodProfileGet, rpc.IDParams{ID: ref}, &got); err != nil {
		return err
	}
	editor := strings.TrimSpace(os.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	if editor == "" {
		editor = "vi"
	}
	parts := strings.Fields(editor)
	if len(parts) == 0 {
		return apperr.New(apperr.CodeInvalidArgument, "EDITOR/VISUAL is empty")
	}
	tmpDir, err := os.MkdirTemp("", "termclash-edit-*")
	if err != nil {
		return err
	}
	_ = os.Chmod(tmpDir, 0o700)
	tmpFile := filepath.Join(tmpDir, "config."+got.Profile.CoreType.ConfigExtension())
	if err := os.WriteFile(tmpFile, got.Content, 0o600); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	args := append(append([]string{}, parts[1:]...), tmpFile)
	cmd := exec.Command(parts[0], args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return apperr.Wrap(apperr.CodeInternal, err, "editor %q failed", parts[0])
	}
	content, err := os.ReadFile(tmpFile)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	var result model.Profile
	replaceErr := a.client.CallTimeout(a.context(), rpc.MethodProfileReplace, rpc.ReplaceParams{ID: got.Profile.ID, Content: content}, &result)
	if replaceErr != nil {
		ae := apperr.From(replaceErr)
		hint := fmt.Sprintf("The edited copy was kept at %s (mode 0600) so no work is lost.", tmpFile)
		if ae.Hint != "" {
			hint = ae.Hint + " " + hint
		}
		ae.Hint = hint
		return ae
	}
	_ = os.RemoveAll(tmpDir)
	if a.opts.json {
		return a.emitJSON(result)
	}
	fmt.Fprintf(a.out, "Saved and validated profile %s %q (%s); the previous version is in backups.\n", result.ID, result.Name, result.CoreType)
	return nil
}
