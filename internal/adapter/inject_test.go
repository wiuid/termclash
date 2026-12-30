package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/model"
)

func TestInjectMihomoReplacesOnlyControllerSurface(t *testing.T) {
	src := []byte(`mixed-port: 7890
external-controller: 0.0.0.0:9090
secret: old-secret
external-controller-tls: 0.0.0.0:9443
external-ui: /tmp/ui
mode: rule
rules:
  - MATCH,DIRECT
`)
	out, err := injectMihomo(src, 19123, "new-secret")
	if err != nil {
		t.Fatalf("injectMihomo: %v", err)
	}
	text := string(out)
	for _, unwanted := range []string{"0.0.0.0:9090", "old-secret", "9443", "/tmp/ui"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("runtime config still contains %q:\n%s", unwanted, text)
		}
	}
	if !strings.Contains(text, "external-controller: 127.0.0.1:19123") || !strings.Contains(text, "secret: new-secret") {
		t.Errorf("runtime config did not get the loopback controller/secret:\n%s", text)
	}
	if !strings.Contains(text, "mixed-port: 7890") || !strings.Contains(text, "MATCH,DIRECT") {
		t.Errorf("unrelated configuration was lost:\n%s", text)
	}
	if string(src) == text {
		t.Fatal("source bytes were mutated")
	}
}

func TestInjectMihomoAppendsControllerWhenAbsent(t *testing.T) {
	out, err := injectMihomo([]byte("mode: rule\nrules:\n  - MATCH,DIRECT\n"), 19090, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "external-controller: 127.0.0.1:19090") {
		t.Fatalf("controller not appended: %s", out)
	}
}

func TestInjectMihomoRejectsNonMapping(t *testing.T) {
	for _, src := range []string{"", "- one\n- two\n", "just a string\n"} {
		if _, err := injectMihomo([]byte(src), 19090, "abc"); err == nil {
			t.Errorf("injectMihomo(%q) unexpectedly succeeded", src)
		}
	}
}

func TestInjectSingBoxInjectsClashAPIAndPreservesEverythingElse(t *testing.T) {
	src := []byte(`{
  "log": {"level": "warn"},
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "experimental": {
    "cache_file": {"enabled": true},
    "clash_api": {"external_controller": "0.0.0.0:9090", "secret": "old", "store_selected": true}
  }
}`)
	out, err := injectSingBox(src, 19124, "new-secret")
	if err != nil {
		t.Fatalf("injectSingBox: %v", err)
	}
	if strings.Contains(string(out), "0.0.0.0:9090") || strings.Contains(string(out), `"old"`) {
		t.Fatalf("public controller/old secret survived: %s", out)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatalf("runtime output is not JSON: %v", err)
	}
	exp := root["experimental"].(map[string]any)
	if exp["cache_file"] == nil {
		t.Error("existing experimental.cache_file was lost")
	}
	api := exp["clash_api"].(map[string]any)
	if api["external_controller"] != "127.0.0.1:19124" || api["secret"] != "new-secret" {
		t.Errorf("unexpected clash_api: %#v", api)
	}
	if api["store_selected"] != true {
		t.Error("existing clash_api.store_selected was lost")
	}
	outbounds := root["outbounds"].([]any)
	if len(outbounds) != 1 {
		t.Error("outbounds were modified")
	}
}

func TestInjectSingBoxCreatesExperimentalWhenAbsent(t *testing.T) {
	out, err := injectSingBox([]byte(`{"outbounds":[]}`), 19090, "s")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	api := root["experimental"].(map[string]any)["clash_api"].(map[string]any)
	if api["external_controller"] != "127.0.0.1:19090" || api["secret"] != "s" {
		t.Fatalf("unexpected injected API: %#v", api)
	}
}

func TestInjectSingBoxRejectsMalformedOrWrongShapes(t *testing.T) {
	cases := []string{
		``,
		`[]`,
		`{"experimental": []}`,
		`{"experimental": {"clash_api": "nope"}}`,
		`{"outbounds": []} trailing`,
	}
	for _, src := range cases {
		if _, err := injectSingBox([]byte(src), 19090, "s"); err == nil {
			t.Errorf("injectSingBox(%q) unexpectedly succeeded", src)
		}
	}
}

func TestBuildRuntimeWritesPrivateCopyAndLeavesSourceAlone(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.yaml")
	dest := filepath.Join(dir, "runtime.yaml")
	original := []byte("mixed-port: 7890\nexternal-controller: 0.0.0.0:9090\nrules:\n  - MATCH,DIRECT\n")
	if err := os.WriteFile(src, original, 0o600); err != nil {
		t.Fatal(err)
	}
	ad := NewMihomo()
	if err := ad.BuildRuntime(src, dest, 19090, "secret"); err != nil {
		t.Fatal(err)
	}
	gotSource, _ := os.ReadFile(src)
	if string(gotSource) != string(original) {
		t.Fatal("BuildRuntime modified the source profile")
	}
	gotRuntime, _ := os.ReadFile(dest)
	if strings.Contains(string(gotRuntime), "0.0.0.0:9090") || !strings.Contains(string(gotRuntime), "127.0.0.1:19090") {
		t.Fatalf("runtime config was not rewritten: %s", gotRuntime)
	}
	if info, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	} else if info.Mode().IsRegular() == false {
		t.Fatal("runtime config is not a regular file")
	}
	_ = model.CoreMihomo
}
