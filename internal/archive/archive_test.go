package archive

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/termclash/termclash/internal/paths"
)

func TestRoundTrip(t *testing.T) {
	root := t.TempDir()
	p := paths.New(root, "")
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"profiles/p_demo/config.yaml":                            "mode: rule",
		"profiles/p_demo/meta.json":                              `{"id":"p_demo","core_type":"mihomo"}`,
		"profiles/p_demo/backups/20260101T000000.000Z-00ff.yaml": "mode: direct",
		"profiles/p_demo/override.yaml":                          "mode: direct",
		"traffic.json":                                           "{}",
		"client/client.json":                                     `{"lang":"zh"}`,
	}
	for name, data := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p.StateFile, []byte(`{"active":null,"system_proxy":false,"last_profile_id":"p_demo","other":"omitted"}`), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "export.zip")
	if err := Create(p, filepath.Join(root, "client/client.json"), file); err != nil {
		t.Fatal(err)
	}
	if err := Create(p, "", file); err == nil {
		t.Fatal("overwrote backup")
	}
	dest := filepath.Join(root, "new")
	if err := Restore(file, dest); err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		path := filepath.Join(dest, name)
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("bad roundtrip: %s", name)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("insecure permissions")
		}
	}
	state, err := os.ReadFile(filepath.Join(dest, "state.json"))
	if err != nil || strings.Contains(string(state), "omitted") {
		t.Fatal("state not filtered")
	}
	if err := Restore(file, dest); err == nil {
		t.Fatal("overwrote existing directory")
	}
}
func TestRejectUntrustedArchives(t *testing.T) {
	for _, name := range []string{"../outside", "/absolute", "profiles/p_demo/../config.yaml", "cores/bin", "state.json", "manifest.json", "profiles/p_demo/meta.json"} {
		root := t.TempDir()
		file := filepath.Join(root, "bad.zip")
		f, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		w, _ := z.Create("manifest.json")
		w.Write([]byte(`{"format":"termclash-data-v1"}`))
		w, _ = z.Create(name)
		w.Write([]byte("{}"))
		z.Close()
		f.Close()
		dest := filepath.Join(root, "out")
		if Restore(file, dest) == nil {
			t.Fatalf("accepted %q", name)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("partial output remained")
		}
	}
}
