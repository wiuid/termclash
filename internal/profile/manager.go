// Package profile manages subscription and imported configurations. Updates
// are validate-then-swap: a bad server response can never replace a good file.
package profile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
	"github.com/termclash/termclash/internal/safety"
)

const (
	DefaultUpdateIntervalMinutes = 1440
	MinUpdateIntervalMinutes     = 15
	MaxUpdateIntervalMinutes     = 7 * 24 * 60
	maxBackups                   = 20
)

// Update status values stored in Profile.LastUpdateStatus.
const (
	StatusNever  = "never"
	StatusOK     = "ok"
	StatusFailed = "failed"
	StatusLocal  = "local"
)

// Manager owns profile metadata, config files and their backups.
type Manager struct {
	p         paths.Paths
	adapters  map[model.CoreType]adapter.Adapter
	binary    func(model.CoreType) (string, error)
	fetcher   Fetcher
	logger    *slog.Logger
	now       func() time.Time
	writeMeta func(path string, data []byte, perm os.FileMode) error
	mu        sync.Mutex
}

// NewManager creates a profile manager. binaryFor resolves the installed core
// binary used for validation; it may be bound to a core manager after creation
// via SetBinaryResolver when construction is cyclic.
func NewManager(p paths.Paths, adapters map[model.CoreType]adapter.Adapter, binaryFor func(model.CoreType) (string, error), fetcher Fetcher, logger *slog.Logger) (*Manager, error) {
	if err := os.MkdirAll(p.ProfilesDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(p.ProfilesDir, 0o700); err != nil {
		return nil, err
	}
	if fetcher == nil {
		fetcher = NewHTTPFetcher()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		p:        p,
		adapters: adapters,
		binary:   binaryFor,
		fetcher:  fetcher,
		logger:   logger,
		now:      time.Now,
	}, nil
}

// SetBinaryResolver installs or replaces the installed-binary resolver.
func (m *Manager) SetBinaryResolver(fn func(model.CoreType) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.binary = fn
}

func validProfileID(id string) bool {
	if len(id) < 4 || len(id) > 40 || !strings.HasPrefix(id, "p_") {
		return false
	}
	for _, r := range id[2:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func validateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "profile name is required")
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", apperr.New(apperr.CodeInvalidArgument, "profile name must be at most 64 characters")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", apperr.New(apperr.CodeInvalidArgument, "profile name must not contain control characters")
		}
	}
	return name, nil
}

func (m *Manager) profileDir(id string) string {
	return filepath.Join(m.p.ProfilesDir, id)
}

func (m *Manager) metaPath(id string) string {
	return filepath.Join(m.profileDir(id), "meta.json")
}

// ConfigPath returns the absolute, canonical config path for a profile.
func (m *Manager) ConfigPath(p model.Profile) string {
	return filepath.Join(m.profileDir(p.ID), "config."+p.CoreType.ConfigExtension())
}

func (m *Manager) relativeConfigPath(id string, core model.CoreType) string {
	return filepath.ToSlash(filepath.Join("profiles", id, "config."+core.ConfigExtension()))
}

func (m *Manager) normalizeMeta(p *model.Profile) {
	p.FilePath = m.relativeConfigPath(p.ID, p.CoreType)
	if p.LastUpdateStatus == "" {
		p.LastUpdateStatus = StatusNever
	}
	if p.UpdateIntervalMinutes == 0 {
		p.UpdateIntervalMinutes = DefaultUpdateIntervalMinutes
	}
}

func (m *Manager) loadMetaLocked(id string) (model.Profile, error) {
	if !validProfileID(id) {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "invalid profile id %q", id)
	}
	data, err := os.ReadFile(m.metaPath(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return model.Profile{}, apperr.New(apperr.CodeNotFound, "profile %q was not found", id)
		}
		return model.Profile{}, err
	}
	var p model.Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return model.Profile{}, fmt.Errorf("read profile %s metadata: %w", id, err)
	}
	if p.ID != id || !p.CoreType.Valid() || (p.SourceType != model.SourceURL && p.SourceType != model.SourceFile) {
		return model.Profile{}, fmt.Errorf("profile %s metadata is inconsistent", id)
	}
	m.normalizeMeta(&p)
	return p, nil
}

func (m *Manager) saveMetaLocked(p model.Profile) error {
	m.normalizeMeta(&p)
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	write := fsutil.WriteFileAtomic
	if m.writeMeta != nil {
		write = m.writeMeta
	}
	return write(m.metaPath(p.ID), data, 0o600)
}

