//go:build linux

package daemon

import "os"

// IsRoot reports whether the process has effective UID 0.
func IsRoot() bool { return os.Geteuid() == 0 }
