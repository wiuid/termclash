package profile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
)

func quotaHeader(raw string) http.Header {
	h := http.Header{}
	if raw != "" {
		h.Set("Subscription-Userinfo", raw)
	}
	return h
}

func TestParseSubscriptionUserinfo(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want SubscriptionQuota
	}{
		{
			name: "standard header",
			raw:  "upload=123; download=456; total=789; expire=1700000000",
			want: SubscriptionQuota{Upload: 123, Download: 456, Total: 789, Expire: 1700000000},
		},
		{
			name: "spaces around parts and equals",
			raw:  "  upload = 10 ; download= 20;total =30 ; expire= 40  ",
			want: SubscriptionQuota{Upload: 10, Download: 20, Total: 30, Expire: 40},
		},
		{
			name: "keys are case insensitive",
			raw:  "UPLOAD=1; Download=2; TOTAL=3; Expire=4",
			want: SubscriptionQuota{Upload: 1, Download: 2, Total: 3, Expire: 4},
		},
		{
			name: "missing parts stay zero",
			raw:  "total=100; upload=5",
			want: SubscriptionQuota{Upload: 5, Total: 100},
		},
		{
			name: "comma separators are tolerated",
			raw:  "upload=1, download=2, total=3, expire=4",
			want: SubscriptionQuota{Upload: 1, Download: 2, Total: 3, Expire: 4},
		},
		{
			name: "negative values are ignored",
			raw:  "upload=-1; download=2; total=-5; expire=-10",
			want: SubscriptionQuota{Download: 2},
		},
		{
			name: "non-numeric, fractional and overflowing values are ignored",
			raw:  "upload=abc; download=2.5; total=; expire=9999999999999999999999999",
			want: SubscriptionQuota{},
		},
		{
			name: "malformed parts and unknown keys are ignored",
			raw:  "garbage; upload; =1; foo=123; download=7; upload=",
			want: SubscriptionQuota{Download: 7},
		},
		{
			name: "empty header",
			raw:  "",
			want: SubscriptionQuota{},
		},
		{
			name: "quoted values are tolerated",
			raw:  `upload="12"; download="34"`,
			want: SubscriptionQuota{Upload: 12, Download: 34},
		},
		{
			name: "later valid duplicate wins",
			raw:  "upload=1; upload=9; download=2",
			want: SubscriptionQuota{Upload: 9, Download: 2},
		},
		{
			name: "invalid duplicate does not erase a valid value",
			raw:  "upload=7; upload=bad",
			want: SubscriptionQuota{Upload: 7},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseSubscriptionUserinfo(tc.raw); got != tc.want {
				t.Fatalf("parseSubscriptionUserinfo(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSubscriptionQuotaFromHeader(t *testing.T) {
	h := http.Header{}
	h.Set("subscription-userinfo", "upload=1; download=2; total=3; expire=4")
	if got, want := subscriptionQuotaFromHeader(h), (SubscriptionQuota{Upload: 1, Download: 2, Total: 3, Expire: 4}); got != want {
		t.Errorf("subscriptionQuotaFromHeader = %#v, want %#v", got, want)
	}
	if got := subscriptionQuotaFromHeader(nil); got != (SubscriptionQuota{}) {
		t.Errorf("nil header = %#v, want zero quota", got)
	}
	multi := http.Header{}
	multi.Add("Subscription-Userinfo", "upload=1; total=100")
	multi.Add("Subscription-Userinfo", "download=2; expire=50")
	if got, want := subscriptionQuotaFromHeader(multi), (SubscriptionQuota{Upload: 1, Download: 2, Total: 100, Expire: 50}); got != want {
		t.Errorf("multiple header values = %#v, want %#v", got, want)
	}
}

func TestHTTPFetcherFetchWithHeaders(t *testing.T) {
	wantHeader := "upload=123; download=456; total=789; expire=1700000000"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("request has no User-Agent")
		}
		w.Header().Set("Subscription-Userinfo", wantHeader)
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()
	f := &HTTPFetcher{Client: srv.Client(), MaxBytes: 100}

	body, headers, err := f.FetchWithHeaders(context.Background(), srv.URL+"/sub")
	if err != nil {
		t.Fatalf("FetchWithHeaders: %v", err)
	}
	if string(body) != "payload" {
		t.Errorf("body = %q, want payload", body)
	}
	if got := headers.Get("Subscription-Userinfo"); got != wantHeader {
		t.Errorf("Subscription-Userinfo = %q, want %q", got, wantHeader)
	}

	// Fetch keeps its original signature and behaviour.
	body, err = f.Fetch(context.Background(), srv.URL+"/sub")
	if err != nil || string(body) != "payload" {
		t.Fatalf("Fetch = %q, %v", body, err)
	}

	// Failed downloads do not expose response headers.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", wantHeader)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()
	fbad := &HTTPFetcher{Client: bad.Client(), MaxBytes: 100}
	body, headers, err = fbad.FetchWithHeaders(context.Background(), bad.URL+"/sub")
	if string(body) != "" || headers != nil || !hasCode(err, apperr.CodeUpdateFailed) {
		t.Errorf("failed FetchWithHeaders = body %q headers %v err %v", body, headers, err)
	}
}

// fakeHeaderFetcher implements both Fetcher and HeaderFetcher.
type fakeHeaderFetcher struct {
	mu      sync.Mutex
	body    []byte
	headers http.Header
	err     error
	calls   int
}

func (f *fakeHeaderFetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	data, _, err := f.FetchWithHeaders(ctx, rawURL)
	return data, err
}

func (f *fakeHeaderFetcher) FetchWithHeaders(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, nil, f.err
	}
	return append([]byte(nil), f.body...), f.headers.Clone(), nil
}

func (f *fakeHeaderFetcher) set(body []byte, headers http.Header, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body, f.headers, f.err = body, headers, err
}

func TestManagerSubscriptionQuotaHeaderRoundtrip(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	hf := &fakeHeaderFetcher{
		body:    []byte("mode: rule\nrules:\n  - MATCH,DIRECT\n"),
		headers: quotaHeader("upload=100; download=200; total=1000; expire=1700000000"),
	}
	env.m.fetcher = hf

	p, err := env.m.AddURL(ctx, "quota", "https://sub.example.test/link", model.CoreMihomo, false, 0)
	if err != nil {
		t.Fatalf("AddURL: %v", err)
	}
	wantQuota := SubscriptionQuota{Upload: 100, Download: 200, Total: 1000, Expire: 1700000000}
	assertQuota := func(t *testing.T, p model.Profile, want SubscriptionQuota) {
		t.Helper()
		got := SubscriptionQuota{Upload: p.SubscriptionUpload, Download: p.SubscriptionDownload, Total: p.SubscriptionTotal, Expire: p.SubscriptionExpire}
		if got != want {
			t.Fatalf("quota = %#v, want %#v (profile %#v)", got, want, p)
		}
	}
	assertQuota(t, p, wantQuota)

	// The fields are persisted in meta.json and reloaded by Get/List.
	loaded, err := env.m.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertQuota(t, loaded, wantQuota)
	list, err := env.m.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %#v, %v", list, err)
	}
	assertQuota(t, list[0], wantQuota)

	// A successful update replaces the quota with the new header values.
	env.now = env.now.Add(time.Minute)
	hf.set([]byte("mode: global\n"), quotaHeader("upload=150; download=250; total=2000; expire=1800000000"), nil)
	updated, err := env.m.Update(ctx, p.ID)
	if err != nil {
		t.Fatalf("Update with quota: %v", err)
	}
	wantQuota = SubscriptionQuota{Upload: 150, Download: 250, Total: 2000, Expire: 1800000000}
	assertQuota(t, updated, wantQuota)
	loaded, _ = env.m.Get(ctx, p.ID)
	assertQuota(t, loaded, wantQuota)

	// A successful update without a quota header resets the fields to zero.
	env.now = env.now.Add(time.Minute)
	hf.set([]byte("mode: direct\n"), nil, nil)
	updated, err = env.m.Update(ctx, p.ID)
	if err != nil {
		t.Fatalf("Update without quota header: %v", err)
	}
	assertQuota(t, updated, SubscriptionQuota{})
	loaded, _ = env.m.Get(ctx, p.ID)
	assertQuota(t, loaded, SubscriptionQuota{})

	// An invalid header on a successful update also resets to zero.
	env.now = env.now.Add(time.Minute)
	hf.set([]byte("mode: rule\n"), quotaHeader("upload=nope; total=-1"), nil)
	updated, err = env.m.Update(ctx, p.ID)
	if err != nil {
		t.Fatalf("Update with invalid quota header: %v", err)
	}
	assertQuota(t, updated, SubscriptionQuota{})

	// Failed updates keep the last successful quota metadata.
	env.now = env.now.Add(time.Minute)
	hf.set([]byte("mode: rule\nkept: true\n"), quotaHeader("upload=7; download=8; total=9; expire=10"), nil)
	if _, err := env.m.Update(ctx, p.ID); err != nil {
		t.Fatalf("Update before failures: %v", err)
	}
	kept := SubscriptionQuota{Upload: 7, Download: 8, Total: 9, Expire: 10}
	assertQuota(t, getProfile(t, env, p.ID), kept)

	env.now = env.now.Add(time.Minute)
	hf.set([]byte("INVALID config for the core\n"), quotaHeader("upload=999; download=999; total=999; expire=999"), nil)
	if _, err := env.m.Update(ctx, p.ID); !hasCode(err, apperr.CodeValidationFailed) {
		t.Fatalf("validation failure: %v", err)
	}
	afterFailure := getProfile(t, env, p.ID)
	assertQuota(t, afterFailure, kept)
	if afterFailure.LastUpdateStatus != StatusFailed {
		t.Errorf("failed update status = %q", afterFailure.LastUpdateStatus)
	}

	env.now = env.now.Add(time.Minute)
	hf.set(nil, nil, apperr.New(apperr.CodeUpdateFailed, "simulated offline"))
	if _, err := env.m.Update(ctx, p.ID); !hasCode(err, apperr.CodeUpdateFailed) {
		t.Fatalf("fetch failure: %v", err)
	}
	afterFetchFailure := getProfile(t, env, p.ID)
	assertQuota(t, afterFetchFailure, kept)
	if afterFetchFailure.LastUpdateStatus != StatusFailed {
		t.Errorf("failed fetch status = %q", afterFetchFailure.LastUpdateStatus)
	}
}

func TestManagerQuotaFallsBackWhenFetcherHasNoHeaders(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	p, err := env.m.AddURL(ctx, "plain", "https://sub.example.test/link", model.CoreMihomo, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.SubscriptionUpload != 0 || p.SubscriptionDownload != 0 || p.SubscriptionTotal != 0 || p.SubscriptionExpire != 0 {
		t.Errorf("plain Fetcher should leave quota zero: %#v", p)
	}
	// A local import never has subscription quota metadata.
	local, err := env.m.Import(ctx, "local", "config.yaml", []byte("mode: rule\n"), model.CoreMihomo)
	if err != nil {
		t.Fatal(err)
	}
	if local.SubscriptionUpload != 0 || local.SubscriptionDownload != 0 || local.SubscriptionTotal != 0 || local.SubscriptionExpire != 0 {
		t.Errorf("local import should have zero quota: %#v", local)
	}
}

func getProfile(t *testing.T, env *testEnv, id string) model.Profile {
	t.Helper()
	p, err := env.m.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return p
}

var _ HeaderFetcher = (*fakeHeaderFetcher)(nil)
var _ HeaderFetcher = (*HTTPFetcher)(nil)
var _ Fetcher = (*HTTPFetcher)(nil)
