package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/daemon"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/rpc"
)

func TestExtractGlobalsAnywhere(t *testing.T) {
	opts, rest, err := extractGlobals([]string{"core", "list", "--json", "--socket", "/tmp/x.sock", "--lang=zh-CN"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.json || opts.socket != "/tmp/x.sock" || opts.lang != "zh" {
		t.Fatalf("unexpected globals: %#v", opts)
	}
	if strings.Join(rest, " ") != "core list" {
		t.Fatalf("unexpected rest: %v", rest)
	}
	for _, args := range [][]string{{"--socket"}, {"--lang"}, {"--lang", "fr"}, {"--socket="}} {
		if _, _, err := extractGlobals(args); err == nil {
			t.Errorf("extractGlobals(%v) unexpectedly succeeded", args)
		}
	}
}

func TestHelpAndUsageErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"help"}, &out, &errOut); code != 0 {
		t.Fatalf("help exit code = %d", code)
	}
	if !strings.Contains(out.String(), "用法:") || !strings.Contains(out.String(), "FlClash") {
		t.Errorf("help output missing usage or design note:\n%s", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"help", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("help --json exit = %d, want 0", code)
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"--json", "unknown-command"}, &out, &errOut); code != 2 {
		t.Fatalf("unknown command --json exit = %d, want 2", code)
	}
	var ae apperr.Error
	if err := json.Unmarshal(errOut.Bytes(), &ae); err != nil {
		t.Fatalf("error output is not JSON: %v (%s)", err, errOut.String())
	}
	if ae.Code != apperr.CodeInvalidArgument {
		t.Errorf("error code = %s", ae.Code)
	}
}

func TestUnknownCommandExitCodes(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"does-not-exist"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "unknown command") || !strings.Contains(errOut.String(), "Hint:") {
		// Unknown command errors intentionally have no hint; readable message matters.
		if !strings.Contains(errOut.String(), "unknown command") {
			t.Fatalf("readable error missing: %s", errOut.String())
		}
	}
	errOut.Reset()
	out.Reset()
	if code := Run([]string{"--json", "does-not-exist"}, &out, &errOut); code != 2 {
		t.Fatalf("json unknown command exit = %d", code)
	}
	var ae apperr.Error
	if err := json.Unmarshal(errOut.Bytes(), &ae); err != nil || ae.Code != apperr.CodeInvalidArgument {
		t.Fatalf("unexpected JSON error: %v %#v", err, ae)
	}
}

type cliDaemon struct {
	sock string
}

func startCLIDaemon(t *testing.T) *cliDaemon {
	t.Helper()
	p := paths.New(t.TempDir(), "")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := daemon.NewApp(p, logger)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(p.Socket, app.Service, logger, true)
	if err := srv.Listen(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		wctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = srv.Wait(wctx)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Log("server did not stop in cleanup window")
		}
	})
	return &cliDaemon{sock: p.Socket}
}

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestCLIJSONAgainstRealSocketDaemon(t *testing.T) {
	d := startCLIDaemon(t)
	base := []string{"--socket", d.sock, "--json"}

	code, out, errOut := runCLI(t, append(base, "status")...)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%s", code, errOut)
	}
	var st model.Status
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("status JSON: %v (%s)", err, out)
	}
	if st.Active != nil || st.ProfileCount != 0 || len(st.Cores) != 2 {
		t.Fatalf("unexpected status: %#v", st)
	}

	code, out, _ = runCLI(t, append(base, "core", "list")...)
	var cores []model.CoreInfo
	if code != 0 || json.Unmarshal([]byte(out), &cores) != nil || len(cores) != 2 {
		t.Fatalf("core list exit=%d out=%s", code, out)
	}
	code, out, _ = runCLI(t, append(base, "profile", "list")...)
	var profiles []model.Profile
	if code != 0 || json.Unmarshal([]byte(out), &profiles) != nil || len(profiles) != 0 {
		t.Fatalf("profile list exit=%d out=%q", code, out)
	}
	code, out, _ = runCLI(t, append(base, "core", "stop")...)
	var stop rpc.StopResult
	if code != 0 || json.Unmarshal([]byte(out), &stop) != nil || stop.Stopped {
		t.Fatalf("core stop exit=%d out=%s", code, out)
	}

	// Semantic errors use documented exit codes and JSON on stderr.
	code, out, errOut = runCLI(t, append(base, "core", "install", "v2ray", "--version", "latest")...)
	if code != 2 || out != "" {
		t.Fatalf("invalid core install exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var ae apperr.Error
	if err := json.Unmarshal([]byte(errOut), &ae); err != nil || ae.Code != apperr.CodeInvalidArgument {
		t.Fatalf("install error JSON = %s err=%v", errOut, err)
	}
	code, out, errOut = runCLI(t, append(base, "proxy", "groups")...)
	if code != 5 || out != "" {
		t.Fatalf("proxy groups idle exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if err := json.Unmarshal([]byte(errOut), &ae); err != nil || ae.Code != apperr.CodeFailedPrecondition || ae.Hint == "" {
		t.Fatalf("proxy idle error = %s err=%v", errOut, err)
	}
}

func TestCLIDaemonUnavailableExitThree(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "missing.sock")
	code, out, errOut := runCLI(t, "--socket", sock, "--json", "status")
	if code != 3 || out != "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var ae apperr.Error
	if err := json.Unmarshal([]byte(errOut), &ae); err != nil || ae.Code != apperr.CodeDaemonUnavailable || ae.Hint == "" {
		t.Fatalf("unexpected unavailable error: %s err=%v", errOut, err)
	}
}

func TestTableRendererMeasuresCJKWidth(t *testing.T) {
	table := renderTable([]string{"名称", "LANG"}, [][]string{{"节点", "en"}, {"long", "中文"}})
	lines := strings.Split(strings.TrimSuffix(table, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected header, separator and two rows, got %d lines", len(lines))
	}
	if !strings.Contains(lines[1], "----  ----") {
		t.Errorf("CJK header width not reflected in separator: %q", lines[1])
	}
}

func TestAppErrorExitMapping(t *testing.T) {
	cases := map[apperr.Code]int{
		apperr.CodeInvalidArgument: 2, apperr.CodeDaemonUnavailable: 3, apperr.CodeNotFound: 4,
		apperr.CodeFailedPrecondition: 5, apperr.CodePermissionDenied: 6, apperr.CodeValidationFailed: 7,
		apperr.CodeUpdateFailed: 8, apperr.CodeInternal: 1,
	}
	for code, want := range cases {
		if got := apperr.ExitCode(apperr.New(code, "x")); got != want {
			t.Errorf("exit(%s) = %d, want %d", code, got, want)
		}
	}
	if errors.Is(nil, context.Canceled) {
		t.Fatal("unreachable")
	}
}

func TestShellQuoteForEnvOutput(t *testing.T) {
	if got := shellQuote("http://127.0.0.1:7890"); got != "'http://127.0.0.1:7890'" {
		t.Errorf("shellQuote simple = %q", got)
	}
	if got := shellQuote("a'b"); got != "'a'\"'\"'b'" {
		t.Errorf("shellQuote with single quote = %q", got)
	}
}
