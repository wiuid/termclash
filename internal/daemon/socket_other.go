//go:build !linux

package daemon

import "os"

func secureSocket(path string, allowNonRoot bool) error {
	return os.Chmod(path, 0o600)
}
