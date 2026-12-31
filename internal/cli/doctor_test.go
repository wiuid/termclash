package cli

import (
	"context"
	"github.com/termclash/termclash/internal/model"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestProbeUsesOnlyProxy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "example.invalid" {
			t.Error("wrong probe destination")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	target, _ := url.Parse("http://example.invalid/")
	if got := probe(context.Background(), model.ProxyEndpoint{HTTP: srv.URL}, target); !strings.Contains(got, "204") {
		t.Fatal(got)
	}
	if got := probe(context.Background(), model.ProxyEndpoint{}, target); !strings.HasPrefix(got, "WARN") {
		t.Fatal(got)
	}
}
