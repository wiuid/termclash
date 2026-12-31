// Package model contains the domain and wire types shared by TermClash.
package model

import (
	"fmt"
	"strings"
	"time"
)

// CoreType identifies a supported proxy core.
type CoreType string

const (
	CoreMihomo  CoreType = "mihomo"
	CoreSingBox CoreType = "sing-box"
)

// SupportedCores is the canonical, ordered core list.
var SupportedCores = []CoreType{CoreMihomo, CoreSingBox}

// ParseCore validates and normalises a user supplied core name.
func ParseCore(s string) (CoreType, error) {
	c := CoreType(strings.ToLower(strings.TrimSpace(s)))
	if c.Valid() {
		return c, nil
	}
	return "", fmt.Errorf("unknown core %q (expected mihomo or sing-box)", s)
}

// Valid reports whether c is a supported core.
func (c CoreType) Valid() bool { return c == CoreMihomo || c == CoreSingBox }

// String implements fmt.Stringer.
func (c CoreType) String() string { return string(c) }

// ConfigExtension returns the canonical config extension for core c.
func (c CoreType) ConfigExtension() string {
	if c == CoreSingBox {
		return "json"
	}
	return "yaml"
}

// SourceType describes where a profile's content came from.
type SourceType string

const (
	SourceURL  SourceType = "url"
	SourceFile SourceType = "file"
)

