package adapter

import (
	"bytes"
	"encoding/json"
	"net/netip"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"gopkg.in/yaml.v3"
)

const TUNDevice = "tc-tun0"

// TUNConfig works only on the private, injected runtime copy. The managed
// interface is separate from any TUN configured by the profile owner.
func TUNConfig(core model.CoreType, data []byte, exclude string) ([]byte, error) {
	route := exclude != ""
	var bypass []string
	if route {
		ip, err := netip.ParseAddr(exclude)
		if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLoopback() {
			return nil, apperr.New(apperr.CodeInvalidArgument, "a valid remote management IP is required")
		}
		bypass = []string{netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()).String()}
	}
	conflict := apperr.New(apperr.CodeFailedPrecondition, "profile already manages a TUN interface")
	invalid := apperr.New(apperr.CodeValidationFailed, "invalid TUN source configuration")
	var cfg map[string]any
	if core == model.CoreMihomo {
		if yaml.Unmarshal(data, &cfg) != nil || cfg == nil {
			return nil, invalid
		}
		if t, ok := cfg["tun"].(map[string]any); ok && t["enable"] == true {
			return nil, conflict
		}
		tun := map[string]any{"enable": true, "device": TUNDevice, "stack": "system", "auto-route": route, "auto-detect-interface": route, "auto-redirect": false}
		if route {
			tun["route-exclude-address"] = bypass
		}
		cfg["tun"] = tun
		return yaml.Marshal(cfg)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if core != model.CoreSingBox || dec.Decode(&cfg) != nil || cfg == nil {
		return nil, invalid
	}
	in, _ := cfg["inbounds"].([]any)
	for _, item := range in {
		v, _ := item.(map[string]any)
		if v["type"] == "tun" {
			return nil, conflict
		}
	}
	tun := map[string]any{"type": "tun", "tag": "termclash-tun", "interface_name": TUNDevice, "address": []string{"172.29.255.1/30"}, "auto_route": route, "stack": "system"}
	if route {
		tun["route_exclude_address"] = bypass
		routes, err := objectField(cfg, "route")
		if err != nil {
			return nil, invalid
		}
		routes["auto_detect_interface"] = true
	}
	cfg["inbounds"] = append(in, tun)
	return json.Marshal(cfg)
}
