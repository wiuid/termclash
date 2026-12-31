package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/safety"
)

const maxAPIResponse = 16 << 20

// clashClient talks to the local Clash-compatible controller exposed by both
// cores. It intentionally does not honour HTTP_PROXY: management traffic must
// never leave loopback.
type clashClient struct {
	baseURL string
	secret  string
	http    *http.Client
}

type httpStatusError struct {
	Status  int
	Message string
}

func (e *httpStatusError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("core API returned HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("core API returned HTTP %d", e.Status)
}

func newClashClient(apiAddr, secret string) (*clashClient, error) {
	host, port, err := net.SplitHostPort(apiAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid core API address %q", apiAddr)
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("refusing non-loopback core API address %q", apiAddr)
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil, fmt.Errorf("invalid core API port in %q", apiAddr)
	}
	tr := &http.Transport{
		Proxy: nil, // never route controller traffic through an environment proxy
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 15 * time.Second,
		}).DialContext,
		MaxIdleConns:        4,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	return &clashClient{
		baseURL: "http://" + apiAddr,
		secret:  secret,
		http:    &http.Client{Transport: tr, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (c *clashClient) do(ctx context.Context, method, path string, query url.Values, body any) ([]byte, int, error) {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse+1))
	if readErr != nil {
		return nil, resp.StatusCode, readErr
	}
	if len(data) > maxAPIResponse {
		return nil, resp.StatusCode, fmt.Errorf("core API response exceeds %d bytes", maxAPIResponse)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, resp.StatusCode, errors.New("refused controller redirect")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		var payload struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(data, &payload) == nil {
			msg = payload.Message
			if msg == "" {
				msg = payload.Error
			}
		}
		if msg == "" {
			msg = strings.TrimSpace(string(data))
			if len(msg) > 300 {
				msg = msg[:300]
			}
		}
		return data, resp.StatusCode, &httpStatusError{Status: resp.StatusCode, Message: safety.RedactText(msg)}
	}
	return data, resp.StatusCode, nil
}

// health checks an authenticated endpoint. Mihomo serves /version; sing-box
// may not, so a 404/405 falls back to /proxies, which is always authenticated.
func (c *clashClient) health(ctx context.Context) error {
	_, status, err := c.do(ctx, http.MethodGet, "/version", nil, nil)
	if err == nil {
		return nil
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		_, _, fallbackErr := c.do(ctx, http.MethodGet, "/proxies", nil, nil)
		return fallbackErr
	}
	return err
}

type clashHistory struct {
	Delay int `json:"delay"`
}

type clashProxy struct {
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Now     string         `json:"now"`
	All     []string       `json:"all"`
	Alive   *bool          `json:"alive"`
	History []clashHistory `json:"history"`
}

type clashProxiesResponse struct {
	Proxies map[string]clashProxy `json:"proxies"`
}

// Both bundled cores may encode ports as strings. Empty ports are unknown.
type clashPort uint16

func (p *clashPort) UnmarshalJSON(data []byte) error {
	var s string
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
	} else if string(data) != "null" {
		s = string(data)
	}
	if s == "" {
		*p = 0
		return nil
	}
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return errors.New("invalid connection port")
	}
	*p = clashPort(n)
	return nil
}

// clashConnectionMetadata is the subset of Clash's connection metadata that
// TermClash displays. Every field is optional so older/newer cores that omit
// fields still decode.
type clashConnectionMetadata struct {
	Network         string    `json:"network"`
	Type            string    `json:"type"`
	Host            string    `json:"host"`
	DestinationIP   string    `json:"destinationIP"`
	DestinationPort clashPort `json:"destinationPort"`
	SourceIP        string    `json:"sourceIP"`
	SourcePort      clashPort `json:"sourcePort"`
	Process         string    `json:"process"`
	ProcessPath     string    `json:"processPath"`
}

type clashConnection struct {
	ID          string                  `json:"id"`
	Metadata    clashConnectionMetadata `json:"metadata"`
	Upload      int64                   `json:"upload"`
	Download    int64                   `json:"download"`
	Start       time.Time               `json:"start"`
	Chains      []string                `json:"chains"`
	Rule        string                  `json:"rule"`
	RulePayload string                  `json:"rulePayload"`
}

type clashConnectionsResponse struct {
	UploadTotal   int64             `json:"uploadTotal"`
	DownloadTotal int64             `json:"downloadTotal"`
	Connections   []clashConnection `json:"connections"`
}

