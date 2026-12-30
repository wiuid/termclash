package adapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/termclash/termclash/internal/apperr"
)

var _ ModeController = (*Mihomo)(nil)

func TestSingBoxDoesNotImplementModeController(t *testing.T) {
	if _, ok := any(NewSingBox()).(ModeController); ok {
		t.Fatal("sing-box must not implement ModeController: its Clash-compatible API does not expose Clash mode switching")
	}
}

func modeTestAddr(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestMihomoModeReadsAuthenticatedConfigs(t *testing.T) {
	var requests atomic.Int32
	addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer mode-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/configs" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"mode":"global","port":7890,"mixed-port":7890,"allow-lan":false}`))
	})

	mode, err := NewMihomo().Mode(context.Background(), addr, "mode-secret")
	if err != nil {
		t.Fatalf("Mode: %v", err)
	}
	if mode != "global" {
		t.Fatalf("Mode = %q, want global", mode)
	}
	if _, err := NewMihomo().Mode(context.Background(), addr, "wrong"); err == nil {
		t.Fatal("Mode with a wrong secret should fail")
	}
}

func TestMihomoModeNormalisesReturnedMode(t *testing.T) {
	addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"mode":" Rule "}`))
	})
	mode, err := NewMihomo().Mode(context.Background(), addr, "sec")
	if err != nil {
		t.Fatalf("Mode: %v", err)
	}
	if mode != "rule" {
		t.Errorf("Mode = %q, want normalised lowercase rule", mode)
	}
}

func TestMihomoSetModePatchesConfigs(t *testing.T) {
	var requests atomic.Int32
	var seenMethod, seenPath, seenMode string
	addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer mode-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		seenMethod, seenPath = r.Method, r.URL.Path
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode PATCH body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		seenMode, _ = body["mode"].(string)
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", r.Header.Get("Content-Type"))
		}
		w.WriteHeader(http.StatusNoContent)
	})

	if err := NewMihomo().SetMode(context.Background(), addr, "mode-secret", "global"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if seenMethod != http.MethodPatch || seenPath != "/configs" || seenMode != "global" {
		t.Errorf("unexpected config request: %s %s mode=%q", seenMethod, seenPath, seenMode)
	}

	// Only lowercase rule/global/direct are valid; rejected modes never reach the core.
	before := requests.Load()
	for _, bad := range []string{"", "Rule", "GLOBAL", "rule ", " rule", "script", "rules", "direct;rm"} {
		err := NewMihomo().SetMode(context.Background(), addr, "mode-secret", bad)
		if !isCode(err, apperr.CodeInvalidArgument) {
			t.Errorf("SetMode(%q) = %v, want invalid_argument", bad, err)
		}
	}
	if requests.Load() != before {
		t.Errorf("invalid modes reached the core API: requests grew from %d to %d", before, requests.Load())
	}
}

func TestMihomoModeAndSetModeMapErrors(t *testing.T) {
	t.Run("configs GET 500", func(t *testing.T) {
		addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"configs unavailable"}`))
		})
		if _, err := NewMihomo().Mode(context.Background(), addr, "sec"); !isCode(err, apperr.CodeFailedPrecondition) {
			t.Errorf("500 from GET /configs: got %v, want failed_precondition", err)
		}
	})
	t.Run("configs malformed json", func(t *testing.T) {
		addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"mode":`))
		})
		if _, err := NewMihomo().Mode(context.Background(), addr, "sec"); err == nil {
			t.Fatal("malformed /configs JSON should fail")
		}
	})
	t.Run("configs missing mode", func(t *testing.T) {
		addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"port":7890}`))
		})
		if _, err := NewMihomo().Mode(context.Background(), addr, "sec"); !isCode(err, apperr.CodeFailedPrecondition) {
			t.Errorf("missing mode: got %v, want failed_precondition", err)
		}
	})
	t.Run("configs PATCH 400", func(t *testing.T) {
		addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"invalid mode"}`))
		})
		if err := NewMihomo().SetMode(context.Background(), addr, "sec", "rule"); !isCode(err, apperr.CodeFailedPrecondition) {
			t.Errorf("400 from PATCH /configs: got %v, want failed_precondition", err)
		}
	})
	t.Run("configs PATCH 401", func(t *testing.T) {
		addr := modeTestAddr(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
		})
		if err := NewMihomo().SetMode(context.Background(), addr, "wrong", "rule"); !isCode(err, apperr.CodeFailedPrecondition) {
			t.Errorf("401 from PATCH /configs: got %v, want failed_precondition", err)
		}
	})
}
