package adapter

import (
	"context"
	"os"

	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
)

// SingBox is the adapter for SagerNet/sing-box. Proxy groups come from its
// Clash-compatible experimental API; only real selector outbounds are manually
// switchable. URL-test groups remain automatic.
type SingBox struct{}

func NewSingBox() *SingBox { return &SingBox{} }

func (s *SingBox) Core() model.CoreType    { return model.CoreSingBox }
func (s *SingBox) ConfigExtension() string { return "json" }
func (s *SingBox) RunArgs(runtimePath, workDir string) []string {
	return []string{"run", "-c", runtimePath}
}
func (s *SingBox) VersionArgs() []string { return []string{"version"} }

func (s *SingBox) Validate(ctx context.Context, binary, configPath string) error {
	out, _, err := runCombined(ctx, binary, "check", "-c", configPath)
	if err != nil {
		return validationError(model.CoreSingBox, out, err)
	}
	return nil
}

func (s *SingBox) BuildRuntime(sourcePath, destPath string, apiPort int, secret string) error {
	if err := checkPortAndSecret(apiPort, secret); err != nil {
		return err
	}
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return err
	}
	out, err := injectSingBox(data, apiPort, secret)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(destPath, out, 0o600)
}

func (s *SingBox) Version(ctx context.Context, binary string) (string, error) {
	return commandVersion(ctx, binary, s.VersionArgs())
}

func (s *SingBox) Health(ctx context.Context, apiAddr, secret string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.health(ctx)
}

func (s *SingBox) ProxyGroups(ctx context.Context, apiAddr, secret string) (model.ProxySnapshot, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return model.ProxySnapshot{}, err
	}
	return c.groups(ctx)
}

func (s *SingBox) SelectProxy(ctx context.Context, apiAddr, secret, group, node string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.selectProxy(ctx, group, node)
}

func (s *SingBox) TestProxy(ctx context.Context, apiAddr, secret, name, testURL string) (int, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return 0, err
	}
	return c.testProxy(ctx, name, testURL)
}

// Connections lists live connections from sing-box's Clash-compatible API.
func (s *SingBox) Connections(ctx context.Context, apiAddr, secret string) (model.ConnectionSnapshot, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return model.ConnectionSnapshot{}, err
	}
	return c.connections(ctx)
}

// CloseConnection terminates one live connection through sing-box's API.
func (s *SingBox) CloseConnection(ctx context.Context, apiAddr, secret, id string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.closeConnection(ctx, id)
}

// LocalEndpoint discovers the HTTP/SOCKS listeners from the generated runtime
// JSON without contacting the core.
func (s *SingBox) LocalEndpoint(runtimePath string) (model.ProxyEndpoint, error) {
	return singBoxLocalEndpoint(runtimePath)
}