// groups returns real groups from the core's /proxies endpoint. Only groups
// whose type supports manual selection are marked Selectable.
func (c *clashClient) groups(ctx context.Context) (model.ProxySnapshot, error) {
	data, _, err := c.do(ctx, http.MethodGet, "/proxies", nil, nil)
	if err != nil {
		return model.ProxySnapshot{}, err
	}
	var resp clashProxiesResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return model.ProxySnapshot{}, fmt.Errorf("decode core proxy list: %w", err)
	}
	names := make([]string, 0, len(resp.Proxies))
	for name, p := range resp.Proxies {
		if len(p.All) > 0 || p.Type == "Selector" || p.Type == "URLTest" || p.Type == "Fallback" || p.Type == "LoadBalance" {
			// Keep only real group objects. A specific proxy might carry an empty
			// all field; use presence of explicit group metadata as the signal.
			if len(p.All) > 0 {
				names = append(names, name)
			}
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i] == "GLOBAL" {
			return true
		}
		if names[j] == "GLOBAL" {
			return false
		}
		return names[i] < names[j]
	})
	groups := make([]model.ProxyGroup, 0, len(names))
	for _, name := range names {
		p := resp.Proxies[name]
		g := model.ProxyGroup{
			Name:       name,
			Type:       p.Type,
			Now:        p.Now,
			Selectable: strings.EqualFold(p.Type, "Selector"),
			Nodes:      make([]model.ProxyNode, 0, len(p.All)),
		}
		for _, childName := range p.All {
			child, ok := resp.Proxies[childName]
			if !ok {
				g.Nodes = append(g.Nodes, model.ProxyNode{
					Name:    childName,
					Type:    "Unknown",
					Latency: -1,
					Status:  model.ProxyNodeUnknown,
				})
				continue
			}
			g.Nodes = append(g.Nodes, proxyNodeFromClash(childName, child))
		}
		groups = append(groups, g)
	}
	return model.ProxySnapshot{Available: true, Groups: groups}, nil
}

func proxyNodeFromClash(name string, child clashProxy) model.ProxyNode {
	n := model.ProxyNode{
		Name:    name,
		Type:    child.Type,
		Latency: -1,
		Status:  model.ProxyNodeUnknown,
	}
	if len(child.History) > 0 {
		last := child.History[len(child.History)-1]
		if last.Delay > 0 {
			n.Latency = last.Delay
			n.Alive = true
			n.Status = model.ProxyNodeAlive
		} else {
			n.Status = model.ProxyNodeFailed
		}
	}
	if child.Alive != nil {
		if *child.Alive {
			n.Alive = true
			n.Status = model.ProxyNodeAlive
		} else {
			n.Alive = false
			n.Latency = -1
			n.Status = model.ProxyNodeFailed
		}
	}
	return n
}

// connections returns the core's live connection table, newest first. Missing
// or empty lists are normalised to an empty, non-nil slice so the wire shape is
// always [] rather than null.
func (c *clashClient) connections(ctx context.Context) (model.ConnectionSnapshot, error) {
	data, _, err := c.do(ctx, http.MethodGet, "/connections", nil, nil)
	if err != nil {
		return model.ConnectionSnapshot{}, apperr.Wrap(apperr.CodeFailedPrecondition, err, "fetch live connections")
	}
	var resp clashConnectionsResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return model.ConnectionSnapshot{}, fmt.Errorf("decode core connections: %w", err)
	}
	snap := model.ConnectionSnapshot{
		UploadTotal:   resp.UploadTotal,
		DownloadTotal: resp.DownloadTotal,
		Connections:   make([]model.Connection, 0, len(resp.Connections)),
	}
	for _, cc := range resp.Connections {
		m := cc.Metadata
		process := m.Process
		if process == "" {
			process = m.ProcessPath
		}
		chains := make([]string, len(cc.Chains))
		copy(chains, cc.Chains)
		snap.Connections = append(snap.Connections, model.Connection{
			ID:              cc.ID,
			Network:         m.Network,
			Type:            m.Type,
			Host:            m.Host,
			DestinationIP:   m.DestinationIP,
			DestinationPort: int(m.DestinationPort),
			SourceIP:        m.SourceIP,
			SourcePort:      int(m.SourcePort),
			Process:         process,
			Rule:            cc.Rule,
			RulePayload:     cc.RulePayload,
			Chains:          chains,
			Upload:          cc.Upload,
			Download:        cc.Download,
			Start:           cc.Start,
		})
	}
	sort.SliceStable(snap.Connections, func(i, j int) bool {
		return snap.Connections[i].Start.After(snap.Connections[j].Start)
	})
	return snap, nil
}

