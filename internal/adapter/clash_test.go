package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

func testClashClient(t *testing.T, h http.HandlerFunc, secret string) *clashClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	c, err := newClashClient(addr, secret)
	if err != nil {
		t.Fatalf("newClashClient: %v", err)
	}
	t.Cleanup(func() { c.http.CloseIdleConnections() })
	return c
}

func requireAuth(t *testing.T, r *http.Request, secret string) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
		t.Errorf("Authorization = %q, want Bearer secret", got)
	}
}

func TestNewClashClientRejectsNonLoopback(t *testing.T) {
	if _, err := newClashClient("example.com:9090", "x"); err == nil {
		t.Fatal("non-loopback API address was accepted")
	}
}

func TestGroupsReportsRealCapabilitiesAndLatencyHistory(t *testing.T) {
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, "s3cret")
		if r.URL.Path != "/proxies" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"proxies":{
			"GLOBAL":{"name":"GLOBAL","type":"Selector","now":"Auto","all":["Auto","DIRECT"]},
			"Auto":{"name":"Auto","type":"URLTest","now":"HK","all":["HK","US","UNKNOWN","DEAD"]},
			"HK":{"name":"HK","type":"Vmess","history":[{"delay":40},{"delay":88}]},
			"US":{"name":"US","type":"Trojan","alive":false},
			"DEAD":{"name":"DEAD","type":"Trojan","history":[{"delay":40},{"delay":0}]},
			"UNKNOWN":{"name":"UNKNOWN","type":"Vmess"},
			"DIRECT":{"name":"DIRECT","type":"Direct"}
		}}`))
	}, "s3cret")
	snap, err := c.groups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Available {
		t.Fatal("snapshot should be marked available")
	}
	if len(snap.Groups) != 2 {
		t.Fatalf("got %d groups, want 2: %#v", len(snap.Groups), snap.Groups)
	}
	if snap.Groups[0].Name != "GLOBAL" || !snap.Groups[0].Selectable {
		t.Errorf("GLOBAL should be first and selectable: %#v", snap.Groups[0])
	}
	if snap.Groups[1].Name != "Auto" || snap.Groups[1].Selectable {
		t.Errorf("URLTest group must not be marked manually selectable: %#v", snap.Groups[1])
	}
	hk := snap.Groups[1].Nodes[0]
	if hk.Name != "HK" || hk.Latency != 88 || !hk.Alive || hk.Status != model.ProxyNodeAlive {
		t.Errorf("latest history was not mapped to HK: %#v", hk)
	}
	us := snap.Groups[1].Nodes[1]
	if us.Name != "US" || us.Latency != -1 || us.Alive || us.Status != model.ProxyNodeFailed {
		t.Errorf("explicitly dead US should be failed with latency -1: %#v", us)
	}
	unknown := snap.Groups[1].Nodes[2]
	if unknown.Name != "UNKNOWN" || unknown.Latency != -1 || unknown.Alive || unknown.Status != model.ProxyNodeUnknown {
		t.Errorf("node without alive/history should remain unknown: %#v", unknown)
	}
	dead := snap.Groups[1].Nodes[3]
	if dead.Name != "DEAD" || dead.Latency != -1 || dead.Alive || dead.Status != model.ProxyNodeFailed {
		t.Errorf("latest zero delay should be failed: %#v", dead)
	}
	if snap.Groups[0].Nodes[0].Type != "URLTest" || !model.IsProxyGroupType(snap.Groups[0].Nodes[0].Type) {
		t.Errorf("nested URLTest group should remain identifiable: %#v", snap.Groups[0].Nodes[0])
	}
}

func TestSelectProxyUsesPutAndReportsUnsupportedGroup(t *testing.T) {
	var seenMethod, seenPath, seenBody string
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, "sec")
		seenMethod, seenPath = r.Method, r.URL.Path
		if r.URL.Path == "/proxies/missing" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"resource not found"}`))
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		seenBody = body["name"]
		w.WriteHeader(http.StatusNoContent)
	}, "sec")
	if err := c.selectProxy(context.Background(), "GLOBAL", "HK"); err != nil {
		t.Fatal(err)
	}
	if seenMethod != http.MethodPut || seenPath != "/proxies/GLOBAL" || seenBody != "HK" {
		t.Errorf("unexpected select request: %s %s body=%q", seenMethod, seenPath, seenBody)
	}
	err := c.selectProxy(context.Background(), "missing", "HK")
	if err == nil {
		t.Fatal("expected error for missing group")
	}
	ae, ok := apperr.As(err)
	if !ok || ae.Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed_precondition, got %#v", err)
	}
}

func TestProxyDelayUsesConfiguredURLAndMapsErrors(t *testing.T) {
	var gotPath, gotURL, gotTimeout string
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, "sec")
		gotPath, gotURL, gotTimeout = r.URL.EscapedPath(), r.URL.Query().Get("url"), r.URL.Query().Get("timeout")
		switch r.URL.Path {
		case "/proxies/HK/delay":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"delay":123}`))
		case "/proxies/slow/delay":
			w.WriteHeader(http.StatusGatewayTimeout)
			_, _ = w.Write([]byte(`{"message":"proxy test timeout"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
		}
	}, "sec")
	testURL := "https://example.com/generate_204"
	delay, err := c.testProxy(context.Background(), "HK", testURL)
	if err != nil || delay != 123 {
		t.Fatalf("delay=%d err=%v", delay, err)
	}
	if gotURL != testURL || gotTimeout != "5000" || gotPath != "/proxies/HK/delay" {
		t.Errorf("unexpected delay request: path=%q url=%q timeout=%q", gotPath, gotURL, gotTimeout)
	}
	if _, err := c.testProxy(context.Background(), "slow", ""); err == nil {
		t.Fatal("504 should be an error")
	}
	if _, err := c.testProxy(context.Background(), "nope", ""); !isCode(err, apperr.CodeNotFound) {
		t.Errorf("404 should map to not_found, got %v", err)
	}
	if _, err := c.testProxy(context.Background(), "HK", "file:///etc/passwd"); !isCode(err, apperr.CodeInvalidArgument) {
		t.Errorf("non-http test URL should be rejected, got %v", err)
	}
}

func TestHealthFallsBackToProxiesWhenVersionIsAbsent(t *testing.T) {
	var paths []string
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		requireAuth(t, r, "sec")
		switch r.URL.Path {
		case "/version":
			w.WriteHeader(http.StatusNotFound)
		case "/proxies":
			_, _ = w.Write([]byte(`{"proxies":{}}`))
		default:
			http.NotFound(w, r)
		}
	}, "sec")
	if err := c.health(context.Background()); err != nil {
		t.Fatalf("health fallback failed: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/version" || paths[1] != "/proxies" {
		t.Errorf("unexpected health path order: %v", paths)
	}
}

func TestHealthDoesNotFallBackOnUnauthorized(t *testing.T) {
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
	}, "wrong")
	if err := c.health(context.Background()); err == nil {
		t.Fatal("401 must not be treated as healthy")
	}
}

func TestRequestBodyQueryEncodingIsEscaped(t *testing.T) {
	u, err := url.Parse("https://www.gstatic.com/generate_204")
	if err != nil {
		t.Fatal(err)
	}
	_ = u
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.EscapedPath(), "A%2FB") {
			t.Errorf("group name slash was not path-escaped: %s", r.URL.EscapedPath())
		}
		w.WriteHeader(http.StatusNoContent)
	}, "sec")
	if err := c.selectProxy(context.Background(), "A/B", "n"); err != nil {
		t.Fatal(err)
	}
}

func isCode(err error, code apperr.Code) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Code == code
}
