package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/core"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/profile"
	"github.com/termclash/termclash/internal/rpc"
)

// coreAPI is the subset of *core.Manager used by the RPC surface. It is an
// interface so dispatch can be tested with a stub; production wiring still
// passes the concrete *core.Manager.
type coreAPI interface {
	TUN(context.Context, string, string) (model.OperationResult, error)
	Inspect(context.Context, string, string) ([]string, error)
	ActiveInfo() *model.ActiveInfo
	LastExit() *model.LastExit
	ListInfos() []model.CoreInfo
	Start(ctx context.Context, profileRef string) (model.ActiveInfo, error)
	Stop(ctx context.Context) (bool, error)
	Reload(ctx context.Context, expected string) (model.ActiveInfo, error)
	Restart(ctx context.Context) (model.ActiveInfo, error)
	Switch(ctx context.Context, coreType model.CoreType, profileRef string) (model.ActiveInfo, error)
	ActiveProfileID() string
	ProxyGroups(ctx context.Context) (model.ProxySnapshot, error)
	SelectProxy(ctx context.Context, group, node string) error
	TestProxy(ctx context.Context, group, node, testURL string) (int, error)
	Connections(ctx context.Context) (model.ConnectionSnapshot, error)
	CloseConnection(ctx context.Context, id string) error
	ProxyEndpoint(ctx context.Context) (model.ProxyEndpoint, error)
	Dashboard(ctx context.Context) (model.DashboardSnapshot, error)
	ProxyMode(ctx context.Context) (model.ProxyMode, error)
	SetProxyMode(ctx context.Context, mode string) error
	SystemProxyStatus() model.SystemProxyStatus
	SetSystemProxy(enabled bool) (model.SystemProxyStatus, error)
	LastProfileID() string
}

// Service implements the explicit RPC method allowlist. There is no shell,
// filesystem-arbitrary-path or generic proxy-exec method in this surface.
type Service struct {
	profiles      *profile.Manager
	cores         coreAPI
	installer     *core.Installer
	logger        *slog.Logger
	startedAt     time.Time
	daemonVersion string
}

// NewService constructs the RPC-facing service from the daemon managers.
func NewService(profiles *profile.Manager, cores *core.Manager, installer *core.Installer, logger *slog.Logger, startedAt time.Time, daemonVersion string) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		profiles:      profiles,
		cores:         cores,
		installer:     installer,
		logger:        logger,
		startedAt:     startedAt,
		daemonVersion: daemonVersion,
	}
}

func decodeParams(raw json.RawMessage, out any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		// Deliberately do not echo raw params: they can contain subscription
		// URLs, secrets or config bytes.
		return apperr.New(apperr.CodeInvalidArgument, "invalid RPC parameters")
	}
	return nil
}

func parseCoreArg(raw string) (model.CoreType, error) {
	c, err := model.ParseCore(raw)
	if err != nil {
		return "", apperr.New(apperr.CodeInvalidArgument, "%s", err.Error())
	}
	return c, nil
}

func (s *Service) resolveID(ctx context.Context, ref string) (string, error) {
	p, err := s.profiles.Resolve(ctx, ref)
	if err != nil {
		return "", err
	}
	return p.ID, nil
}

