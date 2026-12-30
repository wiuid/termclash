// Package adapter contains the two core adapters and their shared Clash API
// client. Every capability exposed to the rest of TermClash is implemented by
// the real core; unsupported capabilities are reported, never invented.
package adapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/safety"
)

// Adapter is the business boundary between TermClash and one proxy core.
type Adapter interface {
	Core() model.CoreType
	ConfigExtension() string

	// Validate checks a source or runtime config with the installed core binary.
	Validate(ctx context.Context, binary, configPath string) error
	// BuildRuntime writes a runtime config with a loopback-only API endpoint
	// and a random secret injected. It must not modify sourcePath.
	BuildRuntime(sourcePath, destPath string, apiPort int, secret string) error
	// RunArgs returns args for a foreground managed process.
	RunArgs(runtimePath, workDir string) []string
	// VersionArgs returns args that print a version and exit.
	VersionArgs() []string
	// Version executes the binary and returns its version output.
	Version(ctx context.Context, binary string) (string, error)

	Health(ctx context.Context, apiAddr, secret string) error
	ProxyGroups(ctx context.Context, apiAddr, secret string) (model.ProxySnapshot, error)
	SelectProxy(ctx context.Context, apiAddr, secret, group, node string) error
	TestProxy(ctx context.Context, apiAddr, secret, groupOrNode, testURL string) (int, error)
}

// Inspector is an optional capability for adapters whose core exposes live
// connection inspection and per-connection close through its local API. It is
// separate from Adapter so existing adapters and test fakes keep compiling;
// callers type-assert for it and report unsupported when it is absent.
type Inspector interface {
	Connections(ctx context.Context, apiAddr, secret string) (model.ConnectionSnapshot, error)
	CloseConnection(ctx context.Context, apiAddr, secret, id string) error
}

// LocalEndpointProvider is an optional capability for adapters that can
// discover the local HTTP/SOCKS listener URLs from the runtime config that
// TermClash itself generated. Only loopback URLs may be returned.
type LocalEndpointProvider interface {
	LocalEndpoint(runtimePath string) (model.ProxyEndpoint, error)
}

// ModeController is an optional capability for cores that expose Clash routing
// mode inspection and switching through their local controller. Only mihomo
// implements it; callers type-assert and report the capability as unsupported
// when it is absent.
type ModeController interface {
	Mode(ctx context.Context, apiAddr, secret string) (string, error)
	SetMode(ctx context.Context, apiAddr, secret, mode string) error
}

// ProxyGroupOrderer is an optional capability for cores whose runtime config
// preserves the subscription's proxy-group order (Mihomo proxy-groups in YAML,
// sing-box outbounds in JSON). The Clash-compatible /proxies response is a JSON
// map and therefore loses that order; reading the runtime config recovers it so
// the TUI shows groups in subscription order instead of starting with GLOBAL.
type ProxyGroupOrderer interface {
	ProxyGroupOrder(runtimePath string) ([]string, error)
}

const maxCommandOutput = 64 << 10

// limitedBuffer keeps the first max bytes and silently discards the rest.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remain := b.max - b.buf.Len()
	if remain > 0 {
		if len(p) < remain {
			remain = len(p)
		}
		_, _ = b.buf.Write(p[:remain])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

// runCombined runs a command and returns its combined output, exit code and error.
func runCombined(ctx context.Context, binary string, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	out := &limitedBuffer{max: maxCommandOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return strings.TrimSpace(out.String()), code, err
}

func validationError(core model.CoreType, out string, err error) error {
	detail := safety.RedactText(strings.TrimSpace(out))
	if len(detail) > 1400 {
		detail = detail[len(detail)-1400:]
	}
	if detail == "" {
		detail = safety.SafeErr(err)
	}
	return apperr.New(apperr.CodeValidationFailed, "%s rejected the configuration: %s", core, detail)
}

func commandVersion(ctx context.Context, binary string, args []string) (string, error) {
	out, _, err := runCombined(ctx, binary, args...)
	if err != nil {
		return "", apperr.New(apperr.CodeFailedPrecondition, "cannot execute core binary %s: %s", binary, safety.SafeErr(err))
	}
	return out, nil
}

func checkPortAndSecret(apiPort int, secret string) error {
	if apiPort < 1 || apiPort > 65535 {
		return fmt.Errorf("invalid API port %d", apiPort)
	}
	if strings.TrimSpace(secret) == "" {
		return fmt.Errorf("API secret must not be empty")
	}
	return nil
}
