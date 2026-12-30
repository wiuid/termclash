package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/version"
)

type testHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)

func (f testHandler) Dispatch(ctx context.Context, method string, params json.RawMessage) (any, error) {
	return f(ctx, method, params)
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type liveServer struct {
	sock   string
	cancel context.CancelFunc
	done   chan error
}

func startTestServer(t *testing.T, h rpc.Handler) *liveServer {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "test.sock")
	srv := NewServer(sock, h, quietLogger(), true)
	if err := srv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	ls := &liveServer{sock: sock, cancel: cancel, done: done}
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		waitCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = srv.Wait(waitCtx)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Log("server serve goroutine did not exit within cleanup timeout")
		}
	})
	return ls
}

func TestUnixSocketRPCAllowlistAndPermissions(t *testing.T) {
	handler := testHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case rpc.MethodStatusGet:
			return model.Status{Version: "test-version", ProfileCount: 7}, nil
		default:
			return nil, apperr.New(apperr.CodeInvalidArgument, "unknown RPC method %q", method)
		}
	})
	ls := startTestServer(t, handler)
	client := rpc.NewClient(ls.sock)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var st model.Status
	if err := client.Call(ctx, rpc.MethodStatusGet, nil, &st); err != nil {
		t.Fatalf("status RPC: %v", err)
	}
	if st.Version != "test-version" || st.ProfileCount != 7 {
		t.Fatalf("unexpected status: %#v", st)
	}
	err := client.Call(ctx, "rm -rf /", nil, nil)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.CodeInvalidArgument {
		t.Fatalf("unknown method should be invalid_argument, got %#v", err)
	}
	if runtime.GOOS == "linux" {
		info, err := os.Stat(ls.sock)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("socket permissions = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestClientDisconnectDoesNotCancelDaemonWork(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	completed := make(chan struct{})
	handler := testHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "slow.work" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "unknown")
		}
		close(started)
		<-release
		close(completed)
		return map[string]bool{"done": true}, nil
	})
	ls := startTestServer(t, handler)
	client := rpc.NewClient(ls.sock)
	callCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	err := client.Call(callCtx, "slow.work", nil, nil)
	if err == nil {
		t.Fatal("client call unexpectedly succeeded before the handler was released")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler never started")
	}
	// The client connection is already gone. Release the handler and verify the
	// daemon-side work still runs to completion.
	close(release)
	select {
	case <-completed:
	case <-time.After(2 * time.Second):
		t.Fatal("daemon work was cancelled by client disconnect")
	}
}

func TestServerRejectsNonSocketPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "not-a-socket")
	if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(path, testHandler(func(context.Context, string, json.RawMessage) (any, error) { return nil, nil }), quietLogger(), true)
	err := srv.Listen()
	if err == nil || !strings.Contains(err.Error(), "not a Unix socket") {
		t.Fatalf("Listen error = %v, want refusal for non-socket path", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "precious" {
		t.Fatal("non-socket file was removed or modified")
	}
}

func TestAppWiringAndRPCServiceBasics(t *testing.T) {
	p := paths.New(t.TempDir(), "")
	app, err := NewApp(p, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	result, err := app.Service.Dispatch(ctx, rpc.MethodStatusGet, nil)
	if err != nil {
		t.Fatalf("status.get: %v", err)
	}
	st, ok := result.(model.Status)
	if !ok {
		t.Fatalf("status result type %T", result)
	}
	if st.Version != version.Version || st.Active != nil || st.ProfileCount != 0 || len(st.Cores) != 2 || len(st.SupportedCores) != 2 {
		t.Fatalf("unexpected fresh-daemon status: %#v", st)
	}
	for _, c := range st.Cores {
		if c.Installed || len(c.Versions) != 0 {
			t.Errorf("fresh core info should be empty: %#v", c)
		}
	}
	list, err := app.Service.Dispatch(ctx, rpc.MethodCoreList, nil)
	if err != nil || len(list.([]model.CoreInfo)) != 2 {
		t.Fatalf("core.list = %#v err=%v", list, err)
	}
	profiles, err := app.Service.Dispatch(ctx, rpc.MethodProfileList, nil)
	if err != nil || len(profiles.([]model.Profile)) != 0 {
		t.Fatalf("profile.list = %#v err=%v", profiles, err)
	}
	stop, err := app.Service.Dispatch(ctx, rpc.MethodCoreStop, nil)
	if err != nil || stop.(rpc.StopResult).Stopped {
		t.Fatalf("core.stop on idle = %#v err=%v", stop, err)
	}
	_, err = app.Service.Dispatch(ctx, rpc.MethodProxyGroups, nil)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.CodeFailedPrecondition {
		t.Fatalf("proxy.groups without active core error = %v", err)
	}
	_, err = app.Service.Dispatch(ctx, "system.exec", json.RawMessage(`{"cmd":"id"}`))
	if !errors.As(err, &ae) || ae.Code != apperr.CodeInvalidArgument {
		t.Fatalf("unknown method error = %v", err)
	}
	_, err = app.Service.Dispatch(ctx, rpc.MethodCoreStart, json.RawMessage(`{`))
	if !errors.As(err, &ae) || ae.Code != apperr.CodeInvalidArgument {
		t.Fatalf("malformed params error = %v", err)
	}
}