func (m *Manager) listLocked() ([]model.Profile, error) {
	entries, err := os.ReadDir(m.p.ProfilesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []model.Profile{}, nil
		}
		return nil, err
	}
	out := make([]model.Profile, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !validProfileID(entry.Name()) {
			continue
		}
		p, err := m.loadMetaLocked(entry.Name())
		if err != nil {
			m.logger.Warn("skipping unreadable profile", "profile", entry.Name(), "error", safety.SafeErr(err))
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

// List returns all readable profiles sorted by creation time.
func (m *Manager) List(ctx context.Context) ([]model.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listLocked()
}

// Get returns one profile by id.
func (m *Manager) Get(ctx context.Context, id string) (model.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadMetaLocked(strings.TrimSpace(id))
}

// Resolve accepts an exact profile id or an exact name. Ambiguous names are an error.
func (m *Manager) Resolve(ctx context.Context, ref string) (model.Profile, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "profile id or name is required")
	}
	if validProfileID(ref) {
		if p, err := m.Get(ctx, ref); err == nil {
			return p, nil
		}
	}
	profiles, err := m.List(ctx)
	if err != nil {
		return model.Profile{}, err
	}
	var matches []model.Profile
	for _, p := range profiles {
		if p.Name == ref {
			matches = append(matches, p)
		}
	}
	if len(matches) == 0 {
		for _, p := range profiles {
			if strings.EqualFold(p.Name, ref) {
				matches = append(matches, p)
			}
		}
	}
	if len(matches) == 0 {
		return model.Profile{}, apperr.New(apperr.CodeNotFound, "no profile has id or name %q", ref)
	}
	if len(matches) > 1 {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "profile name %q is ambiguous; use a profile id", ref)
	}
	return matches[0], nil
}

func (m *Manager) validateContentLocked(ctx context.Context, core model.CoreType, configPath string) error {
	if !core.Valid() {
		return apperr.New(apperr.CodeInvalidArgument, "unsupported core %q", core)
	}
	ad, ok := m.adapters[core]
	if !ok || ad == nil {
		return apperr.New(apperr.CodeFailedPrecondition, "no adapter is registered for core %s", core)
	}
	if m.binary == nil {
		return apperr.New(apperr.CodeFailedPrecondition, "core %s is not installed", core)
	}
	binary, err := m.binary(core)
	if err != nil {
		return err
	}
	if err := ad.Validate(ctx, binary, configPath); err != nil {
		if appErr, ok := apperr.As(err); ok {
			return appErr
		}
		return apperr.Wrap(apperr.CodeValidationFailed, err, "%s rejected the configuration", core)
	}
	return nil
}

func validateContentShape(data []byte) error {
	if len(data) == 0 {
		return apperr.New(apperr.CodeValidationFailed, "configuration is empty")
	}
	if len(data) > MaxConfigBytes {
		return apperr.New(apperr.CodeInvalidArgument, "configuration exceeds the %d MiB limit", MaxConfigBytes>>20)
	}
	if looksLikeHTML(data) {
		return apperr.New(apperr.CodeValidationFailed, "content looks like HTML or XML, not a proxy-core configuration")
	}
	return nil
}

func (m *Manager) newIDLocked() (string, error) {
	for i := 0; i < 8; i++ {
		hex, err := fsutil.RandomHex(5)
		if err != nil {
			return "", err
		}
		id := "p_" + hex
		if _, err := os.Stat(m.profileDir(id)); errors.Is(err, os.ErrNotExist) {
			return id, nil
		}
	}
	return "", apperr.New(apperr.CodeInternal, "could not allocate a unique profile id")
}

func normalizeInterval(minutes int) (int, error) {
	if minutes == 0 {
		minutes = DefaultUpdateIntervalMinutes
	}
	if minutes < MinUpdateIntervalMinutes || minutes > MaxUpdateIntervalMinutes {
		return 0, apperr.New(apperr.CodeInvalidArgument, "update interval must be between %d and %d minutes", MinUpdateIntervalMinutes, MaxUpdateIntervalMinutes)
	}
	return minutes, nil
}

func (m *Manager) setNextUpdateLocked(p *model.Profile, now time.Time) {
	if p.SourceType == model.SourceURL && p.AutoUpdate {
		interval := p.UpdateIntervalMinutes
		if interval <= 0 {
			interval = DefaultUpdateIntervalMinutes
		}
		next := now.Add(time.Duration(interval) * time.Minute)
		p.NextUpdateAt = &next
	} else {
		p.NextUpdateAt = nil
	}
}

