// Package daemon wires the privileged service to a root-only Unix domain
// socket. It never listens on TCP and exposes no arbitrary command execution.
package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/rpc"
	"github.com/termclash/termclash/internal/safety"
)

var errRequestTooLarge = errors.New("RPC request exceeds size limit")

// Server accepts RPC connections on one Unix domain socket.
type Server struct {
	socket       string
	handler      rpc.Handler
	logger       *slog.Logger
	allowNonRoot bool

	mu        sync.Mutex
	ln        net.Listener
	closed    bool
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// NewServer builds a server. allowNonRoot is for local development only; the
// production daemon refuses to start unless invoked as root.
func NewServer(socket string, handler rpc.Handler, logger *slog.Logger, allowNonRoot bool) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{socket: socket, handler: handler, logger: logger, allowNonRoot: allowNonRoot}
}

// Listen creates the socket with 0600 permissions. A stale socket left by a
// crashed daemon is removed only after an active connection attempt fails.
func (s *Server) Listen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return nil
	}
	if s.closed {
		return errors.New("server is closed")
	}
	if err := os.MkdirAll(filepath.Dir(s.socket), 0o700); err != nil {
		return err
	}
	// Do not chmod an arbitrary existing parent (for example /tmp when a
	// developer passes a custom --socket). The private RunDir is chmodded by
	// paths.Ensure; the socket itself is always 0600 and root-owned.
	if info, err := os.Lstat(s.socket); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("socket path %s exists and is not a Unix socket", s.socket)
		}
		conn, dialErr := net.DialTimeout("unix", s.socket, 350*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return apperr.New(apperr.CodeFailedPrecondition, "another termclashd is already listening on %s", s.socket)
		}
		if err := os.Remove(s.socket); err != nil {
			return fmt.Errorf("remove stale socket %s: %w", s.socket, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", s.socket)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.socket, err)
	}
	if err := secureSocket(s.socket, s.allowNonRoot); err != nil {
		_ = ln.Close()
		_ = os.Remove(s.socket)
		return fmt.Errorf("secure socket %s: %w", s.socket, err)
	}
	s.ln = ln
	return nil
}

// Addr returns the bound socket path once listening.
func (s *Server) Addr() string { return s.socket }

// Close stops accepting new connections. In-flight RPC handlers are not
// cancelled: a TUI or CLI exit must not disturb daemon work.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		ln := s.ln
		s.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
	})
	return nil
}

// Serve accepts connections until ctx is cancelled or the listener is closed.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Listen(); err != nil {
		return err
	}
	s.mu.Lock()
	ln := s.ln
	s.mu.Unlock()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-stop:
		}
	}()
	var tempDelay time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) || s.isClosed() {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Temporary() {
				if tempDelay == 0 {
					tempDelay = 5 * time.Millisecond
				} else {
					tempDelay *= 2
				}
				if tempDelay > time.Second {
					tempDelay = time.Second
				}
				time.Sleep(tempDelay)
				continue
			}
			return err
		}
		tempDelay = 0
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(conn)
		}()
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// Wait waits for in-flight connections to finish or for ctx to expire.
func (s *Server) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()
	if err := checkPeerCredentials(conn, s.allowNonRoot); err != nil {
		s.logger.Warn("rejected daemon connection", "error", safety.SafeErr(err))
		return
	}
	br := bufio.NewReaderSize(conn, 64<<10)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		line, err := readLineLimited(br, rpc.MaxRequestBytes)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return
			}
			if errors.Is(err, errRequestTooLarge) {
				_ = s.writeError(conn, 0, apperr.New(apperr.CodeInvalidArgument, "RPC request exceeds the %d MiB limit", rpc.MaxRequestBytes>>20))
			}
			return
		}
		var req rpc.Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = s.writeError(conn, 0, apperr.New(apperr.CodeInvalidArgument, "invalid RPC request JSON"))
			return
		}
		if req.Method == "" {
			_ = s.writeError(conn, req.ID, apperr.New(apperr.CodeInvalidArgument, "RPC method is required"))
			continue
		}
		if len(req.Params) == 0 {
			req.Params = json.RawMessage("null")
		}
		ctx, cancel := context.WithTimeout(context.Background(), rpc.MethodTimeout(req.Method))
		result, callErr := s.callSafe(ctx, req.Method, req.Params)
		cancel()
		if callErr != nil {
			ae := sanitizeAppError(apperr.From(callErr))
			if ae.Code == apperr.CodeInternal {
				s.logger.Error("RPC handler failed", "method", req.Method, "error", safety.SafeErr(callErr))
			}
			if err := s.writeError(conn, req.ID, ae); err != nil {
				return
			}
			continue
		}
		resultJSON, err := json.Marshal(result)
		if err != nil {
			_ = s.writeError(conn, req.ID, apperr.New(apperr.CodeInternal, "encode RPC result: %s", safety.SafeErr(err)))
			return
		}
		resp := rpc.Response{ID: req.ID, Result: resultJSON}
		b, err := json.Marshal(resp)
		if err != nil {
			_ = s.writeError(conn, req.ID, apperr.New(apperr.CodeInternal, "encode RPC response"))
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(60 * time.Second))
		if _, err := conn.Write(append(b, '\n')); err != nil {
			return
		}
	}
}

func (s *Server) callSafe(ctx context.Context, method string, params json.RawMessage) (result any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.Error("panic in RPC handler", "method", method, "panic", safety.RedactText(fmt.Sprint(recovered)))
			result = nil
			err = apperr.New(apperr.CodeInternal, "internal daemon error while handling %s", method)
		}
	}()
	return s.handler.Dispatch(ctx, method, params)
}

func sanitizeAppError(ae *apperr.Error) *apperr.Error {
	if ae == nil {
		return apperr.New(apperr.CodeInternal, "unknown daemon error")
	}
	cp := *ae
	cp.Message = safety.RedactText(cp.Message)
	cp.Hint = safety.RedactText(cp.Hint)
	return &cp
}

func (s *Server) writeError(conn net.Conn, id uint64, ae *apperr.Error) error {
	b, err := json.Marshal(rpc.Response{ID: id, Error: sanitizeAppError(ae)})
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = conn.Write(append(b, '\n'))
	return err
}

func readLineLimited(br *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(buf)+len(frag) > limit {
			return nil, errRequestTooLarge
		}
		buf = append(buf, frag...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf, nil
	}
}
