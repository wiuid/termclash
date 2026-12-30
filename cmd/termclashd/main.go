// Command termclashd is the root privileged TermClash daemon.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/termclash/termclash/internal/daemon"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/safety"
	"github.com/termclash/termclash/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("termclashd", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root := fs.String("root", paths.DefaultRootFromEnv(), "private state directory")
	socket := fs.String("socket", "", "Unix socket path (default ROOT/run/termclashd.sock)")
	allowNonRoot := fs.Bool("dev-allow-non-root", false, "DEVELOPMENT ONLY: allow a non-root daemon without UID-0 peer checks")
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: termclashd [--root DIR] [--socket PATH] [--dev-allow-non-root]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "termclashd: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *showVersion {
		fmt.Printf("termclashd %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildDate)
		return 0
	}
	if !daemon.IsRoot() && !*allowNonRoot {
		fmt.Fprintln(os.Stderr, "termclashd: refusing to run without root privileges. Use sudo/systemd, or pass --dev-allow-non-root only for local development.")
		return 1
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	p := paths.New(*root, *socket)
	app, err := daemon.NewApp(p, logger)
	if err != nil {
		logger.Error("could not initialise daemon", "error", safety.SafeErr(err))
		return 1
	}
	srv := daemon.NewServer(p.Socket, app.Service, logger, *allowNonRoot)
	if err := srv.Listen(); err != nil {
		logger.Error("could not listen on management socket", "socket", p.Socket, "error", safety.SafeErr(err))
		return 1
	}
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	schedulerCtx, stopScheduler := context.WithCancel(context.Background())
	defer stopScheduler()
	go app.RunScheduler(schedulerCtx, time.Minute)
	go app.Cores.TrackTraffic(schedulerCtx)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx) }()
	logger.Info("termclashd started", "version", version.Version, "root", p.Root, "socket", p.Socket, "pid", os.Getpid())

	exitCode := 0
	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serveErr:
		if err != nil {
			logger.Error("management server stopped", "error", safety.SafeErr(err))
			exitCode = 1
		}
	}
	// Stop accepting clients first. In-flight RPCs are independent of client
	// connections; shutdown then stops the proxy core gracefully.
	_ = srv.Close()
	stopScheduler()
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 20*time.Second)
	if err := app.Cores.Shutdown(stopCtx); err != nil {
		logger.Error("could not stop managed core during shutdown", "error", safety.SafeErr(err))
		exitCode = 1
	}
	cancelStop()
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 2*time.Second)
	_ = srv.Wait(waitCtx)
	cancelWait()
	logger.Info("termclashd stopped")
	return exitCode
}