// closeConnection asks the core to terminate one live connection by id. An
// empty id is rejected before any request is built: the bare /connections
// endpoint means "close all" on some controllers.
func (c *clashClient) closeConnection(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "a connection id is required")
	}
	_, _, err := c.do(ctx, http.MethodDelete, "/connections/"+url.PathEscape(id), nil, nil)
	if err == nil {
		return nil
	}
	var se *httpStatusError
	if errors.As(err, &se) {
		if se.Status == http.StatusNotFound {
			return apperr.Hint(apperr.New(apperr.CodeNotFound, "connection %q was not found", id),
				"Refresh the connection list; the connection may have already closed.")
		}
	}
	return apperr.Wrap(apperr.CodeFailedPrecondition, err, "close connection %q", id)
}

// mode reads the core's current routing mode from GET /configs.
func (c *clashClient) mode(ctx context.Context) (string, error) {
	data, _, err := c.do(ctx, http.MethodGet, "/configs", nil, nil)
	if err != nil {
		return "", apperr.Wrap(apperr.CodeFailedPrecondition, err, "read core mode")
	}
	var payload struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", fmt.Errorf("decode core config: %w", err)
	}
	mode := strings.ToLower(strings.TrimSpace(payload.Mode))
	if mode == "" {
		return "", apperr.New(apperr.CodeFailedPrecondition, "core config did not include a routing mode")
	}
	return mode, nil
}

// setMode updates the core routing mode with PATCH /configs. Only the lowercase
// Clash modes rule, global and direct are accepted.
func (c *clashClient) setMode(ctx context.Context, mode string) error {
	if !model.ValidProxyMode(mode) {
		return apperr.New(apperr.CodeInvalidArgument, "proxy mode must be one of rule, global or direct")
	}
	_, _, err := c.do(ctx, http.MethodPatch, "/configs", nil, map[string]string{"mode": mode})
	if err != nil {
		return apperr.Wrap(apperr.CodeFailedPrecondition, err, "set proxy mode %q", mode)
	}
	return nil
}

func escapeProxyName(name string) string {
	// PathEscape escapes slashes as %2F, which controllers decode back into the
	// proxy name. Avoid path.Join's cleaning of slashes.
	return url.PathEscape(name)
}

func (c *clashClient) selectProxy(ctx context.Context, group, node string) error {
	path := "/proxies/" + escapeProxyName(group)
	_, status, err := c.do(ctx, http.MethodPut, path, nil, map[string]string{"name": node})
	if err != nil {
		var se *httpStatusError
		if errors.As(err, &se) {
			switch se.Status {
			case http.StatusNotFound:
				return apperr.Hint(apperr.New(apperr.CodeFailedPrecondition, "group %q is not available in the active core", group),
					"Refresh proxies; only groups reported as selectable can be switched.")
			case http.StatusBadRequest, http.StatusUnprocessableEntity:
				return apperr.New(apperr.CodeFailedPrecondition, "the active core rejected node %q for group %q: %s", node, group, se.Message)
			}
			if status == http.StatusMethodNotAllowed {
				return apperr.New(apperr.CodeUnsupported, "the active core does not support selecting nodes in group %q", group)
			}
		}
		return apperr.Wrap(apperr.CodeFailedPrecondition, err, "select proxy %q in group %q", node, group)
	}
	return nil
}

func (c *clashClient) testProxy(ctx context.Context, name, testURL string) (int, error) {
	if testURL == "" {
		testURL = model.DefaultProxyTestURL
	}
	u, err := url.Parse(testURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return 0, apperr.New(apperr.CodeInvalidArgument, "test URL must be an absolute http(s) URL")
	}
	q := url.Values{}
	q.Set("timeout", "5000")
	q.Set("url", testURL)
	data, _, err := c.do(ctx, http.MethodGet, "/proxies/"+escapeProxyName(name)+"/delay", q, nil)
	if err != nil {
		var se *httpStatusError
		if errors.As(err, &se) {
			if se.Status == http.StatusNotFound {
				return 0, apperr.New(apperr.CodeNotFound, "proxy or group %q was not found", name)
			}
			if se.Status == http.StatusRequestTimeout || se.Status == http.StatusGatewayTimeout {
				return 0, apperr.New(apperr.CodeFailedPrecondition, "latency test for %q timed out: %s", name, se.Message)
			}
		}
		return 0, apperr.Wrap(apperr.CodeFailedPrecondition, err, "latency test for %q", name)
	}
	var payload struct {
		Delay int `json:"delay"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return 0, fmt.Errorf("decode delay for %q: %w", name, err)
	}
	if payload.Delay <= 0 {
		return 0, apperr.New(apperr.CodeFailedPrecondition, "latency test for %q returned no usable delay", name)
	}
	return payload.Delay, nil
}
