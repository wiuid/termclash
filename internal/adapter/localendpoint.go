package adapter

import (
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

// localProxyHost is the default loopback host advertised to clients. Wildcard
// listeners and bare hostnames use IPv4 loopback; explicit loopback binds keep
// their matching family so an IPv6-only listener remains reachable.
const localProxyHost = "127.0.0.1"

func validLocalPort(port int) bool { return port >= 1 && port <= 65535 }

func loopbackURL(scheme string, port int) string {
	return loopbackURLForHost(scheme, localProxyHost, port)
}

func loopbackURLForHost(scheme, host string, port int) string {
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func readRuntimeConfig(runtimePath string) ([]byte, error) {
	if strings.TrimSpace(runtimePath) == "" {
		return nil, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active core has no runtime config path"),
			"Restart the core so TermClash regenerates its runtime config.")
	}
	data, err := os.ReadFile(runtimePath)
	if err != nil {
		return nil, apperr.Hint(apperr.Wrap(apperr.CodeFailedPrecondition, err, "read runtime config"),
			"Restart the core so TermClash regenerates its runtime config.")
	}
	return data, nil
}

// mihomoRuntimePorts is the subset of the generated mihomo runtime YAML that
// determines the local proxy listeners.
type mihomoRuntimePorts struct {
	MixedPort int `yaml:"mixed-port"`
	Port      int `yaml:"port"`
	SocksPort int `yaml:"socks-port"`
}

// mihomoLocalEndpoint reads the loopback proxy listeners from the runtime YAML
// TermClash generated for mihomo. mixed-port serves both HTTP and SOCKS on the
// same port; otherwise port and socks-port are reported independently.
func mihomoLocalEndpoint(runtimePath string) (model.ProxyEndpoint, error) {
	data, err := readRuntimeConfig(runtimePath)
	if err != nil {
		return model.ProxyEndpoint{}, err
	}
	var cfg mihomoRuntimePorts
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return model.ProxyEndpoint{}, apperr.Hint(apperr.Wrap(apperr.CodeFailedPrecondition, err, "parse mihomo runtime YAML"),
			"Restart the core so TermClash regenerates a valid runtime config.")
	}
	var ep model.ProxyEndpoint
	if validLocalPort(cfg.MixedPort) {
		ep.HTTP = loopbackURL("http", cfg.MixedPort)
		ep.SOCKS = loopbackURL("socks5h", cfg.MixedPort)
	} else {
		if validLocalPort(cfg.Port) {
			ep.HTTP = loopbackURL("http", cfg.Port)
		}
		if validLocalPort(cfg.SocksPort) {
			ep.SOCKS = loopbackURL("socks5h", cfg.SocksPort)
		}
	}
	if ep.HTTP == "" && ep.SOCKS == "" {
		return model.ProxyEndpoint{}, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active mihomo runtime has no local HTTP/SOCKS proxy listener"),
			"Set mixed-port (or port and socks-port) in the profile's Clash config, then restart the core.")
	}
	return ep, nil
}

// singBoxRuntimeInbound is the subset of a sing-box inbound that determines a
// local proxy listener.
type singBoxRuntimeInbound struct {
	Type       string `json:"type"`
	Listen     string `json:"listen"`
	ListenPort int    `json:"listen_port"`
}

type singBoxRuntimeConfig struct {
	Inbounds []singBoxRuntimeInbound `json:"inbounds"`
}

func listenHost(listen string) string {
	listen = strings.TrimSpace(listen)
	if listen == "" || strings.EqualFold(listen, "localhost") {
		return ""
	}
	if h, _, err := net.SplitHostPort(listen); err == nil {
		return h
	}
	return strings.Trim(listen, "[]")
}

// listenAllowsLoopback reports whether a sing-box inbound bound to listen is
// reachable on a loopback address. An empty listen binds all interfaces;
// wildcard addresses include loopback; a specific non-loopback address does not.
func listenAllowsLoopback(listen string) bool {
	host := listenHost(listen)
	if host == "" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsUnspecified()
}

func loopbackHostForListen(listen string) string {
	host := listenHost(listen)
	if host == "" {
		return localProxyHost
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || ip.IsUnspecified() || !ip.IsLoopback() {
		return localProxyHost
	}
	return ip.String()
}

// singBoxLocalEndpoint reads the loopback proxy listeners from the runtime JSON
// TermClash generated for sing-box. Each endpoint comes from the first usable
// inbound that offers it; mixed inbounds offer both HTTP and SOCKS.
func singBoxLocalEndpoint(runtimePath string) (model.ProxyEndpoint, error) {
	data, err := readRuntimeConfig(runtimePath)
	if err != nil {
		return model.ProxyEndpoint{}, err
	}
	var cfg singBoxRuntimeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return model.ProxyEndpoint{}, apperr.Hint(apperr.Wrap(apperr.CodeFailedPrecondition, err, "parse sing-box runtime JSON"),
			"Restart the core so TermClash regenerates a valid runtime config.")
	}
	var ep model.ProxyEndpoint
	for _, in := range cfg.Inbounds {
		if !validLocalPort(in.ListenPort) || !listenAllowsLoopback(in.Listen) {
			continue
		}
		host := loopbackHostForListen(in.Listen)
		switch strings.ToLower(strings.TrimSpace(in.Type)) {
		case "mixed":
			if ep.HTTP == "" {
				ep.HTTP = loopbackURLForHost("http", host, in.ListenPort)
			}
			if ep.SOCKS == "" {
				ep.SOCKS = loopbackURLForHost("socks5h", host, in.ListenPort)
			}
		case "http":
			if ep.HTTP == "" {
				ep.HTTP = loopbackURLForHost("http", host, in.ListenPort)
			}
		case "socks":
			if ep.SOCKS == "" {
				ep.SOCKS = loopbackURLForHost("socks5h", host, in.ListenPort)
			}
		}
		if ep.HTTP != "" && ep.SOCKS != "" {
			break
		}
	}
	if ep.HTTP == "" && ep.SOCKS == "" {
		return model.ProxyEndpoint{}, apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "the active sing-box runtime has no local HTTP/SOCKS inbound"),
			"Add a mixed, http or socks inbound listening on 127.0.0.1 (or a wildcard address) with a non-zero listen_port, then restart the core.")
	}
	return ep, nil
}
