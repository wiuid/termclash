package core

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tarGzipBytes(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fakeReleaseServer struct {
	srv        *httptest.Server
	archive    []byte
	assetHits  atomic.Int32
	releaseTag string
	assetName  string
	digest     string
}

func newFakeReleaseServer(t *testing.T, coreType model.CoreType, tag, assetName string, archive []byte, digest string) *fakeReleaseServer {
	t.Helper()
	f := &fakeReleaseServer{archive: archive, releaseTag: tag, assetName: assetName, digest: digest}
	mux := http.NewServeMux()
	mux.HandleFunc("/asset", func(w http.ResponseWriter, r *http.Request) {
		f.assetHits.Add(1)
		_, _ = w.Write(f.archive)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		repo := "MetaCubeX/mihomo"
		if coreType == model.CoreSingBox {
			repo = "SagerNet/sing-box"
		}
		base := "/repos/" + repo + "/releases/"
		if !strings.HasPrefix(r.URL.Path, base) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		rel := githubRelease{TagName: f.releaseTag, Assets: []releaseAsset{{
			Name:               f.assetName,
			BrowserDownloadURL: f.srv.URL + "/asset",
			Size:               int64(len(f.archive)),
			Digest:             f.digest,
		}}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rel)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func newInstallTestEnv(t *testing.T, coreType model.CoreType, payload []byte) (*Installer, model.CoreType) {
	t.Helper()
	p := paths.New(t.TempDir(), "")
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	adapters := map[model.CoreType]adapter.Adapter{coreType: newFakeCoreAdapter(coreType)}
	inst := NewInstaller(p, adapters, logger)
	inst.verifyBinary = func(ctx context.Context, ad adapter.Adapter, binary, ver string) error {
		data, err := os.ReadFile(binary)
		if err != nil {
			return err
		}
		if string(data) != string(payload) {
			t.Errorf("verification received %q, want %q", data, payload)
		}
		return nil
	}
	return inst, coreType
}

func TestInstallMihomoVerifiesDigestExtractsAndIsIdempotent(t *testing.T) {
	payload := []byte("FAKE-MIHOMO-BINARY")
	archive := gzipBytes(t, payload)
	sum := sha256.Sum256(archive)
	tag, ver := "v9.9.9", "9.9.9"
	_ = ver
	assetName := "mihomo-linux-amd64-" + tag + ".gz"
	release := newFakeReleaseServer(t, model.CoreMihomo, tag, assetName, archive, "sha256:"+hex.EncodeToString(sum[:]))
	inst, coreType := newInstallTestEnv(t, model.CoreMihomo, payload)
	inst.client = release.srv.Client()
	inst.apiBase = release.srv.URL
	inst.goos, inst.goarch = "linux", "amd64"

	result, err := inst.Install(context.Background(), coreType, "latest")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if result.Version != tag || result.AlreadyInstalled || !result.Verified || result.SHA256 == "" {
		t.Fatalf("unexpected install result: %#v", result)
	}
	data, err := os.ReadFile(result.BinaryPath)
	if err != nil || string(data) != string(payload) {
		t.Fatalf("installed binary = %q, err=%v", data, err)
	}
	versions, err := inst.ListVersions(model.CoreMihomo)
	if err != nil || len(versions) != 1 || versions[0] != tag {
		t.Fatalf("ListVersions = %v, err=%v", versions, err)
	}
	bin, gotVer, err := inst.BinaryFor(model.CoreMihomo)
	if err != nil || gotVer != tag || bin != result.BinaryPath {
		t.Fatalf("BinaryFor = %q %q %v", bin, gotVer, err)
	}
	if release.assetHits.Load() != 1 {
		t.Errorf("archive hit count after first install = %d", release.assetHits.Load())
	}
	again, err := inst.Install(context.Background(), coreType, "latest")
	if err != nil {
		t.Fatalf("second Install: %v", err)
	}
	if !again.AlreadyInstalled || !again.Verified || again.SHA256 != result.SHA256 {
		t.Fatalf("unexpected idempotent result: %#v", again)
	}
	if release.assetHits.Load() != 1 {
		t.Errorf("idempotent install re-downloaded the archive: hits=%d", release.assetHits.Load())
	}
}

func TestInstallSingBoxExtractsNestedTarGz(t *testing.T) {
	payload := []byte("FAKE-SING-BOX-BINARY")
	archive := tarGzipBytes(t, "sing-box-1.9.9-linux-amd64/sing-box", payload)
	sum := sha256.Sum256(archive)
	tag := "v1.9.9"
	assetName := "sing-box-1.9.9-linux-amd64.tar.gz"
	release := newFakeReleaseServer(t, model.CoreSingBox, tag, assetName, archive, "sha256:"+hex.EncodeToString(sum[:]))
	inst, coreType := newInstallTestEnv(t, model.CoreSingBox, payload)
	inst.client = release.srv.Client()
	inst.apiBase = release.srv.URL
	inst.goos, inst.goarch = "linux", "amd64"
	result, err := inst.Install(context.Background(), coreType, "1.9.9")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if result.Version != tag {
		t.Fatalf("version = %q, want %q", result.Version, tag)
	}
	data, _ := os.ReadFile(result.BinaryPath)
	if string(data) != string(payload) {
		t.Fatalf("extracted binary = %q", data)
	}
}

func TestInstallRejectsChecksumMismatchAndMissingDigest(t *testing.T) {
	payload := []byte("FAKE")
	archive := gzipBytes(t, payload)
	other := sha256.Sum256([]byte("different archive"))
	tag := "v9.9.9"
	assetName := "mihomo-linux-amd64-" + tag + ".gz"
	release := newFakeReleaseServer(t, model.CoreMihomo, tag, assetName, archive, "sha256:"+hex.EncodeToString(other[:]))
	inst, _ := newInstallTestEnv(t, model.CoreMihomo, payload)
	inst.client = release.srv.Client()
	inst.apiBase = release.srv.URL
	inst.goos, inst.goarch = "linux", "amd64"
	_, err := inst.Install(context.Background(), model.CoreMihomo, "latest")
	if codeOf(err) != "update_failed" {
		t.Fatalf("checksum mismatch error = %v", err)
	}
	versions, _ := inst.ListVersions(model.CoreMihomo)
	if len(versions) != 0 {
		t.Fatalf("tampered archive installed a version: %v", versions)
	}
	entries, _ := os.ReadDir(inst.paths.CoresDir)
	if len(entries) != 0 {
		t.Errorf("tampered install left temporary directories: %v", entries)
	}

	noDigest := newFakeReleaseServer(t, model.CoreMihomo, tag, assetName, archive, "")
	inst.client = noDigest.srv.Client()
	inst.apiBase = noDigest.srv.URL
	_, err = inst.Install(context.Background(), model.CoreMihomo, "latest")
	if codeOf(err) != "update_failed" {
		t.Fatalf("missing digest error = %v", err)
	}
	if noDigest.assetHits.Load() != 0 {
		t.Errorf("unverified archive was downloaded %d times", noDigest.assetHits.Load())
	}
}

func TestBinaryExtractionReaderBoundsMihomoDecompression(t *testing.T) {
	const limit = int64(16)
	src, err := binaryExtractionReader(model.CoreMihomo, bytes.NewReader(bytes.Repeat([]byte("A"), 128)), limit)
	if err != nil {
		t.Fatalf("binaryExtractionReader: %v", err)
	}
	data, err := io.ReadAll(src)
	if err != nil {
		t.Fatalf("read bounded stream: %v", err)
	}
	if int64(len(data)) != limit+1 {
		t.Fatalf("bounded reader returned %d bytes, want %d", len(data), limit+1)
	}
}

func TestVersionAndAssetHelpers(t *testing.T) {
	if got, err := normalizeVersionArg("latest"); err != nil || got != "latest" {
		t.Errorf("latest = %q, %v", got, err)
	}
	if got, err := normalizeVersionArg("1.2.3"); err != nil || got != "v1.2.3" {
		t.Errorf("bare semver = %q, %v", got, err)
	}
	for _, bad := range []string{"../v1", "v1", "v1.2.3; rm", "v1.2.3+meta"} {
		if _, err := normalizeVersionArg(bad); err == nil {
			t.Errorf("normalizeVersionArg(%q) unexpectedly succeeded", bad)
		}
	}
	got, err := assetFor(model.CoreMihomo, "v1.2.3", "linux", "amd64")
	if err != nil || got != "mihomo-linux-amd64-v1.2.3.gz" {
		t.Errorf("mihomo asset = %q, %v", got, err)
	}
	got, err = assetFor(model.CoreSingBox, "v1.2.3", "linux", "arm64")
	if err != nil || got != "sing-box-1.2.3-linux-arm64.tar.gz" {
		t.Errorf("sing-box arm64 asset = %q, %v", got, err)
	}
	if _, err := assetFor(model.CoreMihomo, "v1.2.3", "windows", "amd64"); err == nil {
		t.Error("non-Linux platform should be unsupported")
	}
	if compareVersions("v1.10.0", "v1.9.9") <= 0 || compareVersions("v1.2.3", "v1.2.3") != 0 || compareVersions("v1.2.3", "v1.2.4") >= 0 {
		t.Error("semver ordering is wrong")
	}
}
