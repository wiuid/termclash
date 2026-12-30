package adapter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

func writeRuntimeConfig(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write runtime config: %v", err)
	}
	return path
}

func requireFailedPreconditionWithHint(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected an error, got nil", what)
	}
	ae, ok := apperr.As(err)
	if !ok || ae.Code != apperr.CodeFailedPrecondition {
		t.Fatalf("%s: error = %v, want failed_precondition", what, err)
	}
	if ae.Hint == "" {
		t.Errorf("%s: failed_precondition error has no actionable hint: %#v", what, ae)
	}
}

func TestMihomoLocalEndpoint(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantHTTP  string
		wantSOCKS string
	}{
		{
			name:      "mixed port serves both and wins over separate ports",
			content:   "mode: rule\nmixed-port: 7890\nport: 7891\nsocks-port: 7892\nexternal-controller: 127.0.0.1:9090\n",
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
		{
			name:      "separate port and socks-port",
			content:   "port: 7890\nsocks-port: 1080\n",
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:1080",
		},
		{
			name:     "http only",
			content:  "port: 8080\n",
			wantHTTP: "http://127.0.0.1:8080",
		},
		{
			name:      "socks only",
			content:   "socks-port: 1080\n",
			wantSOCKS: "socks5h://127.0.0.1:1080",
		},
		{
			name:      "wildcard bind address still advertises loopback only",
			content:   "allow-lan: true\nbind-address: '0.0.0.0'\nmixed-port: 7890\n",
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRuntimeConfig(t, "runtime.yaml", tc.content)
			got, err := mihomoLocalEndpoint(path)
			if err != nil {
				t.Fatalf("mihomoLocalEndpoint: %v", err)
			}
			want := model.ProxyEndpoint{HTTP: tc.wantHTTP, SOCKS: tc.wantSOCKS}
			if got != want {
				t.Fatalf("endpoint = %#v, want %#v", got, want)
			}
		})
	}
}

func TestMihomoLocalEndpointRejectsMissingOrUnusableListeners(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "no listener keys", content: "mode: rule\nrules:\n  - MATCH,DIRECT\n"},
		{name: "all zero", content: "mixed-port: 0\nport: 0\nsocks-port: 0\n"},
		{name: "out of range port", content: "mixed-port: 70000\n"},
		{name: "negative port", content: "port: -1\n"},
		{name: "empty file", content: ""},
		{name: "null ports", content: "mixed-port: null\nport: ~\n"},
		{name: "malformed yaml", content: "mixed-port: [unclosed\n"},
		{name: "root is not a mapping", content: "- mixed-port: 7890\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRuntimeConfig(t, "runtime.yaml", tc.content)
			got, err := mihomoLocalEndpoint(path)
			requireFailedPreconditionWithHint(t, err, "mihomoLocalEndpoint")
			if got != (model.ProxyEndpoint{}) {
				t.Errorf("endpoint on error = %#v, want zero value", got)
			}
		})
	}
}

