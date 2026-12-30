package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
)

// Compile-time checks: both real adapters must keep implementing the optional
// capabilities while Adapter itself stays unchanged for existing fakes.
var (
	_ Inspector             = (*Mihomo)(nil)
	_ Inspector             = (*SingBox)(nil)
	_ LocalEndpointProvider = (*Mihomo)(nil)
	_ LocalEndpointProvider = (*SingBox)(nil)
)

func TestConnectionsMapsClashFieldsAndSortsNewestFirst(t *testing.T) {
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, "s3cret")
		if r.Method != http.MethodGet || r.URL.Path != "/connections" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"uploadTotal": 1000,
			"downloadTotal": 2000,
			"connections": [
				{
					"id": "oldest",
					"metadata": {
						"network": "tcp",
						"type": "HTTP",
						"host": "old.example",
						"destinationIP": "203.0.113.10",
						"destinationPort": 80,
						"sourceIP": "127.0.0.1",
						"sourcePort": "50001",
						"process": "curl",
						"processPath": "/usr/bin/curl"
					},
					"upload": 11,
					"download": 22,
					"start": "2025-01-01T08:00:00Z",
					"chains": ["GLOBAL", "DIRECT"],
					"rule": "MATCH",
					"rulePayload": "old.example"
				},
				{
					"id": "newest",
					"metadata": {
						"network": "udp",
						"type": "DNS",
						"host": "new.example",
						"destinationIP": "198.51.100.7",
						"destinationPort": "53",
						"sourceIP": "127.0.0.1",
						"sourcePort": 50003,
						"processPath": "/usr/bin/dig"
					},
					"upload": 33,
					"download": 44,
					"start": "2025-01-01T10:00:00.123456789Z",
					"chains": ["Proxy"],
					"rule": "DOMAIN",
					"rulePayload": "new.example"
				},
				{
					"id": "middle",
					"metadata": {"network": "tcp", "host": "mid.example"},
					"start": "2025-01-01T09:00:00Z"
				}
			]
		}`))
	}, "s3cret")

	snap, err := c.connections(context.Background())
	if err != nil {
		t.Fatalf("connections: %v", err)
	}
	if snap.UploadTotal != 1000 || snap.DownloadTotal != 2000 {
		t.Errorf("totals = %d/%d, want 1000/2000", snap.UploadTotal, snap.DownloadTotal)
	}
	if len(snap.Connections) != 3 {
		t.Fatalf("got %d connections, want 3: %#v", len(snap.Connections), snap.Connections)
	}
	// Newest first regardless of the order the core returned them in.
	ids := []string{snap.Connections[0].ID, snap.Connections[1].ID, snap.Connections[2].ID}
	if ids[0] != "newest" || ids[1] != "middle" || ids[2] != "oldest" {
		t.Fatalf("connection order = %v, want newest, middle, oldest", ids)
	}

	newest := snap.Connections[0]
	if newest.Network != "udp" || newest.Type != "DNS" || newest.Host != "new.example" ||
		newest.DestinationIP != "198.51.100.7" || newest.DestinationPort != 53 ||
		newest.SourceIP != "127.0.0.1" || newest.SourcePort != 50003 {
		t.Errorf("metadata not mapped for newest: %#v", newest)
	}
	if newest.Process != "/usr/bin/dig" {
		t.Errorf("processPath fallback not applied: %q", newest.Process)
	}
	if newest.Upload != 33 || newest.Download != 44 || newest.Rule != "DOMAIN" || newest.RulePayload != "new.example" {
		t.Errorf("counters/rule not mapped for newest: %#v", newest)
	}
	if len(newest.Chains) != 1 || newest.Chains[0] != "Proxy" {
		t.Errorf("chains not mapped for newest: %#v", newest.Chains)
	}
	wantNewestStart := time.Date(2025, 1, 1, 10, 0, 0, 123456789, time.UTC)
	if !newest.Start.Equal(wantNewestStart) {
		t.Errorf("newest start = %v, want %v", newest.Start, wantNewestStart)
	}

	middle := snap.Connections[1]
	if middle.Network != "tcp" || middle.Host != "mid.example" || middle.DestinationPort != 0 || middle.Upload != 0 {
		t.Errorf("missing fields should decode to zero values: %#v", middle)
	}
	if middle.Chains == nil || len(middle.Chains) != 0 {
		t.Errorf("missing chains should be a non-nil empty slice: %#v", middle.Chains)
	}

	oldest := snap.Connections[2]
	if oldest.Process != "curl" {
		t.Errorf("process name should win over processPath: %q", oldest.Process)
	}
	if oldest.SourceIP != "127.0.0.1" || oldest.SourcePort != 50001 ||
		oldest.DestinationIP != "203.0.113.10" || oldest.DestinationPort != 80 {
		t.Errorf("addresses not mapped for oldest: %#v", oldest)
	}
	if len(oldest.Chains) != 2 || oldest.Chains[0] != "GLOBAL" || oldest.Chains[1] != "DIRECT" {
		t.Errorf("chains not mapped for oldest: %#v", oldest.Chains)
	}
}

func TestConnectionsNormalisesMissingOrEmptyListToNonNilSlice(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		upload  int64
		down    int64
		wantLen int
	}{
		{name: "empty object", body: `{}`},
		{name: "null connections", body: `{"connections":null,"uploadTotal":5,"downloadTotal":6}`, upload: 5, down: 6},
		{name: "empty connections", body: `{"connections":[],"uploadTotal":7,"downloadTotal":8}`, upload: 7, down: 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
				requireAuth(t, r, "sec")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}, "sec")
			snap, err := c.connections(context.Background())
			if err != nil {
				t.Fatalf("connections: %v", err)
			}
			if snap.Connections == nil {
				t.Fatal("connections slice is nil, want non-nil empty slice")
			}
			if len(snap.Connections) != tc.wantLen {
				t.Errorf("len(connections) = %d, want %d", len(snap.Connections), tc.wantLen)
			}
			if snap.UploadTotal != tc.upload || snap.DownloadTotal != tc.down {
				t.Errorf("totals = %d/%d, want %d/%d", snap.UploadTotal, snap.DownloadTotal, tc.upload, tc.down)
			}
		})
	}
}

func TestConnectionsReportsAPIAndDecodeFailures(t *testing.T) {
	t.Run("non-2xx", func(t *testing.T) {
		c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
			requireAuth(t, r, "sec")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"connections unavailable"}`))
		}, "sec")
		_, err := c.connections(context.Background())
		if !isCode(err, apperr.CodeFailedPrecondition) {
			t.Fatalf("500 should map to failed_precondition, got %v", err)
		}
	})
	t.Run("malformed json", func(t *testing.T) {
		c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"connections":`))
		}, "sec")
		if _, err := c.connections(context.Background()); err == nil {
			t.Fatal("malformed JSON should be an error")
		}
	})
}

func TestCloseConnectionSendsPathEscapedDeleteAndMapsStatuses(t *testing.T) {
	var requests atomic.Int32
	var seenMethod, seenEscapedPath string
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		requireAuth(t, r, "sec")
		seenMethod, seenEscapedPath = r.Method, r.URL.EscapedPath()
		switch seenEscapedPath {
		case "/connections/" + "ok%2Fid%201":
			w.WriteHeader(http.StatusNoContent)
		case "/connections/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"connection not found"}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"boom"}`))
		}
	}, "sec")

	if err := c.closeConnection(context.Background(), "ok/id 1"); err != nil {
		t.Fatalf("closeConnection success: %v", err)
	}
	if seenMethod != http.MethodDelete {
		t.Errorf("method = %q, want DELETE", seenMethod)
	}
	if !strings.HasPrefix(seenEscapedPath, "/connections/") || !strings.Contains(seenEscapedPath, "ok%2Fid%201") {
		t.Errorf("id was not path-escaped into the URL: %q", seenEscapedPath)
	}

	if err := c.closeConnection(context.Background(), "missing"); !isCode(err, apperr.CodeNotFound) {
		t.Errorf("404 should map to not_found, got %v", err)
	}
	if err := c.closeConnection(context.Background(), "boom"); !isCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("500 should map to failed_precondition, got %v", err)
	}

	before := requests.Load()
	if err := c.closeConnection(context.Background(), ""); !isCode(err, apperr.CodeInvalidArgument) {
		t.Errorf("empty id should be invalid_argument, got %v", err)
	}
	if err := c.closeConnection(context.Background(), "   "); !isCode(err, apperr.CodeInvalidArgument) {
		t.Errorf("blank id should be invalid_argument, got %v", err)
	}
	if requests.Load() != before {
		t.Errorf("empty ids must not reach the core API; requests grew from %d to %d", before, requests.Load())
	}
}

