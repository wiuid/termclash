package cli

import (
	"context"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/tui"
)

func (a *cliApp) runTUI() int {
	err := tui.Run(context.Background(), a.client, tui.Options{Lang: a.opts.lang})
	if err != nil {
		return a.fail(err)
	}
	return 0
}

func (a *cliApp) cmdTUI(args []string) int {
	if len(args) > 0 {
		return a.fail(apperr.New(apperr.CodeInvalidArgument, "tui takes no arguments (use global --lang zh|en)"))
	}
	if a.opts.json {
		return a.fail(apperr.New(apperr.CodeInvalidArgument, "tui cannot be combined with --json"))
	}
	if !interactiveTTY() {
		return a.fail(apperr.New(apperr.CodeInvalidArgument, "tui requires an interactive terminal; use subcommands in scripts"))
	}
	return a.runTUI()
}
