package profile

import (
	"net/http"
	"strconv"
	"strings"
)

// SubscriptionQuota is the traffic quota metadata a subscription server
// advertises in its Subscription-Userinfo response header. Zero values mean the
// server did not advertise that field.
type SubscriptionQuota struct {
	Upload   int64
	Download int64
	Total    int64
	Expire   int64 // Unix seconds
}

// subscriptionQuotaFromHeader parses every Subscription-Userinfo value on h.
// http.Header.Values performs a case-insensitive lookup of the header name.
func subscriptionQuotaFromHeader(h http.Header) SubscriptionQuota {
	if h == nil {
		return SubscriptionQuota{}
	}
	values := h.Values("Subscription-Userinfo")
	if len(values) == 0 {
		return SubscriptionQuota{}
	}
	return parseSubscriptionUserinfo(strings.Join(values, ";"))
}

// parseSubscriptionUserinfo tolerantly parses header text such as
// "upload=123; download=456; total=789; expire=1700000000". Keys are matched
// case-insensitively, surrounding spaces are ignored, unknown keys are skipped
// and negative or non-numeric values are ignored. Later valid duplicates win.
func parseSubscriptionUserinfo(raw string) SubscriptionQuota {
	var q SubscriptionQuota
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ';' || r == ',' || r == '\n' || r == '\r'
	})
	for _, part := range parts {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = strings.TrimSpace(value[1 : len(value)-1])
		}
		if value == "" {
			continue
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch key {
		case "upload":
			q.Upload = n
		case "download":
			q.Download = n
		case "total":
			q.Total = n
		case "expire":
			q.Expire = n
		}
	}
	return q
}