// Dispatch is the complete RPC surface of TermClash.
func (s *Service) Dispatch(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case rpc.MethodTUN:
		var p rpc.TUNParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return s.cores.TUN(ctx, p.Action, p.Exclude)
	case rpc.MethodInspect:
		var p rpc.InspectParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return s.cores.Inspect(ctx, p.Kind, p.Arg)
	case rpc.MethodStatusGet:
		return s.status(ctx)

	case rpc.MethodCoreList:
		return s.cores.ListInfos(), nil
	case rpc.MethodCoreInstall:
		var p rpc.InstallParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		c, err := parseCoreArg(p.Core)
		if err != nil {
			return nil, err
		}
		return s.installer.Install(ctx, c, p.Version)
	case rpc.MethodCoreStart:
		var p rpc.RefParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Ref) == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "a profile id or name is required")
		}
		return s.cores.Start(ctx, p.Ref)
	case rpc.MethodCoreStop:
		stopped, err := s.cores.Stop(ctx)
		if err != nil {
			return nil, err
		}
		msg := "core stopped"
		if !stopped {
			msg = "no core was running"
		}
		return rpc.StopResult{Stopped: stopped, Message: msg}, nil
	case rpc.MethodCoreReload:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return s.cores.Reload(ctx, p.ID)
	case rpc.MethodProfileOverride:
		var p rpc.ReplaceParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if err = s.profiles.SetOverride(ctx, id, p.Content); err != nil {
			return nil, err
		}
		return model.OperationResult{Changed: true, Message: "Override saved. Reload the active profile to apply."}, nil
	case rpc.MethodCoreRestart:
		return s.cores.Restart(ctx)
	case rpc.MethodCoreSwitch:
		var p rpc.SwitchParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		c, err := parseCoreArg(p.Core)
		if err != nil {
			return nil, err
		}
		return s.cores.Switch(ctx, c, p.ProfileRef)

	case rpc.MethodProfileList:
		return s.profiles.List(ctx)
	case rpc.MethodProfileGet:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		meta, content, err := s.profiles.Content(ctx, id)
		if err != nil {
			return nil, err
		}
		return rpc.ProfileGetResult{Profile: meta, Content: content}, nil
	case rpc.MethodProfileAddURL:
		var p rpc.AddURLParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		c, err := parseCoreArg(p.Core)
		if err != nil {
			return nil, err
		}
		return s.profiles.AddURL(ctx, p.Name, p.URL, c, p.AutoUpdate, p.IntervalMinutes)
	case rpc.MethodProfileImport:
		var p rpc.ImportParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		c, err := parseCoreArg(p.Core)
		if err != nil {
			return nil, err
		}
		return s.profiles.Import(ctx, p.Name, p.Filename, p.Content, c)
	case rpc.MethodProfileUpdate:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return s.profiles.Update(ctx, id)
	case rpc.MethodProfileValidate:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return s.profiles.Validate(ctx, id)
	case rpc.MethodProfileDelete:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if s.cores.ActiveProfileID() == id {
			return nil, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "profile %s is in use by the active core", id),
				"Stop the core or switch to another profile before deleting it.")
		}
		if err := s.profiles.Delete(ctx, id); err != nil {
			return nil, err
		}
		return model.OperationResult{Message: "profile deleted", Changed: true}, nil
	case rpc.MethodProfileBackups:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return s.profiles.Backups(ctx, id)
	case rpc.MethodProfileRestore:
		var p rpc.RestoreParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return s.profiles.Restore(ctx, id, p.Backup)
	case rpc.MethodProfileReplace:
		var p rpc.ReplaceParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return s.profiles.Replace(ctx, id, p.Content)
	case rpc.MethodProfileSetAutoUpdate:
		var p rpc.SetAutoUpdateParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		id, err := s.resolveID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return s.profiles.SetAutoUpdate(ctx, id, p.Enabled, p.IntervalMinutes)

	case rpc.MethodProxyGroups:
		return s.cores.ProxyGroups(ctx)
	case rpc.MethodProxySelect:
		var p rpc.ProxySelectParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := s.cores.SelectProxy(ctx, p.Group, p.Node); err != nil {
			return nil, err
		}
		return rpc.SelectResult{Group: p.Group, Node: p.Node, Selected: true}, nil
	case rpc.MethodProxyTest:
		var p rpc.ProxyTestParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		testURL := p.URL
		if testURL == "" {
			testURL = model.DefaultProxyTestURL
		}
		latency, err := s.cores.TestProxy(ctx, p.Group, p.Node, testURL)
		if err != nil {
			return nil, err
		}
		return rpc.TestResult{Group: p.Group, Node: p.Node, URL: testURL, LatencyMS: latency}, nil
	case rpc.MethodRequestsSnapshot:
		return s.cores.Connections(ctx)
	case rpc.MethodRequestsClose:
		var p rpc.IDParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.ID) == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "a connection id is required")
		}
		if err := s.cores.CloseConnection(ctx, p.ID); err != nil {
			return nil, err
		}
		return model.OperationResult{Message: "connection closed", Changed: true}, nil
	case rpc.MethodProxyEndpoint:
		return s.cores.ProxyEndpoint(ctx)
	case rpc.MethodDashboardSnapshot:
		return s.cores.Dashboard(ctx)
	case rpc.MethodProxyModeGet:
		return s.cores.ProxyMode(ctx)
	case rpc.MethodProxyModeSet:
		var p rpc.ModeParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := s.cores.SetProxyMode(ctx, p.Mode); err != nil {
			return nil, err
		}
		return model.OperationResult{Message: "proxy mode updated", Changed: true}, nil
	case rpc.MethodSystemProxySet:
		var p rpc.SetSystemProxyParams
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		return s.cores.SetSystemProxy(p.Enabled)
	default:
		return nil, apperr.New(apperr.CodeInvalidArgument, "unknown RPC method %q", method)
	}
}

func (s *Service) status(ctx context.Context) (model.Status, error) {
	profiles, err := s.profiles.List(ctx)
	if err != nil {
		return model.Status{}, err
	}
	return model.Status{
		Version:        s.daemonVersion,
		StartedAt:      s.startedAt,
		Active:         s.cores.ActiveInfo(),
		LastExit:       s.cores.LastExit(),
		ProfileCount:   len(profiles),
		Cores:          s.cores.ListInfos(),
		SupportedCores: append([]model.CoreType(nil), model.SupportedCores...),
		LastProfileID:  s.cores.LastProfileID(),
		SystemProxy:    s.cores.SystemProxyStatus(),
	}, nil
}
