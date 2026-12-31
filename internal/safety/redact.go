// Package safety contains redaction helpers for logs, errors and UI output.
package safety

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/termclash/termclash/internal/textutil"
)

var secretPattern = regexp.MustCompile(`(?i)(["']?(?:secret|password|passwd|token|authorization|uuid|private[-_]?key|pre-shared-key)["']?\s*[:=]\s*["']?)([^\s"'&,;}]+)`)
var urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// SubscriptionHost never displays paths, userinfo, queries or fragments.
func SubscriptionHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "[hidden]"
	}
	return textutil.Sanitize(u.Hostname())
}

// RedactURL removes userinfo, query values and fragments while keeping enough
// of a subscription address for a human to recognise it.
func RedactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[invalid-url]"
	}
	u.User = nil
	u.Fragment = ""
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			q.Set(k, "REDACTED")
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// RedactText masks common secret assignments and URL credentials/queries.
func RedactText(s string) string {
	if s == "" {
		return ""
	}
	s = textutil.Sanitize(s)
	out := secretPattern.ReplaceAllString(s, "${1}[REDACTED]")
	out = urlPattern.ReplaceAllStringFunc(out, func(match string) string {
		// Trailing punctuation is not part of the URL.
		trimmed := strings.TrimRight(match, ".,;:)]}")
		suffix := strings.TrimSuffix(match, trimmed)
		return RedactURL(trimmed) + suffix
	})
	return out
}

// SafeErr returns a redacted, single-line error suitable for logs or RPC.
func SafeErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	return RedactText(s)
}
