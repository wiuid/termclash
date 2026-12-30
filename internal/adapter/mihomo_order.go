package adapter

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// ProxyGroupOrder returns the proxy-groups names in the order declared by the
// subscription YAML that TermClash generated the runtime config from.
func (m *Mihomo) ProxyGroupOrder(runtimePath string) ([]string, error) {
	data, err := os.ReadFile(runtimePath)
	if err != nil {
		return nil, fmt.Errorf("read mihomo runtime config: %w", err)
	}
	var cfg struct {
		ProxyGroups []struct {
			Name string `yaml:"name"`
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse mihomo proxy-groups order: %w", err)
	}
	names := make([]string, 0, len(cfg.ProxyGroups))
	for _, g := range cfg.ProxyGroups {
		if name := strings.TrimSpace(g.Name); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}
