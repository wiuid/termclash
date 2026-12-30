package profile

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
)

type stubAdapter struct {
	adapter.Adapter
	reject string
	calls  int
}

func (s *stubAdapter) Validate(ctx context.Context, binary, configPath string) error {
	s.calls++
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if s.reject != "" && strings.Contains(string(data), s.reject) {
		return apperr.New(apperr.CodeValidationFailed, "stub core rejected the configuration")
	}
	return nil
}

type fakeFetcher struct {
	mu    sync.Mutex
	body  []byte
	err   error
	calls int
}

func (f *fakeFetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return append([]byte(nil), f.body...), nil
}

func (f *fakeFetcher) set(body []byte, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body, f.err = body, err
}

type blockingFetcher struct {
	started chan struct{}
	release chan struct{}
	body    []byte
	once    sync.Once
}

func (f *blockingFetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	f.once.Do(func() { close(f.started) })
	select {
	case <-f.release:
		return append([]byte(nil), f.body...), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type testEnv struct {
	m       *Manager
	fetcher *fakeFetcher
	stub    *stubAdapter
	now     time.Time
	dir     string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	p := paths.New(dir, "")
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	env := &testEnv{
		fetcher: &fakeFetcher{body: []byte("mode: rule\nrules:\n  - MATCH,DIRECT\n")},
		stub:    &stubAdapter{reject: "INVALID"},
		now:     time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC),
		dir:     dir,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	adapters := map[model.CoreType]adapter.Adapter{
		model.CoreMihomo:  env.stub,
		model.CoreSingBox: env.stub,
	}
	m, err := NewManager(p, adapters, func(core model.CoreType) (string, error) {
		return "/fake/" + string(core), nil
	}, env.fetcher, logger)
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return env.now }
	env.m = m
	return env
}

func (e *testEnv) content(t *testing.T, p model.Profile) string {
	t.Helper()
	data, err := os.ReadFile(e.m.ConfigPath(p))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != code {
		t.Fatalf("expected error code %s, got %v", code, err)
	}
}

func TestAddURLStoresProfileAndSchedule(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	before := env.now
	p, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link?token=TOPSECRET&flag=clash", model.CoreMihomo, true, 60)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.ID, "p_") || p.Name != "home" || p.CoreType != model.CoreMihomo || p.SourceType != model.SourceURL {
		t.Fatalf("unexpected profile: %#v", p)
	}
	if !p.AutoUpdate || p.UpdateIntervalMinutes != 60 || p.NextUpdateAt == nil || !p.NextUpdateAt.Equal(before.Add(60*time.Minute)) {
		t.Fatalf("schedule was not persisted: %#v", p)
	}
	if p.LastUpdatedAt == nil || !p.LastUpdatedAt.Equal(before) || p.LastUpdateStatus != StatusOK {
		t.Fatalf("update metadata was not stored: %#v", p)
	}
	if got := env.content(t, p); !strings.Contains(got, "MATCH,DIRECT") {
		t.Fatalf("config was not stored: %q", got)
	}
	if env.stub.calls != 1 {
		t.Fatalf("validation calls = %d, want 1", env.stub.calls)
	}
	list, err := env.m.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("list = %#v, err=%v", list, err)
	}
	got, err := env.m.Resolve(ctx, "home")
	if err != nil || got.ID != p.ID {
		t.Fatalf("Resolve(name) = %#v, err=%v", got, err)
	}
}

func TestAddURLDownloadDoesNotBlockProfileList(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	fetcher := &blockingFetcher{
		started: make(chan struct{}),
		release: make(chan struct{}),
		body:    []byte("mode: rule\n"),
	}
	env.m.fetcher = fetcher
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(fetcher.release) }) }
	defer release()

	addDone := make(chan error, 1)
	go func() {
		_, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link", model.CoreMihomo, false, 0)
		addDone <- err
	}()
	select {
	case <-fetcher.started:
	case <-time.After(2 * time.Second):
		t.Fatal("AddURL did not start downloading")
	}

	listDone := make(chan error, 1)
	go func() {
		_, err := env.m.List(ctx)
		listDone <- err
	}()
	select {
	case err := <-listDone:
		if err != nil {
			t.Fatalf("List during download: %v", err)
		}
	case <-time.After(time.Second):
		release()
		t.Fatal("profile List blocked while AddURL was downloading")
	}

	release()
	select {
	case err := <-addDone:
		if err != nil {
			t.Fatalf("AddURL: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AddURL did not finish after download was released")
	}
}