func TestBothAdaptersExposeInspectorThroughAuthenticatedLocalClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer both-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/connections":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uploadTotal":12,"downloadTotal":34,"connections":[{"id":"c1","metadata":{"network":"tcp"},"start":"2025-01-01T00:00:00Z"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/connections/c1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")

	inspectors := []struct {
		name string
		ad   Inspector
	}{
		{name: "mihomo", ad: NewMihomo()},
		{name: "sing-box", ad: NewSingBox()},
	}
	for _, tc := range inspectors {
		t.Run(tc.name, func(t *testing.T) {
			snap, err := tc.ad.Connections(context.Background(), addr, "both-secret")
			if err != nil {
				t.Fatalf("Connections: %v", err)
			}
			if snap.UploadTotal != 12 || snap.DownloadTotal != 34 || len(snap.Connections) != 1 || snap.Connections[0].ID != "c1" {
				t.Fatalf("unexpected snapshot: %#v", snap)
			}
			if err := tc.ad.CloseConnection(context.Background(), addr, "both-secret", "c1"); err != nil {
				t.Fatalf("CloseConnection: %v", err)
			}
			// Wrong credentials must still fail: the client really authenticates.
			if _, err := tc.ad.Connections(context.Background(), addr, "wrong"); err == nil {
				t.Fatal("Connections with a wrong secret should fail")
			}
		})
	}
}
