//go:build !linux

package daemon

// IsRoot is false off Linux: production management sockets are Linux-only.
func IsRoot() bool { return false }
