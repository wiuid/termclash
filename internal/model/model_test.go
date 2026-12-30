package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConnectionSnapshotJSONShape(t *testing.T) {
	start := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)
	want := ConnectionSnapshot{
		UploadTotal:   1,
		DownloadTotal: 2,
		Connections: []Connection{{
			ID:              "conn-1",
			Network:         "tcp",
			Type:            "HTTP",
			Host:            "example.com",
			DestinationIP:   "1.2.3.4",
			DestinationPort: 443,
			SourceIP:        "127.0.0.1",
			SourcePort:      1234,
			Process:         "curl",
			Rule:            "MATCH",
			RulePayload:     "payload",
			Chains:          []string{"GLOBAL", "DIRECT"},
			Upload:          3,
			Download:        4,
			Start:           start,
		}},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"upload_total":1`, `"download_total":2`, `"connections":[`,
		`"id":"conn-1"`, `"network":"tcp"`, `"type":"HTTP"`, `"host":"example.com"`,
		`"destination_ip":"1.2.3.4"`, `"destination_port":443`,
		`"source_ip":"127.0.0.1"`, `"source_port":1234`,
		`"process":"curl"`, `"rule":"MATCH"`, `"rule_payload":"payload"`,
		`"chains":["GLOBAL","DIRECT"]`, `"upload":3`, `"download":4`,
		`"start":"2025-02-03T04:05:06Z"`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("snapshot JSON missing %s: %s", key, raw)
		}
	}
	var got ConnectionSnapshot
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round-trip = %#v, want %#v", got, want)
	}
}

func TestProxyEndpointJSONShape(t *testing.T) {
	raw, err := json.Marshal(ProxyEndpoint{HTTP: "http://127.0.0.1:7890", SOCKS: "socks5h://127.0.0.1:7890"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"http":"http://127.0.0.1:7890","socks":"socks5h://127.0.0.1:7890"}` {
		t.Errorf("ProxyEndpoint JSON = %s", raw)
	}
	raw, err = json.Marshal(ProxyEndpoint{})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{}` {
		t.Errorf("empty ProxyEndpoint JSON = %s, want {}", raw)
	}
}

func TestOperationResultJSONShape(t *testing.T) {
	raw, err := json.Marshal(OperationResult{Message: "connection closed", Changed: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"message":"connection closed","changed":true}` {
		t.Errorf("OperationResult JSON = %s", raw)
	}
}

func TestProfileQuotaJSONShape(t *testing.T) {
	p := Profile{
		ID: "p_abc123", Name: "quota",
		SubscriptionUpload: 100, SubscriptionDownload: 200,
		SubscriptionTotal: 1000, SubscriptionExpire: 1700000000,
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"subscription_upload":100`, `"subscription_download":200`,
		`"subscription_total":1000`, `"subscription_expire":1700000000`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("profile JSON missing %s: %s", key, raw)
		}
	}
	var decoded Profile
	if err := json.Unmarshal([]byte(`{"id":"p_x","subscription_upload":1,"subscription_download":2,"subscription_total":3,"subscription_expire":4}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SubscriptionUpload != 1 || decoded.SubscriptionDownload != 2 || decoded.SubscriptionTotal != 3 || decoded.SubscriptionExpire != 4 {
		t.Errorf("quota fields did not decode: %#v", decoded)
	}
	// Zero quota fields are omitted from stored metadata.
	empty, err := json.Marshal(Profile{ID: "p_y"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"subscription_upload", "subscription_download", "subscription_total", "subscription_expire"} {
		if strings.Contains(string(empty), key) {
			t.Errorf("zero quota field %s should be omitted: %s", key, empty)
		}
	}
}

func TestTrafficDashboardProxyModeAndSystemProxyJSONShape(t *testing.T) {
	start := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	want := DashboardSnapshot{
		Traffic: TrafficMonitor{
			Up: 10, Down: 20, UpPeak: 30, DownPeak: 40, UpTotal: 50, DownTotal: 60,
			Samples: []TrafficSample{{Time: start, Up: 1, Down: 2}},
		},
		Connections: ConnectionSnapshot{
			UploadTotal: 50, DownloadTotal: 60,
			Connections: []Connection{{ID: "c1"}},
		},
		Mode: ProxyMode{Supported: true, Mode: "rule", Modes: []string{"rule", "global", "direct"}},
		SystemProxy: SystemProxyStatus{
			Enabled: true, Applied: false, Path: "/etc/profile.d/termclash-proxy.sh", Reason: "no active core",
		},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"traffic":{`, `"connections":{`, `"mode":{`, `"system_proxy":{`,
		`"up":10`, `"down":20`, `"up_peak":30`, `"down_peak":40`, `"up_total":50`, `"down_total":60`,
		`"samples":[{"time":"2026-05-06T07:08:09Z","up":1,"down":2}]`,
		`"supported":true`, `"mode":"rule"`, `"modes":["rule","global","direct"]`,
		`"enabled":true`, `"applied":false`, `"path":"/etc/profile.d/termclash-proxy.sh"`, `"reason":"no active core"`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("dashboard JSON missing %s: %s", key, raw)
		}
	}
	var got DashboardSnapshot
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dashboard round-trip = %#v, want %#v", got, want)
	}

	// ProxyMode with no capability omits mode and carries the reason + known modes.
	unsupported, err := json.Marshal(ProxyMode{Supported: false, Modes: ProxyModes, Reason: "not supported"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(unsupported), `"mode":`) {
		t.Errorf("unsupported mode should omit mode field: %s", unsupported)
	}
	if !strings.Contains(string(unsupported), `"supported":false`) || !strings.Contains(string(unsupported), `"reason":"not supported"`) {
		t.Errorf("unsupported proxy mode JSON = %s", unsupported)
	}
}

func TestStatusNewFieldsJSONShape(t *testing.T) {
	st := Status{
		Version:       "test",
		LastProfileID: "p_last1",
		SystemProxy:   SystemProxyStatus{Enabled: true, Applied: true, Path: "/tmp/termclash-proxy.sh"},
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"last_profile_id":"p_last1"`,
		`"system_proxy":{"enabled":true,"applied":true,"path":"/tmp/termclash-proxy.sh"}`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("status JSON missing %s: %s", key, raw)
		}
	}
	// system_proxy is always present, with its path, even when disabled.
	empty, err := json.Marshal(Status{SystemProxy: SystemProxyStatus{Path: "/tmp/x.sh"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), "last_profile_id") {
		t.Errorf("empty last_profile_id should be omitted: %s", empty)
	}
	if !strings.Contains(string(empty), `"system_proxy":{"enabled":false,"applied":false,"path":"/tmp/x.sh"}`) {
		t.Errorf("system_proxy should always be present: %s", empty)
	}
}

func TestValidProxyMode(t *testing.T) {
	for _, mode := range []string{"rule", "global", "direct"} {
		if !ValidProxyMode(mode) {
			t.Errorf("ValidProxyMode(%q) = false, want true", mode)
		}
	}
	for _, mode := range []string{"", "Rule", "GLOBAL", "script", "rule ", " rule", "rules"} {
		if ValidProxyMode(mode) {
			t.Errorf("ValidProxyMode(%q) = true, want false", mode)
		}
	}
}