// Profile is the on-disk metadata of a managed configuration.
type Profile struct {
	ID                    string     `json:"id"`
	Name                  string     `json:"name"`
	SourceType            SourceType `json:"source_type"`
	SourceURL             string     `json:"source_url,omitempty"`
	CoreType              CoreType   `json:"core_type"`
	FilePath              string     `json:"file_path"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
	LastUpdatedAt         *time.Time `json:"last_updated_at"`
	LastUpdateStatus      string     `json:"last_update_status"`
	LastUpdateError       string     `json:"last_update_error,omitempty"`
	AutoUpdate            bool       `json:"auto_update"`
	UpdateIntervalMinutes int        `json:"update_interval_minutes,omitempty"`
	NextUpdateAt          *time.Time `json:"next_update_at,omitempty"`
	// Subscription quota parsed from the Subscription-Userinfo response header.
	// SubscriptionExpire is Unix seconds; zero means the server omitted it.
	SubscriptionUpload   int64 `json:"subscription_upload,omitempty"`
	SubscriptionDownload int64 `json:"subscription_download,omitempty"`
	SubscriptionTotal    int64 `json:"subscription_total,omitempty"`
	SubscriptionExpire   int64 `json:"subscription_expire,omitempty"`
}

// Backup describes one previous version of a profile configuration.
type Backup struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Size      int64     `json:"size"`
}

// ActiveRuntime is the daemon's private description of the managed core
// process. APISecret is persisted in a 0600 state file and is never returned
// to CLI/TUI clients.
type ActiveRuntime struct {
	TUNBackup   string    `json:"tun_backup,omitempty"`
	Routed      bool      `json:"routed,omitempty"`
	TrialUntil  int64     `json:"trial_until,omitempty"`
	Revision    int64     `json:"revision,omitempty"`
	Core        CoreType  `json:"core"`
	ProfileID   string    `json:"profile_id"`
	ProfileName string    `json:"profile_name,omitempty"`
	PID         int       `json:"pid"`
	APIAddr     string    `json:"api_addr"`
	APISecret   string    `json:"api_secret"`
	ConfigPath  string    `json:"config_path"`
	BinaryPath  string    `json:"binary_path"`
	Version     string    `json:"version"`
	StartedAt   time.Time `json:"started_at"`
}

// ActiveInfo is the client-safe view of ActiveRuntime.
type ActiveInfo struct {
	ManagedTUN  bool      `json:"managed_tun,omitempty"`
	Routed      bool      `json:"routed,omitempty"`
	TrialUntil  int64     `json:"trial_until,omitempty"`
	Pending     bool      `json:"pending,omitempty"`
	Core        CoreType  `json:"core"`
	ProfileID   string    `json:"profile_id"`
	ProfileName string    `json:"profile_name"`
	PID         int       `json:"pid"`
	APIAddr     string    `json:"api_addr"`
	Version     string    `json:"version"`
	StartedAt   time.Time `json:"started_at"`
}

// LastExit records the last managed process exit observed by the daemon.
type LastExit struct {
	Core      CoreType  `json:"core"`
	ProfileID string    `json:"profile_id"`
	PID       int       `json:"pid"`
	At        time.Time `json:"at"`
	Reason    string    `json:"reason,omitempty"`
	Abnormal  bool      `json:"abnormal"`
}

// CoreInfo is a summary of installed versions for one core.
type CoreInfo struct {
	Core          CoreType `json:"core"`
	Installed     bool     `json:"installed"`
	Versions      []string `json:"versions"`
	ActiveVersion string   `json:"active_version,omitempty"`
}

// InstallResult is returned after a core installation request.
type InstallResult struct {
	Core             CoreType `json:"core"`
	Version          string   `json:"version"`
	BinaryPath       string   `json:"binary_path"`
	SHA256           string   `json:"sha256"`
	AlreadyInstalled bool     `json:"already_installed"`
	Verified         bool     `json:"verified"`
}

// Status is the dashboard snapshot.
type Status struct {
	Version        string            `json:"version"`
	StartedAt      time.Time         `json:"started_at"`
	Active         *ActiveInfo       `json:"active,omitempty"`
	LastExit       *LastExit         `json:"last_exit,omitempty"`
	ProfileCount   int               `json:"profile_count"`
	Cores          []CoreInfo        `json:"cores"`
	SupportedCores []CoreType        `json:"supported_cores"`
	LastProfileID  string            `json:"last_profile_id,omitempty"`
	SystemProxy    SystemProxyStatus `json:"system_proxy"`
}

// ProxyNodeStatus distinguishes an untested node from one the core reports as
// healthy or failed. Older peers may omit Status; EffectiveStatus infers a
// compatible value from Alive and Latency.
type ProxyNodeStatus string

const (
	ProxyNodeUnknown ProxyNodeStatus = "unknown"
	ProxyNodeAlive   ProxyNodeStatus = "alive"
	ProxyNodeFailed  ProxyNodeStatus = "failed"
)

// ProxyNode is one outbound inside a proxy group. A node may itself be a
// nested strategy group (for example Auto/URLTest); use IsProxyGroupType to
// tell the two apart when rendering counts and status.
type ProxyNode struct {
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	Latency int             `json:"latency"` // milliseconds; -1 means not measured yet
	Alive   bool            `json:"alive"`
	Status  ProxyNodeStatus `json:"status,omitempty"`
}

// EffectiveStatus returns the node's explicit status, falling back to the
// legacy Alive/Latency fields for data produced by older daemons.
func (n ProxyNode) EffectiveStatus() ProxyNodeStatus {
	switch n.Status {
	case ProxyNodeUnknown, ProxyNodeAlive, ProxyNodeFailed:
		return n.Status
	}
	if n.Alive || n.Latency > 0 {
		return ProxyNodeAlive
	}
	return ProxyNodeUnknown
}

// IsProxyGroupType reports whether a core-reported outbound type is a proxy
// strategy group rather than a concrete proxy node.
func IsProxyGroupType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "selector", "urltest", "url-test", "fallback", "loadbalance",
		"load-balance", "load_balance", "relay", "smart", "fallbackgroup", "loadbalancegroup":
		return true
	default:
		return false
	}
}

// CountProxyNodes splits a group's child entries into concrete nodes and
// nested strategy groups.
func CountProxyNodes(nodes []ProxyNode) (nodeCount, groupCount int) {
	for _, n := range nodes {
		if IsProxyGroupType(n.Type) {
			groupCount++
		} else {
			nodeCount++
		}
	}
	return nodeCount, groupCount
}

// ProxyGroup is a proxy group exposed by the active core.
type ProxyGroup struct {
	Name       string      `json:"name"`
	Type       string      `json:"type"`
	Now        string      `json:"now"`
	Nodes      []ProxyNode `json:"nodes"`
	Selectable bool        `json:"selectable"`
}

// ProxySnapshot is the proxy capability view. Groups reflects each core's
// real capabilities; capabilities that do not exist are never synthesised.
type ProxySnapshot struct {
	Available bool         `json:"available"`
	Reason    string       `json:"reason,omitempty"`
	Groups    []ProxyGroup `json:"groups"`
}

// Connection is one live TCP/UDP connection reported by the active core's
// local management API. Missing upstream fields decode to their zero values.
type Connection struct {
	ID              string    `json:"id"`
	Network         string    `json:"network"`
	Type            string    `json:"type"`
	Host            string    `json:"host"`
	DestinationIP   string    `json:"destination_ip"`
	DestinationPort int       `json:"destination_port"`
	SourceIP        string    `json:"source_ip"`
	SourcePort      int       `json:"source_port"`
	Process         string    `json:"process"`
	Rule            string    `json:"rule"`
	RulePayload     string    `json:"rule_payload"`
	Chains          []string  `json:"chains"`
	Upload          int64     `json:"upload"`
	Download        int64     `json:"download"`
	Start           time.Time `json:"start"`
}

// ConnectionSnapshot is the live connection view returned by requests.snapshot.
type ConnectionSnapshot struct {
	UploadTotal   int64        `json:"upload_total"`
	DownloadTotal int64        `json:"download_total"`
	Connections   []Connection `json:"connections"`
}

// ProxyEndpoint lists the full loopback proxy URLs advertised by the active
// runtime configuration. An empty field means that protocol is not listening.
type ProxyEndpoint struct {
	HTTP  string `json:"http,omitempty"`
	SOCKS string `json:"socks,omitempty"`
}

// TrafficSample is one dashboard traffic rate sample in bytes per second.
type TrafficSample struct {
	Time time.Time `json:"time"`
	Up   int64     `json:"up"`
	Down int64     `json:"down"`
}

// TrafficMonitor summarises the active core's live traffic rates, peaks, totals
// and a bounded history of recent samples.
type TrafficMonitor struct {
	Up        int64           `json:"up"`
	Down      int64           `json:"down"`
	UpPeak    int64           `json:"up_peak"`
	DownPeak  int64           `json:"down_peak"`
	UpTotal   int64           `json:"up_total"`
	DownTotal int64           `json:"down_total"`
	Samples   []TrafficSample `json:"samples"`
}

// ProxyModes is the ordered set of Clash routing modes TermClash exposes.
var ProxyModes = []string{"rule", "global", "direct"}

// ValidProxyMode reports whether mode is one of the lowercase modes in
// ProxyModes.
func ValidProxyMode(mode string) bool {
	for _, m := range ProxyModes {
		if mode == m {
			return true
		}
	}
	return false
}

// ProxyMode describes the active core's routing-mode capability. Supported is
// false when the active core does not expose Clash mode switching.
type ProxyMode struct {
	Supported bool     `json:"supported"`
	Mode      string   `json:"mode,omitempty"`
	Modes     []string `json:"modes,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// SystemProxyStatus reports whether the managed login-shell proxy environment
// file is enabled and currently applied to the active runtime.
type SystemProxyStatus struct {
	Enabled bool   `json:"enabled"`
	Applied bool   `json:"applied"`
	Path    string `json:"path"`
	Reason  string `json:"reason,omitempty"`
}

// DashboardSnapshot is the combined dashboard payload: live traffic, live
// connections, routing mode and system-proxy status for the active core.
type DashboardSnapshot struct {
	ConnectionsError string             `json:"connections_error,omitempty"`
	Traffic          TrafficMonitor     `json:"traffic"`
	Connections      ConnectionSnapshot `json:"connections"`
	Mode             ProxyMode          `json:"mode"`
	SystemProxy      SystemProxyStatus  `json:"system_proxy"`
}

// DefaultProxyTestURL is used for delay tests unless the caller overrides it.
const DefaultProxyTestURL = "https://www.gstatic.com/generate_204"

// OperationResult is a generic acknowledgement for stop/select style calls.
type OperationResult struct {
	Message string `json:"message"`
	Changed bool   `json:"changed"`
}
