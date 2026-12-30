package profile

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/safety"
	"github.com/termclash/termclash/internal/version"
)

// MaxConfigBytes caps both local imports and downloaded subscriptions.
const MaxConfigBytes = 16 << 20

// Fetcher retrieves a subscription URL. It is an interface so atomic update
// behaviour can be tested without network access.
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string) ([]byte, error)
}

// HeaderFetcher is an optional extension of Fetcher for downloads whose
// response headers carry subscription metadata (Subscription-Userinfo). Fetcher
// itself stays unchanged so existing fakes keep compiling; callers type-assert
// for this capability and fall back to Fetch when it is absent.
type HeaderFetcher interface {
	FetchWithHeaders(ctx context.Context, rawURL string) ([]byte, http.Header, error)
}

// HTTPFetcher is the production subscription fetcher.
type HTTPFetcher struct {
	Client   *http.Client
	MaxBytes int64
}

// NewHTTPFetcher returns a fetcher with redirect and response-size limits.
func NewHTTPFetcher() *HTTPFetcher {
	client := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to unsupported URL scheme")
			}
			return nil
		},
	}
	return &HTTPFetcher{Client: client, MaxBytes: MaxConfigBytes}
}

func validateSourceURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return apperr.New(apperr.CodeInvalidArgument, "subscription URL is required")
	}
	if len(rawURL) > 8192 {
		return apperr.New(apperr.CodeInvalidArgument, "subscription URL is too long")
	}
	if strings.ContainsAny(rawURL, "\r\n\t") {
		return apperr.New(apperr.CodeInvalidArgument, "subscription URL contains control characters")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return apperr.New(apperr.CodeInvalidArgument, "invalid subscription URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return apperr.New(apperr.CodeInvalidArgument, "subscription URL must use http or https")
	}
	if u.Host == "" {
		return apperr.New(apperr.CodeInvalidArgument, "subscription URL is missing a host")
	}
	return nil
}

// Fetch downloads a subscription with bounded memory and a 60 second timeout.
// Errors intentionally omit query strings and credentials.
func (f *HTTPFetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	data, _, err := f.FetchWithHeaders(ctx, rawURL)
	return data, err
}

// FetchWithHeaders is Fetch plus the response headers. The header map is cloned
// so it stays valid after the response body is closed.
func (f *HTTPFetcher) FetchWithHeaders(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	if err := validateSourceURL(rawURL); err != nil {
		return nil, nil, err
	}
	u, _ := url.Parse(rawURL)
	client := f.Client
	if client == nil {
		client = NewHTTPFetcher().Client
	}
	maxBytes := f.MaxBytes
	if maxBytes <= 0 || maxBytes > MaxConfigBytes {
		maxBytes = MaxConfigBytes
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "cannot build subscription request: %s", safety.SafeErr(err))
	}
	req.Header.Set("User-Agent", version.UserAgent+"/"+version.Version)
	req.Header.Set("Accept", "application/yaml, application/json, text/yaml, text/plain, */*")
	resp, err := client.Do(req)
	if err != nil {
		// url.Error contains the full URL. Reduce it to the operation and inner
		// transport error, then redact any remaining URL-like text.
		msg := err.Error()
		var ue *url.Error
		if errors.As(err, &ue) {
			msg = ue.Err.Error()
		}
		msg = strings.ReplaceAll(msg, rawURL, safety.RedactURL(rawURL))
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "subscription download from %s failed: %s", u.Host, safety.RedactText(msg))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "subscription server %s returned HTTP %d", u.Host, resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "subscription from %s exceeds the %d MiB limit", u.Host, maxBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "subscription download from %s was interrupted: %s", u.Host, safety.SafeErr(err))
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "subscription from %s exceeds the %d MiB limit", u.Host, maxBytes>>20)
	}
	if len(data) == 0 {
		return nil, nil, apperr.New(apperr.CodeUpdateFailed, "subscription server %s returned an empty body", u.Host)
	}
	return data, resp.Header.Clone(), nil
}

func looksLikeHTML(data []byte) bool {
	s := strings.TrimPrefix(string(data), "\ufeff")
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "<")
}

func sanitizeStatusError(err error) string {
	if err == nil {
		return ""
	}
	s := safety.SafeErr(err)
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}
