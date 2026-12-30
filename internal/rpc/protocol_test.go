package rpc

import (
	"encoding/json"
	"testing"
	"time"
)

func TestNewRequestMethodNamesAndTimeouts(t *testing.T) {
	cases := []struct {
		method string
		want   string
	}{
		{method: MethodRequestsSnapshot, want: "requests.snapshot"},
		{method: MethodRequestsClose, want: "requests.close"},
		{method: MethodProxyEndpoint, want: "proxy.endpoint"},
	}
	for _, tc := range cases {
		if tc.method != tc.want {
			t.Errorf("method constant = %q, want %q", tc.method, tc.want)
		}
		if got := MethodTimeout(tc.method); got != 30*time.Second {
			t.Errorf("MethodTimeout(%q) = %v, want default 30s", tc.method, got)
		}
	}
}

func TestRequestsCloseReusesIDParams(t *testing.T) {
	raw, err := json.Marshal(IDParams{ID: "conn/1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"id":"conn/1"}` {
		t.Errorf("IDParams JSON = %s, want {\"id\":\"conn/1\"}", raw)
	}
	var decoded IDParams
	if err := json.Unmarshal([]byte(`{"id":"conn-2"}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != "conn-2" {
		t.Errorf("decoded IDParams.ID = %q, want conn-2", decoded.ID)
	}
}

func TestDashboardAndSystemProxyMethodNamesAndTimeouts(t *testing.T) {
	cases := []struct {
		method string
		want   string
	}{
		{method: MethodDashboardSnapshot, want: "dashboard.snapshot"},
		{method: MethodProxyModeSet, want: "proxy.mode.set"},
		{method: MethodSystemProxySet, want: "system.proxy.set"},
	}
	for _, tc := range cases {
		if tc.method != tc.want {
			t.Errorf("method constant = %q, want %q", tc.method, tc.want)
		}
		if got := MethodTimeout(tc.method); got != 30*time.Second {
			t.Errorf("MethodTimeout(%q) = %v, want default 30s", tc.method, got)
		}
	}
}

func TestModeParamsAndSetSystemProxyParamsJSON(t *testing.T) {
	raw, err := json.Marshal(ModeParams{Mode: "global"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"mode":"global"}` {
		t.Errorf("ModeParams JSON = %s, want {\"mode\":\"global\"}", raw)
	}
	var mp ModeParams
	if err := json.Unmarshal([]byte(`{"mode":"direct"}`), &mp); err != nil {
		t.Fatal(err)
	}
	if mp.Mode != "direct" {
		t.Errorf("decoded ModeParams.Mode = %q, want direct", mp.Mode)
	}

	on, err := json.Marshal(SetSystemProxyParams{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(on) != `{"enabled":true}` {
		t.Errorf("SetSystemProxyParams(true) JSON = %s", on)
	}
	off, err := json.Marshal(SetSystemProxyParams{Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	// enabled is not omitempty: an explicit false must be sent so the daemon disables it.
	if string(off) != `{"enabled":false}` {
		t.Errorf("SetSystemProxyParams(false) JSON = %s, want {\"enabled\":false}", off)
	}
	var sp SetSystemProxyParams
	if err := json.Unmarshal([]byte(`{"enabled":true}`), &sp); err != nil {
		t.Fatal(err)
	}
	if !sp.Enabled {
		t.Errorf("decoded SetSystemProxyParams.Enabled = false, want true")
	}
}
