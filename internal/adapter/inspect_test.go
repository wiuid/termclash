package adapter

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestInspectEndpoints(t *testing.T) {
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dns/query":
			if r.URL.Query().Get("name") != "example.invalid" || r.URL.Query().Get("type") != "A" {
				t.Error("unexpected DNS arguments")
			}
			w.Write([]byte(`{"Status":0,"Answer":[{"TTL":10,"data":"192.0.2.1"}]}`))
		case "/rules":
			w.Write([]byte(`{"rules":[{"type":"Match","payload":"","proxy":"DIRECT"}]}`))
		default:
			t.Error("unexpected endpoint")
		}
	}, "")
	for input, want := range map[string]string{"": "DIRECT", "example.invalid": "192.0.2.1"} {
		rows, err := InspectMihomo(context.Background(), strings.TrimPrefix(c.baseURL, "http://"), "", input)
		if err != nil || !strings.Contains(strings.Join(rows, " "), want) {
			t.Fatalf("query failed: %v", err)
		}
	}
}
func TestControllerRefusesRedirect(t *testing.T) {
	c := testClashClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/next", 302)
	}, "")
	if _, _, err := c.do(context.Background(), http.MethodGet, "/rules", nil, nil); err == nil {
		t.Fatal("redirect accepted")
	}
}
