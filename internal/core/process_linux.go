//go:build linux

package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func terminateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	data, err := os.ReadFile(filepath.Join("/proc", itoa(pid), "stat"))
	if err != nil {
		// If /proc is unavailable, retain the kill(pid, 0) result. Otherwise a
		// missing stat entry means the process vanished between the two checks.
		if errors.Is(err, os.ErrNotExist) {
			if _, selfErr := os.Stat("/proc/self/stat"); selfErr == nil {
				return false
			}
		}
		return true
	}
	return !processIsDeadStat(data)
}

// processIsDeadStat reports whether a /proc/<pid>/stat record describes a
// zombie or already-dead task. Linux keeps kill(pid, 0) successful for zombies
// until their parent reaps them.
func processIsDeadStat(stat []byte) bool {
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 || end+2 >= len(stat) {
		return false
	}
	switch stat[end+2] {
	case 'Z', 'X', 'x':
		return true
	default:
		return false
	}
}

func terminatePID(pid int) error {
	if pid <= 0 {
		return errors.New("invalid pid")
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

func killPID(pid int) error {
	if pid <= 0 {
		return errors.New("invalid pid")
	}
	return syscall.Kill(pid, syscall.SIGKILL)
}

// processMatchesBinary helps distinguish a core left over from a previous
// daemon from an unrelated process that happens to have reused the same PID.
func processMatchesBinary(pid int, binaryPath string) bool {
	if pid <= 0 || binaryPath == "" {
		return false
	}
	exe, err := os.Readlink(filepath.Join("/proc", itoa(pid), "exe"))
	if err != nil {
		return false
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	want, err := filepath.Abs(binaryPath)
	if err != nil {
		return false
	}
	return filepath.Clean(exe) == filepath.Clean(want)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
