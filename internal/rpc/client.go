package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/termclash/termclash/internal/apperr"
)

// Client is a small one-request-per-connection RPC client. Client exit never
// affects a daemon-side operation or a running proxy core.
type Client struct {
	socket string
	seq    atomic.Uint64
}

// NewClient creates a client bound to a Unix domain socket path.
func NewClient(socket string) *Client {
	return &Client{socket: socket}
}

// Socket returns the configured socket path.
func (c *Client) Socket() string { return c.socket }

// CallTimeout performs a call using the daemon's budget for method plus 5s.
func (c *Client) CallTimeout(ctx context.Context, method string, params, result any) error {
	callCtx, cancel := context.WithTimeout(ctx, MethodTimeout(method)+5*time.Second)
	defer cancel()
	return c.Call(callCtx, method, params, result)
}

// Call invokes method and decodes its result into result (when non-nil).
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	reqParams := json.RawMessage("null")
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return apperr.Wrap(apperr.CodeInvalidArgument, err, "encode %s parameters", method)
		}
		reqParams = b
	}
	req := Request{ID: c.seq.Add(1), Method: method, Params: reqParams}
	dialCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, MethodTimeout(method)+5*time.Second)
		defer cancel()
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(dialCtx, "unix", c.socket)
	if err != nil {
		if ctxErr := dialCtx.Err(); ctxErr != nil && !errors.Is(ctxErr, context.DeadlineExceeded) {
			return apperr.Wrap(apperr.CodeInternal, ctxErr, "connect to termclashd")
		}
		return apperr.Hint(apperr.New(apperr.CodeDaemonUnavailable, "termclashd is not reachable at %s", c.socket),
			"Start it with 'systemctl start termclashd' (or run termclashd --dev-allow-non-root for development).")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	enc := json.NewEncoder(conn)
	if err := enc.Encode(req); err != nil {
		return apperr.Wrap(apperr.CodeDaemonUnavailable, err, "send RPC request to termclashd")
	}
	dec := json.NewDecoder(conn)
	var resp Response
	if err := dec.Decode(&resp); err != nil {
		if ctx.Err() != nil {
			return apperr.Wrap(apperr.CodeInternal, ctx.Err(), "RPC %s did not finish", method)
		}
		return apperr.Wrap(apperr.CodeDaemonUnavailable, err, "termclashd closed the connection while handling %s", method)
	}
	if resp.ID != req.ID {
		return apperr.New(apperr.CodeInternal, "RPC response id %d does not match request id %d", resp.ID, req.ID)
	}
	if resp.Error != nil {
		return resp.Error
	}
	if result == nil || len(resp.Result) == 0 || string(resp.Result) == "null" {
		return nil
	}
	if err := json.Unmarshal(resp.Result, result); err != nil {
		return apperr.Wrap(apperr.CodeInternal, err, "decode %s result", method)
	}
	return nil
}

// SocketExists reports whether the configured path currently exists.
func (c *Client) SocketExists() bool {
	_, err := os.Stat(c.socket)
	return err == nil
}
