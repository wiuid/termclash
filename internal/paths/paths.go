// Package paths centralises every filesystem location owned by TermClash.
package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultRoot is the daemon's private state root on a release installation.
const DefaultRoot = "/var/lib/termclash"

// Paths describes the private on-disk layout. Everything except the extracted
// core binaries is kept below 0700 directories with 0600 files.
type Paths struct {
	Root        string
	RunDir      string
	Socket      string
	StateFile   string
	ProfilesDir string
	CoresDir    string
	LogsDir     string
	CoreLog     string
	CoreRunDir  string
}

// New derives all locations from root and an optional socket override.
func New(root, socket string) Paths {
	if strings.TrimSpace(root) == "" {
		root = DefaultRootFromEnv()
	}
	root = filepath.Clean(root)
	runDir := filepath.Join(root, "run")
	if strings.TrimSpace(socket) == "" {
		socket = filepath.Join(runDir, "termclashd.sock")
	}
	return Paths{
		Root:        root,
		RunDir:      runDir,
		Socket:      filepath.Clean(socket),
		StateFile:   filepath.Join(root, "state.json"),
		ProfilesDir: filepath.Join(root, "profiles"),
		CoresDir:    filepath.Join(root, "cores"),
		LogsDir:     filepath.Join(root, "logs"),
		CoreLog:     filepath.Join(root, "logs", "core.log"),
		CoreRunDir:  filepath.Join(runDir, "core"),
	}
}

// DefaultRootFromEnv returns TERMCLASH_ROOT when set, otherwise /var/lib/termclash.
func DefaultRootFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("TERMCLASH_ROOT")); v != "" {
		return v
	}
	return DefaultRoot
}

// DefaultSocketFromEnv returns TERMCLASH_SOCKET when set. Otherwise it derives
// the socket from TERMCLASH_ROOT (or the release default).
func DefaultSocketFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("TERMCLASH_SOCKET")); v != "" {
		return v
	}
	return filepath.Join(DefaultRootFromEnv(), "run", "termclashd.sock")
}

// Ensure creates private directories. It deliberately never creates the socket.
func (p Paths) Ensure() error {
	for _, dir := range []string{p.Root, p.ProfilesDir, p.CoresDir, p.LogsDir, p.RunDir, p.CoreRunDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}