// fetchSubscription downloads a URL subscription and exposes response headers
// when the configured fetcher implements HeaderFetcher.
func (m *Manager) fetchSubscription(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	if hf, ok := m.fetcher.(HeaderFetcher); ok {
		return hf.FetchWithHeaders(ctx, rawURL)
	}
	data, err := m.fetcher.Fetch(ctx, rawURL)
	return data, nil, err
}

func applySubscriptionQuota(p *model.Profile, q SubscriptionQuota) {
	p.SubscriptionUpload = q.Upload
	p.SubscriptionDownload = q.Download
	p.SubscriptionTotal = q.Total
	p.SubscriptionExpire = q.Expire
}

func (m *Manager) checkBinaryInstalled(core model.CoreType) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.binary == nil {
		return nil
	}
	_, err := m.binary(core)
	return err
}

func (m *Manager) createProfileLocked(ctx context.Context, name string, core model.CoreType, sourceType model.SourceType, sourceURL string, data []byte, status string, autoUpdate bool, interval int, lastUpdated *time.Time, quota SubscriptionQuota) (model.Profile, error) {
	name, err := validateName(name)
	if err != nil {
		return model.Profile{}, err
	}
	if !core.Valid() {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "unsupported core %q", core)
	}
	if err := validateContentShape(data); err != nil {
		return model.Profile{}, err
	}
	interval, err = normalizeInterval(interval)
	if err != nil {
		return model.Profile{}, err
	}
	id, err := m.newIDLocked()
	if err != nil {
		return model.Profile{}, err
	}
	dir := m.profileDir(id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return model.Profile{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	configPath := filepath.Join(dir, "config."+core.ConfigExtension())
	if err := fsutil.WriteFileAtomic(configPath, data, 0o600); err != nil {
		return model.Profile{}, err
	}
	if err := m.validateContentLocked(ctx, core, configPath); err != nil {
		return model.Profile{}, err
	}
	now := m.now().UTC()
	p := model.Profile{
		ID:                    id,
		Name:                  name,
		SourceType:            sourceType,
		SourceURL:             sourceURL,
		CoreType:              core,
		FilePath:              m.relativeConfigPath(id, core),
		CreatedAt:             now,
		UpdatedAt:             now,
		LastUpdatedAt:         lastUpdated,
		LastUpdateStatus:      status,
		AutoUpdate:            autoUpdate && sourceType == model.SourceURL,
		UpdateIntervalMinutes: interval,
	}
	applySubscriptionQuota(&p, quota)
	m.setNextUpdateLocked(&p, now)
	if err := m.saveMetaLocked(p); err != nil {
		return model.Profile{}, err
	}
	cleanup = false
	return p, nil
}

// AddURL downloads, validates and atomically stores a new URL subscription.
func (m *Manager) AddURL(ctx context.Context, name, rawURL string, core model.CoreType, autoUpdate bool, intervalMinutes int) (model.Profile, error) {
	if err := validateSourceURL(rawURL); err != nil {
		return model.Profile{}, err
	}
	if _, err := validateName(name); err != nil {
		return model.Profile{}, err
	}
	if !core.Valid() {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "unsupported core %q", core)
	}
	interval, err := normalizeInterval(intervalMinutes)
	if err != nil {
		return model.Profile{}, err
	}
	// Fail before downloading if the target core is not installed.
	if err := m.checkBinaryInstalled(core); err != nil {
		return model.Profile{}, err
	}
	data, headers, err := m.fetchSubscription(ctx, strings.TrimSpace(rawURL))
	if err != nil {
		return model.Profile{}, err
	}
	quota := subscriptionQuotaFromHeader(headers)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	return m.createProfileLocked(ctx, name, core, model.SourceURL, strings.TrimSpace(rawURL), data, StatusOK, autoUpdate, interval, &now, quota)
}

