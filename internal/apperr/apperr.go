// Package apperr defines the error contract shared by the daemon, the CLI and the TUI.
package apperr

import (
	"errors"
	"fmt"
	"net"
)

// Code is a stable, machine-readable error code returned over RPC.
type Code string

const (
	CodeInvalidArgument    Code = "invalid_argument"
	CodeNotFound           Code = "not_found"
	CodeAlreadyExists      Code = "already_exists"
	CodeFailedPrecondition Code = "failed_precondition"
	CodeValidationFailed   Code = "validation_failed"
	CodeUpdateFailed       Code = "update_failed"
	CodePermissionDenied   Code = "permission_denied"
	CodeUnsupported        Code = "unsupported"
	CodeBusy               Code = "busy"
	CodeDaemonUnavailable  Code = "daemon_unavailable"
	CodeSwitchFailed       Code = "switch_failed"
	CodeInternal           Code = "internal"
)

// Error is the only error shape sent over the socket.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Details any    `json:"details,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// New creates a coded error.
func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Hint attaches an actionable hint to a coded error.
func Hint(err *Error, hint string) *Error {
	if err == nil {
		return nil
	}
	err.Hint = hint
	return err
}

// WithDetails attaches structured context to a coded error.
func WithDetails(err *Error, details any) *Error {
	if err == nil {
		return nil
	}
	err.Details = details
	return err
}

// Wrap turns err into a coded error. The original error text is appended.
func Wrap(code Code, err error, format string, args ...any) *Error {
	msg := fmt.Sprintf(format, args...)
	if err != nil && err.Error() != "" {
		if msg != "" {
			msg += ": " + err.Error()
		} else {
			msg = err.Error()
		}
	}
	return &Error{Code: code, Message: msg}
}

// As extracts a coded error from err.
func As(err error) (*Error, bool) {
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr, true
	}
	return nil, false
}

// From converts any error to a coded error.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	if appErr, ok := As(err); ok {
		return appErr
	}
	return &Error{Code: CodeInternal, Message: err.Error()}
}

// ExitCode maps errors to the CLI's documented exit codes.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	appErr, ok := As(err)
	if !ok {
		return 1
	}
	switch appErr.Code {
	case CodeInvalidArgument:
		return 2
	case CodeDaemonUnavailable:
		return 3
	case CodeNotFound:
		return 4
	case CodeAlreadyExists, CodeFailedPrecondition, CodeUnsupported, CodeBusy, CodeSwitchFailed:
		return 5
	case CodePermissionDenied:
		return 6
	case CodeValidationFailed:
		return 7
	case CodeUpdateFailed:
		return 8
	default:
		return 1
	}
}

// IsUnavailable reports whether err looks like a missing or unreachable daemon socket.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if appErr, ok := As(err); ok {
		return appErr.Code == CodeDaemonUnavailable
	}
	var opErr *net.OpError
	return errors.As(err, &opErr)
}
