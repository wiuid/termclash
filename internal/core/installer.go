package core

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/safety"
	"github.com/termclash/termclash/internal/version"
)

const (
	maxArchiveBytes = 256 << 20
	maxBinaryBytes  = 512 << 20
	githubAPIBase   = "https://api.github.com"
)

var versionPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$`)
var digestPattern = regexp.MustCompile(`^sha256:([0-9a-fA-F]{64})$`)

// Installer downloads official release archives, verifies the SHA-256 digest
// published in GitHub's release metadata, extracts the binary and proves that
// it executes before making the version available.
type Installer struct {
	paths    paths.Paths
	adapters map[model.CoreType]adapter.Adapter
	logger   *slog.Logger
	client   *http.Client
	apiBase  string
	goos     string
	goarch   string
	now      func() time.Time
	mu       sync.Mutex

	// verifyBinary is replaceable in tests; nil uses the core adapter's
	// version command. Tests cannot execute Linux binaries on other hosts.
	verifyBinary func(ctx context.Context, ad adapter.Adapter, binary, version string) error
}

type installedMeta struct {
	Core          model.CoreType `json:"core"`
	Version       string         `json:"version"`
	BinarySHA256  string         `json:"binary_sha256"`
	ArchiveSHA256 string         `json:"archive_sha256"`
	Asset         string         `json:"asset"`
	InstalledAt   time.Time      `json:"installed_at"`
	BinarySize    int64          `json:"binary_size"`
}

// NewInstaller constructs the production installer.
func NewInstaller(p paths.Paths, adapters map[model.CoreType]adapter.Adapter, logger *slog.Logger) *Installer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Installer{
		paths:    p,
		adapters: adapters,
		logger:   logger,
		client:   &http.Client{Transport: http.DefaultTransport},
		apiBase:  githubAPIBase,
		goos:     runtime.GOOS,
		goarch:   runtime.GOARCH,
		now:      time.Now,
	}
}

func normalizeVersionArg(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "latest") {
		return "latest", nil
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !versionPattern.MatchString(v) {
		return "", apperr.New(apperr.CodeInvalidArgument, "invalid core version %q (expected latest or a tag like v1.2.3)", v)
	}
	return v, nil
}

func repoFor(core model.CoreType) (string, error) {
	switch core {
	case model.CoreMihomo:
		return "MetaCubeX/mihomo", nil
	case model.CoreSingBox:
		return "SagerNet/sing-box", nil
	default:
		return "", apperr.New(apperr.CodeUnsupported, "core %q is not supported", core)
	}
}

func assetFor(core model.CoreType, version, goos, goarch string) (string, error) {
	if goos != "linux" {
		return "", apperr.New(apperr.CodeUnsupported, "TermClash core installation currently supports Linux only (host is %s)", goos)
	}
	if goarch != "amd64" && goarch != "arm64" {
		return "", apperr.New(apperr.CodeUnsupported, "unsupported CPU architecture %q (supported: amd64, arm64)", goarch)
	}
	switch core {
	case model.CoreMihomo:
		return fmt.Sprintf("mihomo-%s-%s-%s.gz", goos, goarch, version), nil
	case model.CoreSingBox:
		return fmt.Sprintf("sing-box-%s-%s-%s.tar.gz", strings.TrimPrefix(version, "v"), goos, goarch), nil
	default:
		return "", apperr.New(apperr.CodeUnsupported, "core %q is not supported", core)
	}
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
}

type githubRelease struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

func (i *Installer) getRelease(ctx context.Context, core model.CoreType, requested string) (githubRelease, error) {
	repo, err := repoFor(core)
	if err != nil {
		return githubRelease{}, err
	}
	endpoint := i.apiBase + "/repos/" + repo + "/releases/latest"
	if requested != "latest" {
		endpoint = i.apiBase + "/repos/" + repo + "/releases/tags/" + url.PathEscape(requested)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("User-Agent", version.UserAgent+"/"+version.Version)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := i.client.Do(req)
	if err != nil {
		return githubRelease{}, apperr.New(apperr.CodeUpdateFailed, "could not reach the release API: %s", safety.SafeErr(err))
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return githubRelease{}, apperr.New(apperr.CodeUpdateFailed, "could not read release metadata: %s", safety.SafeErr(readErr))
	}
	if resp.StatusCode == http.StatusNotFound {
		return githubRelease{}, apperr.Hint(apperr.New(apperr.CodeNotFound, "release %q was not found for %s", requested, core),
			"Use --version latest or check the release tag on GitHub.")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &apiErr)
		msg := strings.TrimSpace(apiErr.Message)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return githubRelease{}, apperr.New(apperr.CodeUpdateFailed, "release API returned HTTP %d: %s", resp.StatusCode, safety.RedactText(msg))
	}
	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return githubRelease{}, apperr.New(apperr.CodeUpdateFailed, "invalid release metadata: %s", safety.SafeErr(err))
	}
	if !versionPattern.MatchString(rel.TagName) {
		return githubRelease{}, apperr.New(apperr.CodeUpdateFailed, "release API returned an invalid version tag %q", rel.TagName)
	}
	if requested != "latest" && rel.TagName != requested {
		return githubRelease{}, apperr.New(apperr.CodeUpdateFailed, "release API returned %q instead of requested %q", rel.TagName, requested)
	}
	return rel, nil
}

func binaryName(core model.CoreType) string {
	if core == model.CoreSingBox {
		return "sing-box"
	}
	return "mihomo"
}

func (i *Installer) versionDir(core model.CoreType, ver string) string {
	return filepath.Join(i.paths.CoresDir, string(core), ver)
}

func (i *Installer) binaryPath(core model.CoreType, ver string) string {
	return filepath.Join(i.versionDir(core, ver), binaryName(core))
}

func (i *Installer) readMeta(core model.CoreType, ver string) (installedMeta, error) {
	var meta installedMeta
	data, err := os.ReadFile(filepath.Join(i.versionDir(core, ver), "meta.json"))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, err
	}
	if meta.Core != core || meta.Version != ver {
		return meta, fmt.Errorf("installed metadata mismatch")
	}
	return meta, nil
}

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (i *Installer) alreadyInstalled(core model.CoreType, ver string) (model.InstallResult, bool) {
	meta, err := i.readMeta(core, ver)
	if err != nil {
		return model.InstallResult{}, false
	}
	bin := i.binaryPath(core, ver)
	sum, _, err := sha256File(bin)
	if err != nil || !strings.EqualFold(sum, meta.BinarySHA256) {
		return model.InstallResult{}, false
	}
	return model.InstallResult{
		Core:             core,
		Version:          ver,
		BinaryPath:       bin,
		SHA256:           sum,
		AlreadyInstalled: true,
		Verified:         true,
	}, true
}

// Install downloads and installs the requested official core version.
func (i *Installer) Install(ctx context.Context, core model.CoreType, versionArg string) (model.InstallResult, error) {
	if _, err := repoFor(core); err != nil {
		return model.InstallResult{}, err
	}
	requested, err := normalizeVersionArg(versionArg)
	if err != nil {
		return model.InstallResult{}, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()

	rel, err := i.getRelease(ctx, core, requested)
	if err != nil {
		return model.InstallResult{}, err
	}
	ver := rel.TagName
	if res, ok := i.alreadyInstalled(core, ver); ok {
		i.logger.Info("core version already installed", "core", core, "version", ver)
		return res, nil
	}
	wantAsset, err := assetFor(core, ver, i.goos, i.goarch)
	if err != nil {
		return model.InstallResult{}, err
	}
	var asset *releaseAsset
	for idx := range rel.Assets {
		if rel.Assets[idx].Name == wantAsset {
			asset = &rel.Assets[idx]
			break
		}
	}
	if asset == nil {
		return model.InstallResult{}, apperr.Hint(apperr.New(apperr.CodeUpdateFailed, "release %s does not publish the expected asset %s", ver, wantAsset),
			"The release layout may have changed; refusing to install an unverified binary.")
	}
	match := digestPattern.FindStringSubmatch(strings.TrimSpace(asset.Digest))
	if len(match) != 2 {
		return model.InstallResult{}, apperr.Hint(apperr.New(apperr.CodeUpdateFailed, "release asset %s has no SHA-256 digest in GitHub metadata", asset.Name),
			"Refusing to install a binary that cannot be verified.")
	}
	expectedArchiveHash := strings.ToLower(match[1])
	parsedAssetURL, err := url.Parse(asset.BrowserDownloadURL)
	if err != nil || (parsedAssetURL.Scheme != "https" && parsedAssetURL.Scheme != "http") || parsedAssetURL.Host == "" {
		return model.InstallResult{}, apperr.New(apperr.CodeUpdateFailed, "release asset URL is invalid")
	}

	if err := os.MkdirAll(i.paths.CoresDir, 0o700); err != nil {
		return model.InstallResult{}, err
	}
	tmpDir, err := os.MkdirTemp(i.paths.CoresDir, ".install-*")
	if err != nil {
		return model.InstallResult{}, err
	}
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		_ = os.RemoveAll(tmpDir)
		return model.InstallResult{}, err
	}
	defer os.RemoveAll(tmpDir)
	archivePath := filepath.Join(tmpDir, "archive.download")
	gotArchiveHash, err := i.download(ctx, asset.BrowserDownloadURL, archivePath)
	if err != nil {
		return model.InstallResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(gotArchiveHash), []byte(expectedArchiveHash)) != 1 {
		return model.InstallResult{}, apperr.New(apperr.CodeUpdateFailed, "SHA-256 mismatch for %s: expected %s, got %s", asset.Name, expectedArchiveHash, gotArchiveHash)
	}
	binaryPath := filepath.Join(tmpDir, binaryName(core))
	if err := extractBinary(core, archivePath, binaryPath); err != nil {
		return model.InstallResult{}, apperr.Wrap(apperr.CodeUpdateFailed, err, "could not extract %s", asset.Name)
	}
	if err := os.Chmod(binaryPath, 0o755); err != nil {
		return model.InstallResult{}, err
	}
	ad := i.adapters[core]
	if ad == nil {
		return model.InstallResult{}, apperr.New(apperr.CodeFailedPrecondition, "no adapter registered for %s", core)
	}
	if i.verifyBinary != nil {
		err = i.verifyBinary(ctx, ad, binaryPath, ver)
	} else {
		err = defaultVerifyBinary(ctx, ad, binaryPath, ver)
	}
	if err != nil {
		return model.InstallResult{}, apperr.Wrap(apperr.CodeUpdateFailed, err, "downloaded %s binary failed verification", core)
	}
	binaryHash, binarySize, err := sha256File(binaryPath)
	if err != nil {
		return model.InstallResult{}, err
	}
	meta := installedMeta{
		Core:          core,
		Version:       ver,
		BinarySHA256:  binaryHash,
		ArchiveSHA256: gotArchiveHash,
		Asset:         asset.Name,
		InstalledAt:   i.now().UTC(),
		BinarySize:    binarySize,
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return model.InstallResult{}, err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(tmpDir, "meta.json"), append(metaBytes, '\n'), 0o600); err != nil {
		return model.InstallResult{}, err
	}
	_ = os.Remove(archivePath)
	finalDir := i.versionDir(core, ver)
	if err := os.MkdirAll(filepath.Dir(finalDir), 0o700); err != nil {
		return model.InstallResult{}, err
	}
	if _, err := os.Lstat(finalDir); err == nil {
		// We already checked for a valid installation. An invalid leftover is
		// replaced so the version can be repaired without manual cleanup.
		if err := os.RemoveAll(finalDir); err != nil {
			return model.InstallResult{}, err
		}
	}
	if err := os.Rename(tmpDir, finalDir); err != nil {
		return model.InstallResult{}, err
	}
	finalBinary := i.binaryPath(core, ver)
	i.logger.Info("core installed", "core", core, "version", ver, "asset", asset.Name)
	return model.InstallResult{
		Core:             core,
		Version:          ver,
		BinaryPath:       finalBinary,
		SHA256:           binaryHash,
		AlreadyInstalled: false,
		Verified:         true,
	}, nil
}

func defaultVerifyBinary(ctx context.Context, ad adapter.Adapter, binary, ver string) error {
	out, err := ad.Version(ctx, binary)
	if err != nil {
		return err
	}
	if !strings.Contains(out, strings.TrimPrefix(ver, "v")) {
		line := strings.SplitN(strings.TrimSpace(out), "\n", 2)[0]
		return fmt.Errorf("version output %q does not mention %s", safety.RedactText(line), ver)
	}
	return nil
}

func (i *Installer) download(ctx context.Context, rawURL, dest string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", apperr.New(apperr.CodeUpdateFailed, "invalid release asset URL")
	}
	req.Header.Set("User-Agent", version.UserAgent+"/"+version.Version)
	resp, err := i.client.Do(req)
	if err != nil {
		return "", apperr.New(apperr.CodeUpdateFailed, "downloading core archive failed: %s", safety.SafeErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", apperr.New(apperr.CodeUpdateFailed, "downloading core archive returned HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(dest)
		}
	}()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchiveBytes+1))
	if copyErr != nil {
		return "", apperr.New(apperr.CodeUpdateFailed, "core archive download was interrupted: %s", safety.SafeErr(copyErr))
	}
	if n > maxArchiveBytes {
		return "", apperr.New(apperr.CodeUpdateFailed, "core archive exceeds the %d MiB limit", maxArchiveBytes>>20)
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	ok = true
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractBinary(core model.CoreType, archivePath, destPath string) error {
	in, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return fmt.Errorf("open gzip archive: %w", err)
	}
	defer gz.Close()

	src, err := binaryExtractionReader(core, gz, maxBinaryBytes)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(destPath)
		}
	}()
	n, err := io.Copy(out, src)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("extracted binary is empty")
	}
	if n > maxBinaryBytes {
		return fmt.Errorf("extracted binary exceeds the %d MiB limit", maxBinaryBytes>>20)
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

// binaryExtractionReader selects the core binary from a decompressed archive
// and always bounds the bytes handed to io.Copy, so a compressed payload cannot
// fill the disk before the size check runs.
func binaryExtractionReader(core model.CoreType, decoded io.Reader, limit int64) (io.Reader, error) {
	if core == model.CoreMihomo {
		return io.LimitReader(decoded, limit+1), nil
	}
	tr := tar.NewReader(decoded)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("archive does not contain a sing-box binary")
		}
		if err != nil {
			return nil, fmt.Errorf("read tar archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if path.Base(hdr.Name) != "sing-box" {
			continue
		}
		if hdr.Size <= 0 || hdr.Size > limit {
			return nil, fmt.Errorf("sing-box binary has an invalid size")
		}
		return io.LimitReader(tr, limit+1), nil
	}
}

// ListVersions returns installed versions for a core, newest first.
func (i *Installer) ListVersions(core model.CoreType) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(i.paths.CoresDir, string(core)))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	var versions []string
	for _, entry := range entries {
		if !entry.IsDir() || !versionPattern.MatchString(entry.Name()) {
			continue
		}
		ver := entry.Name()
		if info, err := os.Stat(i.binaryPath(core, ver)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if _, err := i.readMeta(core, ver); err != nil {
			continue
		}
		versions = append(versions, ver)
	}
	sort.SliceStable(versions, func(a, b int) bool { return compareVersions(versions[a], versions[b]) > 0 })
	return versions, nil
}

// BinaryFor returns the newest installed binary for core, or an actionable error.
func (i *Installer) BinaryFor(core model.CoreType) (string, string, error) {
	versions, err := i.ListVersions(core)
	if err != nil {
		return "", "", err
	}
	if len(versions) == 0 {
		return "", "", apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "core %s is not installed", core),
			fmt.Sprintf("Run: termclash core install %s --version latest", core))
	}
	return i.binaryPath(core, versions[0]), versions[0], nil
}

// InstalledVersionExists reports whether a specific version's files exist.
func (i *Installer) InstalledVersionExists(core model.CoreType, ver string) bool {
	if !versionPattern.MatchString(ver) {
		return false
	}
	_, err := i.readMeta(core, ver)
	if err != nil {
		return false
	}
	info, err := os.Stat(i.binaryPath(core, ver))
	return err == nil && info.Mode().IsRegular()
}

type semver struct {
	nums [3]int
	pre  string
}

func parseSemver(v string) (semver, bool) {
	var out semver
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		out.pre = v[idx+1:]
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for idx, part := range parts {
		n := 0
		if part == "" {
			return out, false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return out, false
			}
			n = n*10 + int(r-'0')
		}
		out.nums[idx] = n
	}
	return out, true
}

func compareVersions(a, b string) int {
	sa, oka := parseSemver(a)
	sb, okb := parseSemver(b)
	if oka && okb {
		for k := 0; k < 3; k++ {
			if sa.nums[k] < sb.nums[k] {
				return -1
			}
			if sa.nums[k] > sb.nums[k] {
				return 1
			}
		}
		if sa.pre == sb.pre {
			return 0
		}
		if sa.pre == "" {
			return 1
		}
		if sb.pre == "" {
			return -1
		}
		if sa.pre < sb.pre {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