// Import validates and stores a local YAML or JSON configuration.
func (m *Manager) Import(ctx context.Context, name, filename string, content []byte, core model.CoreType) (model.Profile, error) {
	_ = filename // retained for API clarity; the stored extension follows the target core
	if !core.Valid() {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "unsupported core %q", core)
	}
	if _, err := validateName(name); err != nil {
		return model.Profile{}, err
	}
	if err := validateContentShape(content); err != nil {
		return model.Profile{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.createProfileLocked(ctx, name, core, model.SourceFile, "", content, StatusLocal, false, 0, nil, SubscriptionQuota{})
}

func (m *Manager) recordUpdateFailureLocked(p *model.Profile, err error) {
	p.LastUpdateStatus = StatusFailed
	p.LastUpdateError = sanitizeStatusError(err)
	m.setNextUpdateLocked(p, m.now().UTC())
	if saveErr := m.saveMetaLocked(*p); saveErr != nil {
		m.logger.Error("could not persist subscription failure status", "profile", p.ID, "error", safety.SafeErr(saveErr))
	}
}

// Update performs a URL subscription update. The existing config is replaced
// only after the downloaded bytes and the target core both accept the file.
func (m *Manager) Update(ctx context.Context, id string) (model.Profile, error) {
	id = strings.TrimSpace(id)
	m.mu.Lock()
	p, err := m.loadMetaLocked(id)
	if err != nil {
		m.mu.Unlock()
		return model.Profile{}, err
	}
	if p.SourceType != model.SourceURL || strings.TrimSpace(p.SourceURL) == "" {
		m.mu.Unlock()
		return model.Profile{}, apperr.New(apperr.CodeFailedPrecondition, "profile %s is a local file and has no subscription URL", p.ID)
	}
	sourceURL := p.SourceURL
	revision := p.UpdatedAt
	m.mu.Unlock()

	data, headers, fetchErr := m.fetchSubscription(ctx, sourceURL)
	if fetchErr == nil {
		fetchErr = validateContentShape(data)
	}
	if fetchErr != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		current, loadErr := m.loadMetaLocked(id)
		if loadErr != nil {
			return model.Profile{}, loadErr
		}
		if !current.UpdatedAt.Equal(revision) {
			return model.Profile{}, apperr.New(apperr.CodeFailedPrecondition, "profile %s changed while its subscription was downloading", current.ID)
		}
		m.recordUpdateFailureLocked(&current, fetchErr)
		return model.Profile{}, fetchErr
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	p, err = m.loadMetaLocked(id)
	if err != nil {
		return model.Profile{}, err
	}
	if !p.UpdatedAt.Equal(revision) {
		return model.Profile{}, apperr.New(apperr.CodeFailedPrecondition, "profile %s changed while its subscription was downloading", p.ID)
	}
	ext := p.CoreType.ConfigExtension()
	candidate := filepath.Join(m.profileDir(p.ID), ".candidate-"+mustRandom(6)+"."+ext)
	if err := fsutil.WriteFileAtomic(candidate, data, 0o600); err != nil {
		m.recordUpdateFailureLocked(&p, err)
		return model.Profile{}, err
	}
	defer os.Remove(candidate)
	if err := m.validateContentLocked(ctx, p.CoreType, candidate); err != nil {
		m.recordUpdateFailureLocked(&p, err)
		return model.Profile{}, err
	}
	backup, err := m.backupCurrentLocked(p)
	if err != nil {
		return model.Profile{}, apperr.Wrap(apperr.CodeUpdateFailed, err, "could not back up profile %s before update", p.ID)
	}
	now := m.now().UTC()
	updated := p
	updated.UpdatedAt = now
	updated.LastUpdatedAt = &now
	updated.LastUpdateStatus = StatusOK
	updated.LastUpdateError = ""
	// A successful update is new subscription data: apply the advertised quota
	// even when the header is absent or invalid (which resets it to zero).
	applySubscriptionQuota(&updated, subscriptionQuotaFromHeader(headers))
	m.setNextUpdateLocked(&updated, now)
	if err := m.commitReplacementLocked(p, updated, candidate, backup); err != nil {
		return model.Profile{}, apperr.Wrap(apperr.CodeUpdateFailed, err, "could not activate updated profile %s", p.ID)
	}
	m.logger.Info("profile updated", "profile", p.ID, "core", p.CoreType)
	return updated, nil
}

func mustRandom(n int) string {
	s, err := fsutil.RandomHex(n)
	if err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return s
}

// Validate checks the current config using the installed target core.
func (m *Manager) Validate(ctx context.Context, id string) (model.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return model.Profile{}, err
	}
	if err := m.validateContentLocked(ctx, p.CoreType, m.ConfigPath(p)); err != nil {
		return model.Profile{}, err
	}
	return p, nil
}

