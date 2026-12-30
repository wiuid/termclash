package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/safety"
)

// Only fixed authenticated read endpoints are exposed.
func InspectMihomo(ctx context.Context, addr, secret, domain string) ([]string, error) {
	c, err := newClashClient(addr, secret)
	if err != nil {
		return nil, err
	}
	path := "/rules"
	var q url.Values
	if domain != "" {
		path = "/dns/query"
		q = url.Values{"name": {domain}, "type": {"A"}}
	}
	data, _, err := c.do(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return nil, apperr.New(apperr.CodeUnsupported, "core could not serve %s; check the active configuration", path)
	}
	var payload struct {
		Rules  []struct{ Type, Payload, Proxy string }
		Status int
		Answer []struct {
			Data string
			TTL  int
		}
	}
	if json.Unmarshal(data, &payload) != nil {
		return nil, apperr.New(apperr.CodeValidationFailed, "invalid inspection response")
	}
	lines := []string{}
	if domain != "" {
		lines = append(lines, fmt.Sprintf("%s  A  status %d", domain, payload.Status))
		for _, r := range payload.Answer {
			lines = append(lines, fmt.Sprintf("%s  TTL %d", safety.RedactText(r.Data), r.TTL))
		}
	} else {
		for _, r := range payload.Rules {
			lines = append(lines, safety.RedactText(strings.Join([]string{r.Type, r.Payload, "→", r.Proxy}, "  ")))
		}
	}
	return lines, nil
}