func TestUpdateDownloadDoesNotBlockProfileList(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link", model.CoreMihomo, true, 60)
	if err != nil {
		t.Fatal(err)
	}
	fetcher := &blockingFetcher{
		started: make(chan struct{}),
		release: make(chan struct{}),
		body:    []byte("mode: direct\nupdated: true\n"),
	}
	env.m.fetcher = fetcher
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(fetcher.release) }) }
	defer release()

	updateDone := make(chan error, 1)
	go func() {
		_, err := env.m.Update(ctx, p.ID)
		updateDone <- err
	}()
	select {
	case <-fetcher.started:
	case <-time.After(2 * time.Second):
		t.Fatal("Update did not start downloading")
	}

	listDone := make(chan error, 1)
	go func() {
		_, err := env.m.List(ctx)
		listDone <- err
	}()
	select {
	case err := <-listDone:
		if err != nil {
			t.Fatalf("List during update: %v", err)
		}
	case <-time.After(time.Second):
		release()
		t.Fatal("profile List blocked while Update was downloading")
	}

	release()
	select {
	case err := <-updateDone:
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Update did not finish after download was released")
	}
}

func TestUpdateRejectsHTMLAndKeepsOldConfig(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link", model.CoreMihomo, true, 60)
	if err != nil {
		t.Fatal(err)
	}
	oldContent := env.content(t, p)
	oldUpdated := p.UpdatedAt
	oldLastUpdated := *p.LastUpdatedAt
	env.now = env.now.Add(10 * time.Minute)
	env.fetcher.set([]byte("<!DOCTYPE html><html><body>502 Bad Gateway</body></html>"), nil)
	_, err = env.m.Update(ctx, p.ID)
	requireCode(t, err, apperr.CodeValidationFailed)
	if got := env.content(t, p); got != oldContent {
		t.Fatal("HTML error page replaced the working config")
	}
	got, _ := env.m.Get(ctx, p.ID)
	if got.LastUpdateStatus != StatusFailed || got.LastUpdateError == "" || !strings.Contains(strings.ToLower(got.LastUpdateError), "html") {
		t.Errorf("failure was not recorded: %#v", got)
	}
	if !got.UpdatedAt.Equal(oldUpdated) || got.LastUpdatedAt == nil || !got.LastUpdatedAt.Equal(oldLastUpdated) {
		t.Errorf("failure mutated success timestamps: %#v", got)
	}
	if got.NextUpdateAt == nil || !got.NextUpdateAt.Equal(env.now.Add(60*time.Minute)) {
		t.Errorf("next retry was not scheduled: %#v", got)
	}
	if backups, _ := env.m.Backups(ctx, p.ID); len(backups) != 0 {
		t.Errorf("failed update should not create a backup, got %d", len(backups))
	}

	// A valid response then swaps atomically, retains a backup and clears status.
	env.now = env.now.Add(time.Minute)
	env.fetcher.set([]byte("mode: direct\nnew: true\n"), nil)
	updated, err := env.m.Update(ctx, p.ID)
	if err != nil {
		t.Fatalf("valid update failed: %v", err)
	}
	if got := env.content(t, updated); !strings.Contains(got, "new: true") {
		t.Fatalf("new content was not activated: %q", got)
	}
	if updated.LastUpdateStatus != StatusOK || updated.LastUpdateError != "" {
		t.Errorf("success did not clear failure: %#v", updated)
	}
	backups, err := env.m.Backups(ctx, p.ID)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %#v err=%v", backups, err)
	}
	backupData, err := os.ReadFile(filepath.Join(env.m.backupDir(p.ID), backups[0].ID))
	if err != nil || string(backupData) != oldContent {
		t.Fatalf("backup does not contain the previous config: %q err=%v", backupData, err)
	}
}

func TestUpdateRejectsCoreValidationAndKeepsOldConfig(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link", model.CoreMihomo, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldContent := env.content(t, p)
	env.fetcher.set([]byte("this config is INVALID for the core\n"), nil)
	_, err = env.m.Update(ctx, p.ID)
	requireCode(t, err, apperr.CodeValidationFailed)
	if got := env.content(t, p); got != oldContent {
		t.Fatal("core-rejected config replaced the working file")
	}
	got, _ := env.m.Get(ctx, p.ID)
	if got.LastUpdateStatus != StatusFailed || got.LastUpdateError == "" {
		t.Fatalf("validation failure not recorded: %#v", got)
	}
	if env.fetcher.calls != 2 || env.stub.calls != 2 {
		t.Errorf("expected 2 fetch+validate calls, got fetch=%d validate=%d", env.fetcher.calls, env.stub.calls)
	}
}