// Delete removes a profile directory and all of its backups.
func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return err
	}
	return os.RemoveAll(m.profileDir(p.ID))
}

// Content returns the profile's current config bytes.
func (m *Manager) Content(ctx context.Context, id string) (model.Profile, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return model.Profile{}, nil, err
	}
	data, err := os.ReadFile(m.ConfigPath(p))
	if err != nil {
		return model.Profile{}, nil, err
	}
	return p, data, nil
}

func (m *Manager) backupDir(id string) string {
	return filepath.Join(m.profileDir(id), "backups")
}

func (m *Manager) backupCurrentLocked(p model.Profile) (model.Backup, error) {
	dir := m.backupDir(p.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return model.Backup{}, err
	}
	ext := p.CoreType.ConfigExtension()
	id := m.now().UTC().Format("20060102T150405.000000000Z") + "-" + mustRandom(4) + "." + ext
	dest := filepath.Join(dir, id)
	if err := fsutil.CopyFileAtomic(m.ConfigPath(p), dest, 0o600); err != nil {
		return model.Backup{}, err
	}
	info, err := os.Stat(dest)
	if err != nil {
		return model.Backup{}, err
	}
	return model.Backup{ID: id, CreatedAt: info.ModTime().UTC(), Size: info.Size()}, nil
}

func (m *Manager) listBackupsLocked(id string) ([]model.Backup, error) {
	entries, err := os.ReadDir(m.backupDir(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []model.Backup{}, nil
		}
		return nil, err
	}
	out := make([]model.Backup, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !validBackupID(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, model.Backup{ID: entry.Name(), CreatedAt: info.ModTime().UTC(), Size: info.Size()})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func validBackupID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return strings.HasSuffix(id, ".yaml") || strings.HasSuffix(id, ".json")
}

// Backups lists saved versions, newest first.
func (m *Manager) Backups(ctx context.Context, id string) ([]model.Backup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	return m.listBackupsLocked(p.ID)
}

func (m *Manager) pruneBackupsLocked(id string) {
	backups, err := m.listBackupsLocked(id)
	if err != nil || len(backups) <= maxBackups {
		return
	}
	for _, b := range backups[maxBackups:] {
		_ = os.Remove(filepath.Join(m.backupDir(id), b.ID))
	}
}

func (m *Manager) removeBackupLocked(id, backupID string) {
	if backupID == "" {
		return
	}
	_ = os.Remove(filepath.Join(m.backupDir(id), backupID))
}

// commitReplacementLocked persists metadata before swapping the config. If the
// swap fails the previous metadata is restored, so callers never observe a new
// config paired with old metadata after an error.
func (m *Manager) commitReplacementLocked(original, updated model.Profile, candidate string, backup model.Backup) error {
	if err := m.saveMetaLocked(updated); err != nil {
		m.removeBackupLocked(original.ID, backup.ID)
		return err
	}
	if err := os.Rename(candidate, m.ConfigPath(updated)); err != nil {
		if rollbackErr := m.saveMetaLocked(original); rollbackErr != nil {
			return fmt.Errorf("activate updated config: %w; restore previous metadata: %v", err, rollbackErr)
		}
		m.removeBackupLocked(original.ID, backup.ID)
		return err
	}
	m.pruneBackupsLocked(updated.ID)
	return nil
}

func (m *Manager) replaceWithCandidateLocked(ctx context.Context, p model.Profile, candidate string) (model.Profile, error) {
	if err := m.validateContentLocked(ctx, p.CoreType, candidate); err != nil {
		return model.Profile{}, err
	}
	backup, err := m.backupCurrentLocked(p)
	if err != nil {
		return model.Profile{}, apperr.Wrap(apperr.CodeFailedPrecondition, err, "could not back up profile %s", p.ID)
	}
	now := m.now().UTC()
	updated := p
	updated.UpdatedAt = now
	if err := m.commitReplacementLocked(p, updated, candidate, backup); err != nil {
		return model.Profile{}, err
	}
	return updated, nil
}

// Replace validates and replaces the config from an editor. A backup is kept.
func (m *Manager) Replace(ctx context.Context, id string, content []byte) (model.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return model.Profile{}, err
	}
	if err := validateContentShape(content); err != nil {
		return model.Profile{}, err
	}
	candidate := filepath.Join(m.profileDir(p.ID), ".candidate-"+mustRandom(6)+"."+p.CoreType.ConfigExtension())
	if err := fsutil.WriteFileAtomic(candidate, content, 0o600); err != nil {
		return model.Profile{}, err
	}
	defer os.Remove(candidate)
	return m.replaceWithCandidateLocked(ctx, p, candidate)
}

