// Package rpc defines the newline-delimited JSON protocol spoken over the
// root-only Unix domain socket. It has no generic "exec" method by design.
package rpc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

// MaxRequestBytes caps one JSON request line. A 16 MiB config is ~21.4 MiB
// when base64-encoded inside JSON.
const MaxRequestBytes = 28 << 20

// Request is one RPC call. Params is always a JSON object specific to Method.
type Request struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response is exactly one of Result or Error.
type Response struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *apperr.Error   `json:"error,omitempty"`
}

// Handler dispatches an allowlisted method. A handler must never run a shell.
type Handler interface {
	Dispatch(ctx context.Context, method string, params json.RawMessage) (any, error)
}

// Method names understood by the daemon.
const (
	MethodTUN                  = "tun.set"
	MethodInspect              = "inspect.get"
	MethodStatusGet            = "status.get"
	MethodCoreList             = "core.list"
	MethodCoreInstall          = "core.install"
	MethodCoreStart            = "core.start"
	MethodCoreStop             = "core.stop"
	MethodCoreReload           = "core.reload"
	MethodProfileOverride      = "profile.override"
	MethodCoreRestart          = "core.restart"
	MethodCoreSwitch           = "core.switch"
	MethodProfileList          = "profile.list"
	MethodProfileGet           = "profile.get"
	MethodProfileAddURL        = "profile.add_url"
	MethodProfileImport        = "profile.import"
	MethodProfileUpdate        = "profile.update"
	MethodProfileValidate      = "profile.validate"
	MethodProfileDelete        = "profile.delete"
	MethodProfileBackups       = "profile.backups"
	MethodProfileRestore       = "profile.restore"
	MethodProfileReplace       = "profile.replace"
	MethodProfileSetAutoUpdate = "profile.set_auto_update"
	MethodProxyGroups          = "proxy.groups"
	MethodProxySelect          = "proxy.select"
	MethodProxyTest            = "proxy.test"
	MethodRequestsSnapshot     = "requests.snapshot"
	MethodRequestsClose        = "requests.close"
	MethodProxyEndpoint        = "proxy.endpoint"
	MethodDashboardSnapshot    = "dashboard.snapshot"
	MethodProxyModeGet         = "proxy.mode.get"
	MethodProxyModeSet         = "proxy.mode.set"
	MethodSystemProxySet       = "system.proxy.set"
)

// Request parameter types. Field names are part of the socket protocol.
type InstallParams struct {
	Core    string `json:"core"`
	Version string `json:"version"`
}

type TUNParams struct {
	Action  string `json:"action"`
	Exclude string `json:"exclude,omitempty"`
}
type InspectParams struct {
	Kind string `json:"kind"`
	Arg  string `json:"arg,omitempty"`
}
type RefParams struct {
	Ref string `json:"ref"`
}

type SwitchParams struct {
	Core       string `json:"core"`
	ProfileRef string `json:"profile_ref,omitempty"`
}

type AddURLParams struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	Core            string `json:"core"`
	AutoUpdate      bool   `json:"auto_update"`
	IntervalMinutes int    `json:"interval_minutes,omitempty"`
}

type ImportParams struct {
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Core     string `json:"core"`
	Content  []byte `json:"content"`
}

type IDParams struct {
	ID string `json:"id"`
}

type RestoreParams struct {
	ID     string `json:"id"`
	Backup string `json:"backup"`
}

type ReplaceParams struct {
	ID      string `json:"id"`
	Content []byte `json:"content"`
}

type SetAutoUpdateParams struct {
	ID              string `json:"id"`
	Enabled         bool   `json:"enabled"`
	IntervalMinutes int    `json:"interval_minutes,omitempty"`
}

type ProxySelectParams struct {
	Group string `json:"group"`
	Node  string `json:"node"`
}

type ProxyTestParams struct {
	Group string `json:"group"`
	Node  string `json:"node"`
	URL   string `json:"url,omitempty"`
}

type ModeParams struct {
	Mode string `json:"mode"`
}

type SetSystemProxyParams struct {
	Enabled bool `json:"enabled"`
}

// Result types for RPC methods whose shape is not already a model type.
type StopResult struct {
	Stopped bool   `json:"stopped"`
	Message string `json:"message"`
}

type SelectResult struct {
	Group    string `json:"group"`
	Node     string `json:"node"`
	Selected bool   `json:"selected"`
}

type TestResult struct {
	Group     string `json:"group"`
	Node      string `json:"node"`
	URL       string `json:"url"`
	LatencyMS int    `json:"latency_ms"`
}

type ProfileGetResult struct {
	Profile model.Profile `json:"profile"`
	Content []byte        `json:"content"`
}

// MethodTimeout is the server-side execution budget for a method. It is also
// used by the CLI as its client-side context timeout (plus a small margin).
func MethodTimeout(method string) time.Duration {
	switch method {
	case MethodCoreInstall:
		return 20 * time.Minute
	case MethodTUN, MethodCoreReload, MethodProfileOverride, MethodCoreStart, MethodCoreRestart, MethodCoreStop, MethodCoreSwitch:
		return 2 * time.Minute
	case MethodProfileAddURL, MethodProfileUpdate, MethodProfileRestore, MethodProfileReplace, MethodProfileValidate, MethodProfileImport:
		return 2 * time.Minute
	case MethodProxySelect, MethodProxyTest:
		return 30 * time.Second
	default:
		return 30 * time.Second
	}
}
