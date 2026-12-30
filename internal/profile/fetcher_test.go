package profile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/apperr"
)

func testFetch(t *testing.T, status int, body string, maxBytes int64) ([]byte, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("request has no User-Agent")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	f := &HTTPFetcher{Client: srv.Client(), MaxBytes: maxBytes}
	return f.Fetch(context.Background(), srv.URL+"/link?token=TOPSECRET")
}

func TestHTTPFetcherBoundsAndStatus(t *testing.T) {
	body, err := testFetch(t, 200, "payload", 100)
	if err != nil || string(body) != "payload" {
		t.Fatalf("success fetch: body=%q err=%v", body, err)
	}
	_, err = testFetch(t, 200, strings.Repeat("x", 20), 10)
	if !hasCode(err, apperr.CodeUpdateFailed) || !strings.Contains(err.Error(), "limit") {
		t.Errorf("oversize response error = %v", err)
	}
	_, err = testFetch(t, 502, "<html>bad gateway</html>", 1000)
	if !hasCode(err, apperr.CodeUpdateFailed) || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("status error = %v", err)
	}
	if strings.Contains(err.Error(), "TOPSECRET") {
		t.Errorf("URL token leaked in fetch error: %v", err)
	}
	_, err = testFetch(t, 200, "", 1000)
	if !hasCode(err, apperr.CodeUpdateFailed) {
		t.Errorf("empty response error = %v", err)
	}
}

func TestHTTPFetcherRejectsBadURLs(t *testing.T) {
	f := NewHTTPFetcher()
	for _, raw := range []string{"", "file:///etc/passwd", "ftp://example.test/x", "https://", "http://example.test/\nX"} {
		_, err := f.Fetch(context.Background(), raw)
		if !hasCode(err, apperr.CodeInvalidArgument) {
			t.Errorf("Fetch(%q) error = %v, want invalid_argument", raw, err)
		}
	}
}