// Restore validates a saved backup and makes it current. The replaced current
// config is itself backed up first.
func (m *Manager) Restore(ctx context.Context, id, backupID string) (model.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return model.Profile{}, err
	}
	if !validBackupID(backupID) {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "invalid backup id")
	}
	src := filepath.Join(m.backupDir(p.ID), backupID)
	info, err := os.Lstat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return model.Profile{}, apperr.New(apperr.CodeNotFound, "backup %q was not found for profile %s", backupID, p.ID)
		}
		return model.Profile{}, err
	}
	if !info.Mode().IsRegular() {
		return model.Profile{}, apperr.New(apperr.CodeInvalidArgument, "backup %q is not a regular file", backupID)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return model.Profile{}, err
	}
	if err := validateContentShape(data); err != nil {
		return model.Profile{}, err
	}
	candidate := filepath.Join(m.profileDir(p.ID), ".candidate-"+mustRandom(6)+"."+p.CoreType.ConfigExtension())
	if err := fsutil.WriteFileAtomic(candidate, data, 0o600); err != nil {
		return model.Profile{}, err
	}
	defer os.Remove(candidate)
	return m.replaceWithCandidateLocked(ctx, p, candidate)
}

// SetAutoUpdate enables or disables scheduled URL updates.
func (m *Manager) SetAutoUpdate(ctx context.Context, id string, enabled bool, intervalMinutes int) (model.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(strings.TrimSpace(id))
	if err != nil {
		return model.Profile{}, err
	}
	if enabled && p.SourceType != model.SourceURL {
		return model.Profile{}, apperr.New(apperr.CodeFailedPrecondition, "only URL subscriptions can be updated automatically")
	}
	interval := intervalMinutes
	if interval == 0 {
		// Omitting --interval preserves the existing schedule interval.
		interval = p.UpdateIntervalMinutes
		if interval == 0 {
			interval = DefaultUpdateIntervalMinutes
		}
	}
	interval, err = normalizeInterval(interval)
	if err != nil {
		return model.Profile{}, err
	}
	p.AutoUpdate = enabled
	p.UpdateIntervalMinutes = interval
	now := m.now().UTC()
	p.UpdatedAt = now
	m.setNextUpdateLocked(&p, now)
	if err := m.saveMetaLocked(p); err != nil {
		return model.Profile{}, err
	}
	return p, nil
}

// UpdateResult reports one scheduler-driven update attempt.
type UpdateResult struct {
	ProfileID string `json:"profile_id"`
	Err       error  `json:"-"`
}

// UpdateDue updates every auto-enabled URL profile whose next update is due.
// Failures are returned to the caller and never abort subsequent profiles.
func (m *Manager) UpdateDue(ctx context.Context, now time.Time) []UpdateResult {
	m.mu.Lock()
	list, err := m.listLocked()
	var due []string
	if err == nil {
		for _, p := range list {
			if p.SourceType == model.SourceURL && p.AutoUpdate && p.NextUpdateAt != nil && !p.NextUpdateAt.After(now) {
				due = append(due, p.ID)
			}
		}
	}
	m.mu.Unlock()
	if err != nil {
		m.logger.Warn("scheduler could not list profiles", "error", safety.SafeErr(err))
		return nil
	}
	results := make([]UpdateResult, 0, len(due))
	for _, id := range due {
		_, updateErr := m.Update(ctx, id)
		results = append(results, UpdateResult{ProfileID: id, Err: updateErr})
		if updateErr != nil {
			m.logger.Warn("scheduled profile update failed", "profile", id, "error", safety.SafeErr(updateErr))
		}
	}
	return results
}

// ConfigForActive returns the config bytes and metadata for a profile about to
// be started. It is used by Core Manager without reaching into metadata files.
func (m *Manager) ConfigForActive(ctx context.Context, ref string) (model.Profile, []byte, error) {
	p, err := m.Resolve(ctx, ref)
	if err != nil {
		return model.Profile{}, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Reload under the same lock to get a consistent snapshot.
	p, err = m.loadMetaLocked(p.ID)
	if err != nil {
		return model.Profile{}, nil, err
	}
	data, err := os.ReadFile(m.ConfigPath(p))
	if err != nil {
		return model.Profile{}, nil, err
	}
	return p, data, nil
}
