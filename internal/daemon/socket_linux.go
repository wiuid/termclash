//go:build linux

package daemon

import "os"

func secureSocket(path string, allowNonRoot bool) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	if !allowNonRoot {
		return os.Chown(path, 0, 0)
	}
	return nil
}
