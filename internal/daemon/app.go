package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/core"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/profile"
	"github.com/termclash/termclash/internal/safety"
	"github.com/termclash/termclash/internal/version"
)

// App bundles the daemon managers with their production dependencies.
type App struct {
	Paths     paths.Paths
	Profiles  *profile.Manager
	Cores     *core.Manager
	Installer *core.Installer
	Service   *Service
	Logger    *slog.Logger
	StartedAt time.Time
}

// NewApp builds the full daemon object graph. The binary resolver closure is
// bound after the core manager exists; it is only called while serving RPCs.
func NewApp(p paths.Paths, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := p.Ensure(); err != nil {
		return nil, err
	}
	adapters := map[model.CoreType]adapter.Adapter{
		model.CoreMihomo:  adapter.NewMihomo(),
		model.CoreSingBox: adapter.NewSingBox(),
	}
	installer := core.NewInstaller(p, adapters, logger)
	var cores *core.Manager
	profiles, err := profile.NewManager(p, adapters, func(c model.CoreType) (string, error) {
		return cores.BinaryFor(c)
	}, nil, logger)
	if err != nil {
		return nil, err
	}
	cores, err = core.NewManager(p, profiles, installer, adapters, logger)
	if err != nil {
		return nil, err
	}
	startedAt := time.Now().UTC()
	svc := NewService(profiles, cores, installer, logger, startedAt, version.Version)
	return &App{
		Paths:     p,
		Profiles:  profiles,
		Cores:     cores,
		Installer: installer,
		Service:   svc,
		Logger:    logger,
		StartedAt: startedAt,
	}, nil
}

// RunScheduler periodically updates URL profiles whose configured interval is
// due. It exits when ctx is cancelled. A failed update is recorded per profile
// and never replaces that profile's working configuration.
func (a *App) RunScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			updateCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			results := a.Profiles.UpdateDue(updateCtx, now.UTC())
			cancel()
			for _, r := range results {
				if r.Err != nil {
					a.Logger.Warn("scheduled subscription update failed", "profile", r.ProfileID, "error", safety.SafeErr(r.Err))
				} else {
					a.Logger.Info("scheduled subscription updated", "profile", r.ProfileID)
				}
			}
		}
	}
}
