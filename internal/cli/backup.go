package cli

import (
	"fmt"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/archive"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/tui"
)

func (a *cliApp) cmdBackup(args []string) error {
	var err error
	switch {
	case len(args) == 2 && args[0] == "create":
		err = archive.Create(paths.New("", a.opts.socket), tui.PreferencePath(), args[1])
	case len(args) == 2 && args[0] == "verify":
		err = archive.Restore(args[1], "")
	case len(args) == 3 && args[0] == "restore" && args[2] != "":
		err = archive.Restore(args[1], args[2])
	default:
		return apperr.New(apperr.CodeInvalidArgument, "usage: backup create|verify <file> or backup restore <file> <new-directory>")
	}
	if err != nil {
		return apperr.Wrap(apperr.CodeFailedPrecondition, err, "offline backup %s failed: %s", args[0], err)
	}
	res := model.OperationResult{Message: "Backup " + args[0] + " successful", Changed: args[0] != "verify"}
	if a.opts.json {
		return a.emitJSON(res)
	}
	fmt.Fprintln(a.out, res.Message)
	return nil
}