func TestUpdateKeepsConfigWhenMetadataWriteFails(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link", model.CoreMihomo, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldContent := env.content(t, p)
	env.fetcher.set([]byte("mode: direct\nupdated: true\n"), nil)
	env.m.writeMeta = func(string, []byte, os.FileMode) error {
		return errors.New("metadata write failed")
	}

	if _, err := env.m.Update(ctx, p.ID); err == nil {
		t.Fatal("Update succeeded despite metadata write failure")
	}
	if got := env.content(t, p); got != oldContent {
		t.Fatalf("config changed despite metadata failure: %q", got)
	}
	got, err := env.m.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.UpdatedAt.Equal(p.UpdatedAt) || got.LastUpdatedAt == nil || !got.LastUpdatedAt.Equal(*p.LastUpdatedAt) {
		t.Fatalf("metadata changed despite write failure: %#v", got)
	}
	if backups, err := env.m.Backups(ctx, p.ID); err != nil || len(backups) != 0 {
		t.Fatalf("failed metadata commit left backups: %#v err=%v", backups, err)
	}
}

func TestImportValidateBackupsRestoreAndDelete(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.Import(ctx, "local", "config.yaml", []byte("mode: rule\nrules:\n  - MATCH,DIRECT\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if p.SourceType != model.SourceFile || p.LastUpdateStatus != StatusLocal || p.LastUpdatedAt != nil {
		t.Fatalf("unexpected local metadata: %#v", p)
	}
	if _, err := env.m.Update(ctx, p.ID); !hasCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("local profile update should fail with failed_precondition, got %v", err)
	}
	if _, err := env.m.Validate(ctx, p.ID); err != nil {
		t.Errorf("valid local profile should validate: %v", err)
	}
	env.now = env.now.Add(time.Minute)
	if _, err := env.m.Replace(ctx, p.ID, []byte("mode: direct\nedited: true\n")); err != nil {
		t.Fatal(err)
	}
	backups, err := env.m.Backups(ctx, p.ID)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups after replace: %#v err=%v", backups, err)
	}
	restored, err := env.m.Restore(ctx, p.ID, backups[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := env.content(t, restored); !strings.Contains(got, "MATCH,DIRECT") || strings.Contains(got, "edited") {
		t.Fatalf("restore did not activate the backup: %q", got)
	}
	backups, _ = env.m.Backups(ctx, p.ID)
	if len(backups) != 2 {
		t.Errorf("restore should first back up the replaced config, got %d backups", len(backups))
	}
	if _, err := env.m.Restore(ctx, p.ID, "../meta.json"); !hasCode(err, apperr.CodeInvalidArgument) {
		t.Errorf("traversal backup id must be rejected, got %v", err)
	}
	if err := env.m.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.m.Get(ctx, p.ID); !hasCode(err, apperr.CodeNotFound) {
		t.Errorf("deleted profile should be not_found, got %v", err)
	}
}

func TestReplaceRejectsInvalidContentWithoutBackup(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.Import(ctx, "local", "config.yaml", []byte("good: true\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	old := env.content(t, p)
	_, err = env.m.Replace(ctx, p.ID, []byte("INVALID replacement\n"))
	requireCode(t, err, apperr.CodeValidationFailed)
	if got := env.content(t, p); got != old {
		t.Fatal("invalid replacement was written")
	}
	if backups, _ := env.m.Backups(ctx, p.ID); len(backups) != 0 {
		t.Errorf("invalid replacement should not create a backup, got %d", len(backups))
	}
}

func TestReplaceKeepsConfigWhenMetadataWriteFails(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.Import(ctx, "local", "config.yaml", []byte("good: true\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	oldContent := env.content(t, p)
	env.m.writeMeta = func(string, []byte, os.FileMode) error {
		return errors.New("metadata write failed")
	}

	if _, err := env.m.Replace(ctx, p.ID, []byte("mode: direct\nedited: true\n")); err == nil {
		t.Fatal("Replace succeeded despite metadata write failure")
	}
	if got := env.content(t, p); got != oldContent {
		t.Fatalf("config changed despite metadata failure: %q", got)
	}
	if backups, err := env.m.Backups(ctx, p.ID); err != nil || len(backups) != 0 {
		t.Fatalf("failed metadata commit left backups: %#v err=%v", backups, err)
	}
}

func TestResolveDetectsAmbiguousNames(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	a, err := env.m.Import(ctx, "same", "a.yaml", []byte("a: 1\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	b, err := env.m.Import(ctx, "same", "b.yaml", []byte("b: 2\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.m.Resolve(ctx, "same"); !hasCode(err, apperr.CodeInvalidArgument) {
		t.Errorf("ambiguous name should be invalid_argument, got %v", err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if got, err := env.m.Resolve(ctx, id); err != nil || got.ID != id {
			t.Errorf("Resolve(%s) = %#v, err=%v", id, got, err)
		}
	}
}

func TestSetAutoUpdatePreservesIntervalAndScheduling(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "home", "https://sub.example.test/link", model.CoreMihomo, true, 60)
	if err != nil {
		t.Fatal(err)
	}
	env.now = env.now.Add(5 * time.Minute)
	off, err := env.m.SetAutoUpdate(ctx, p.ID, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if off.AutoUpdate || off.UpdateIntervalMinutes != 60 || off.NextUpdateAt != nil {
		t.Fatalf("disable should preserve interval and clear next update: %#v", off)
	}
	on, err := env.m.SetAutoUpdate(ctx, p.ID, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !on.AutoUpdate || on.UpdateIntervalMinutes != 60 || on.NextUpdateAt == nil || !on.NextUpdateAt.Equal(env.now.Add(60*time.Minute)) {
		t.Fatalf("enable should preserve interval and reschedule: %#v", on)
	}
	changed, err := env.m.SetAutoUpdate(ctx, p.ID, true, 15)
	if err != nil || changed.UpdateIntervalMinutes != 15 {
		t.Fatalf("explicit interval was not applied: %#v err=%v", changed, err)
	}
	if _, err := env.m.SetAutoUpdate(ctx, p.ID, true, 5); !hasCode(err, apperr.CodeInvalidArgument) {
		t.Errorf("too-short interval should be rejected, got %v", err)
	}
	local, err := env.m.Import(ctx, "local", "c.yaml", []byte("local: true\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.m.SetAutoUpdate(ctx, local.ID, true, 0); !hasCode(err, apperr.CodeFailedPrecondition) {
		t.Errorf("local auto update should be failed_precondition, got %v", err)
	}
}

func TestUpdateDueOnlyUpdatesDueAutoProfiles(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "auto", "https://sub.example.test/auto", model.CoreMihomo, true, 15)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.m.AddURL(ctx, "manual", "https://sub.example.test/manual", model.CoreMihomo, false, 15); err != nil {
		t.Fatal(err)
	}
	env.now = env.now.Add(14 * time.Minute)
	if got := env.m.UpdateDue(ctx, env.now); len(got) != 0 {
		t.Fatalf("not-yet-due profiles were selected: %#v", got)
	}
	env.now = env.now.Add(2 * time.Minute)
	env.fetcher.set([]byte("auto: v2\n"), nil)
	got := env.m.UpdateDue(ctx, env.now)
	if len(got) != 1 || got[0].ProfileID != p.ID || got[0].Err != nil {
		t.Fatalf("unexpected due results: %#v", got)
	}
	after, _ := env.m.Get(ctx, p.ID)
	if after.LastUpdateStatus != StatusOK || !strings.Contains(env.content(t, after), "auto: v2") {
		t.Fatalf("due profile was not updated: %#v content=%q", after, env.content(t, after))
	}
	// A failed due update still advances the schedule and never blocks later ticks.
	env.now = env.now.Add(16 * time.Minute)
	env.fetcher.set(nil, apperr.New(apperr.CodeUpdateFailed, "offline"))
	failed := env.m.UpdateDue(ctx, env.now)
	if len(failed) != 1 || failed[0].Err == nil {
		t.Fatalf("failed due update not reported: %#v", failed)
	}
	after, _ = env.m.Get(ctx, p.ID)
	if after.LastUpdateStatus != StatusFailed || after.NextUpdateAt == nil || !after.NextUpdateAt.After(env.now) {
		t.Fatalf("failed due update should be recorded and rescheduled: %#v", after)
	}
}

func TestAddURLRejectsInvalidInputs(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	cases := []struct {
		name string
		url  string
		core model.CoreType
		code apperr.Code
	}{
		{"", "https://example.test/sub", model.CoreMihomo, apperr.CodeInvalidArgument},
		{"name", "file:///etc/passwd", model.CoreMihomo, apperr.CodeInvalidArgument},
		{"name", "ftp://example.test/sub", model.CoreMihomo, apperr.CodeInvalidArgument},
		{"name", "://bad", model.CoreMihomo, apperr.CodeInvalidArgument},
		{"name", "https://example.test/sub", model.CoreType("v2ray"), apperr.CodeInvalidArgument},
	}
	for _, c := range cases {
		if _, err := env.m.AddURL(ctx, c.name, c.url, c.core, false, 0); !hasCode(err, c.code) {
			t.Errorf("AddURL(%q,%q,%q) error = %v, want %s", c.name, c.url, c.core, err, c.code)
		}
	}
	if env.fetcher.calls != 0 {
		t.Errorf("invalid input reached the fetcher %d times", env.fetcher.calls)
	}
}

func hasCode(err error, code apperr.Code) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Code == code
}
