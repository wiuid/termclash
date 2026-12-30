package adapter

import (
	"context"
	"os"

	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
)

// Mihomo is the adapter for MetaCubeX/mihomo (Clash Meta).
type Mihomo struct{}

func NewMihomo() *Mihomo { return &Mihomo{} }

func (m *Mihomo) Core() model.CoreType    { return model.CoreMihomo }
func (m *Mihomo) ConfigExtension() string { return "yaml" }
func (m *Mihomo) RunArgs(runtimePath, workDir string) []string {
	return []string{"-d", workDir, "-f", runtimePath}
}
func (m *Mihomo) VersionArgs() []string { return []string{"-v"} }

func (m *Mihomo) Validate(ctx context.Context, binary, configPath string) error {
	workDir, err := os.MkdirTemp("", "termclash-mihomo-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	out, _, err := runCombined(ctx, binary, "-t", "-d", workDir, "-f", configPath)
	if err != nil {
		return validationError(model.CoreMihomo, out, err)
	}
	return nil
}

func (m *Mihomo) BuildRuntime(sourcePath, destPath string, apiPort int, secret string) error {
	if err := checkPortAndSecret(apiPort, secret); err != nil {
		return err
	}
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return err
	}
	out, err := injectMihomo(data, apiPort, secret)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(destPath, out, 0o600)
}

func (m *Mihomo) Version(ctx context.Context, binary string) (string, error) {
	return commandVersion(ctx, binary, m.VersionArgs())
}

func (m *Mihomo) Health(ctx context.Context, apiAddr, secret string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.health(ctx)
}

func (m *Mihomo) ProxyGroups(ctx context.Context, apiAddr, secret string) (model.ProxySnapshot, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return model.ProxySnapshot{}, err
	}
	return c.groups(ctx)
}

func (m *Mihomo) SelectProxy(ctx context.Context, apiAddr, secret, group, node string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.selectProxy(ctx, group, node)
}

func (m *Mihomo) TestProxy(ctx context.Context, apiAddr, secret, name, testURL string) (int, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return 0, err
	}
	return c.testProxy(ctx, name, testURL)
}

// Connections lists live connections from mihomo's Clash-compatible API.
func (m *Mihomo) Connections(ctx context.Context, apiAddr, secret string) (model.ConnectionSnapshot, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return model.ConnectionSnapshot{}, err
	}
	return c.connections(ctx)
}

// CloseConnection terminates one live connection through mihomo's API.
func (m *Mihomo) CloseConnection(ctx context.Context, apiAddr, secret, id string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.closeConnection(ctx, id)
}

// LocalEndpoint discovers the HTTP/SOCKS listeners from the generated runtime
// YAML without contacting the core.
func (m *Mihomo) LocalEndpoint(runtimePath string) (model.ProxyEndpoint, error) {
	return mihomoLocalEndpoint(runtimePath)
}

// Mode reads mihomo's current routing mode from its Clash-compatible API.
func (m *Mihomo) Mode(ctx context.Context, apiAddr, secret string) (string, error) {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return "", err
	}
	return c.mode(ctx)
}

// SetMode switches mihomo's routing mode between rule, global and direct.
func (m *Mihomo) SetMode(ctx context.Context, apiAddr, secret, mode string) error {
	c, err := newClashClient(apiAddr, secret)
	if err != nil {
		return err
	}
	return c.setMode(ctx, mode)
}