func TestSingBoxLocalEndpoint(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantHTTP  string
		wantSOCKS string
	}{
		{
			name:      "mixed inbound on loopback",
			content:   `{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":7890}]}`,
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
		{
			name:      "mixed inbound without listen binds all interfaces",
			content:   `{"inbounds":[{"type":"mixed","listen_port":7890}]}`,
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
		{
			name:      "mixed inbound with ipv4 wildcard",
			content:   `{"inbounds":[{"type":"mixed","listen":"0.0.0.0","listen_port":7890}]}`,
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
		{
			name:      "mixed inbound with ipv6 wildcard",
			content:   `{"inbounds":[{"type":"mixed","listen":"::","listen_port":7890}]}`,
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
		{
			name:      "mixed inbound on ipv6 loopback",
			content:   `{"inbounds":[{"type":"mixed","listen":"::1","listen_port":7890}]}`,
			wantHTTP:  "http://[::1]:7890",
			wantSOCKS: "socks5h://[::1]:7890",
		},
		{
			name:      "bracketed ipv6 loopback inbound",
			content:   `{"inbounds":[{"type":"http","listen":"[::1]","listen_port":8080}]}`,
			wantHTTP:  "http://[::1]:8080",
			wantSOCKS: "",
		},
		{
			name:      "separate http and socks inbounds",
			content:   `{"inbounds":[{"type":"http","listen":"127.0.0.1","listen_port":8080},{"type":"socks","listen":"::1","listen_port":1080}]}`,
			wantHTTP:  "http://127.0.0.1:8080",
			wantSOCKS: "socks5h://[::1]:1080",
		},
		{
			name:      "first mixed inbound wins",
			content:   `{"inbounds":[{"type":"mixed","listen_port":7890},{"type":"mixed","listen_port":7891}]}`,
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:7890",
		},
		{
			name:      "first available inbound per protocol",
			content:   `{"inbounds":[{"type":"socks","listen_port":1080},{"type":"mixed","listen_port":7890}]}`,
			wantHTTP:  "http://127.0.0.1:7890",
			wantSOCKS: "socks5h://127.0.0.1:1080",
		},
		{
			name:     "unrelated inbounds are ignored",
			content:  `{"inbounds":[{"type":"tun","listen_port":1},{"type":"vmess","listen_port":2},{"type":"http","listen":"127.0.0.1","listen_port":8080}]}`,
			wantHTTP: "http://127.0.0.1:8080",
		},
		{
			name:     "zero listen_port is skipped",
			content:  `{"inbounds":[{"type":"mixed","listen_port":0},{"type":"http","listen":"127.0.0.1","listen_port":8080}]}`,
			wantHTTP: "http://127.0.0.1:8080",
		},
		{
			name:     "explicit non-loopback listen address is skipped",
			content:  `{"inbounds":[{"type":"mixed","listen":"192.168.1.10","listen_port":7890},{"type":"http","listen":"127.0.0.1","listen_port":8080}]}`,
			wantHTTP: "http://127.0.0.1:8080",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRuntimeConfig(t, "runtime.json", tc.content)
			got, err := singBoxLocalEndpoint(path)
			if err != nil {
				t.Fatalf("singBoxLocalEndpoint: %v", err)
			}
			want := model.ProxyEndpoint{HTTP: tc.wantHTTP, SOCKS: tc.wantSOCKS}
			if got != want {
				t.Fatalf("endpoint = %#v, want %#v", got, want)
			}
		})
	}
}

func TestSingBoxLocalEndpointRejectsMissingOrUnusableListeners(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "no inbounds key", content: `{}`},
		{name: "empty inbounds", content: `{"inbounds":[]}`},
		{name: "only unrelated inbound types", content: `{"inbounds":[{"type":"tun","listen_port":7890},{"type":"direct","listen_port":8080}]}`},
		{name: "only zero listen_port", content: `{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":0}]}`},
		{name: "only out of range listen_port", content: `{"inbounds":[{"type":"mixed","listen_port":70000}]}`},
		{name: "only non-loopback listen address", content: `{"inbounds":[{"type":"mixed","listen":"192.168.1.10","listen_port":7890}]}`},
		{name: "empty file", content: ``},
		{name: "malformed json", content: `{"inbounds":[`},
		{name: "inbounds is not an array", content: `{"inbounds":{"type":"mixed","listen_port":7890}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRuntimeConfig(t, "runtime.json", tc.content)
			got, err := singBoxLocalEndpoint(path)
			requireFailedPreconditionWithHint(t, err, "singBoxLocalEndpoint")
			if got != (model.ProxyEndpoint{}) {
				t.Errorf("endpoint on error = %#v, want zero value", got)
			}
		})
	}
}

func TestLocalEndpointMissingRuntimeFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	if _, err := mihomoLocalEndpoint(missing); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("mihomo missing runtime: got %v, want failed_precondition", err)
	} else {
		requireFailedPreconditionWithHint(t, err, "mihomo missing runtime")
	}
	if _, err := singBoxLocalEndpoint(missing); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("sing-box missing runtime: got %v, want failed_precondition", err)
	} else {
		requireFailedPreconditionWithHint(t, err, "sing-box missing runtime")
	}
}

func TestLocalEndpointEmptyRuntimePath(t *testing.T) {
	if _, err := mihomoLocalEndpoint(""); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("mihomo empty path: got %v, want failed_precondition", err)
	}
	if _, err := singBoxLocalEndpoint("   "); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("sing-box blank path: got %v, want failed_precondition", err)
	}
}

func TestLocalEndpointThroughAdapters(t *testing.T) {
	mihomoPath := writeRuntimeConfig(t, "runtime.yaml", "mixed-port: 7890\n")
	got, err := NewMihomo().LocalEndpoint(mihomoPath)
	if err != nil {
		t.Fatalf("Mihomo.LocalEndpoint: %v", err)
	}
	if got.HTTP != "http://127.0.0.1:7890" || got.SOCKS != "socks5h://127.0.0.1:7890" {
		t.Errorf("Mihomo.LocalEndpoint = %#v", got)
	}

	singBoxPath := writeRuntimeConfig(t, "runtime.json", `{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":7890}]}`)
	got, err = NewSingBox().LocalEndpoint(singBoxPath)
	if err != nil {
		t.Fatalf("SingBox.LocalEndpoint: %v", err)
	}
	if got.HTTP != "http://127.0.0.1:7890" || got.SOCKS != "socks5h://127.0.0.1:7890" {
		t.Errorf("SingBox.LocalEndpoint = %#v", got)
	}

	if _, err := NewMihomo().LocalEndpoint(filepath.Join(t.TempDir(), "missing.yaml")); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("Mihomo.LocalEndpoint missing file: got %v, want failed_precondition", err)
	}
	if _, err := NewSingBox().LocalEndpoint(""); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("SingBox.LocalEndpoint empty path: got %v, want failed_precondition", err)
	}
}

func TestListenAllowsLoopback(t *testing.T) {
	cases := map[string]bool{
		"":                  true,
		"127.0.0.1":         true,
		"127.0.0.2":         true,
		"127.0.0.1:7890":    true,
		"::1":               true,
		"[::1]":             true,
		"[::1]:7890":        true,
		"localhost":         true,
		"LOCALHOST":         true,
		"0.0.0.0":           true,
		"::":                true,
		"192.168.1.10":      false,
		"192.168.1.10:7890": false,
		"[fe80::1]":         false,
		"example.com":       false,
		"10.0.0.1":          false,
	}
	for listen, want := range cases {
		if got := listenAllowsLoopback(listen); got != want {
			t.Errorf("listenAllowsLoopback(%q) = %v, want %v", listen, got, want)
		}
	}
}
