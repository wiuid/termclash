// Command termclash is the unprivileged CLI/TUI client for the TermClash daemon.
package main

import (
	"os"

	"github.com/termclash/termclash/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
