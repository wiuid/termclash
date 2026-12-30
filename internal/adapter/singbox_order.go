package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/termclash/termclash/internal/model"
)

var _ ProxyGroupOrderer = (*SingBox)(nil)

// ProxyGroupOrder returns proxy-group tags in the order declared by the
// generated sing-box runtime JSON. The Clash-compatible /proxies response is a
// JSON map and loses this order, while the runtime outbounds array preserves it.
func (s *SingBox) ProxyGroupOrder(runtimePath string) ([]string, error) {
	data, err := os.ReadFile(runtimePath)
	if err != nil {
		return nil, fmt.Errorf("read sing-box runtime config: %w", err)
	}
	var cfg struct {
		Outbounds []struct {
			Tag  string `json:"tag"`
			Type string `json:"type"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse sing-box outbounds order: %w", err)
	}
	names := make([]string, 0, len(cfg.Outbounds))
	for _, outbound := range cfg.Outbounds {
		name := strings.TrimSpace(outbound.Tag)
		if name == "" || !model.IsProxyGroupType(outbound.Type) {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}
