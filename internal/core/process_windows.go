//go:build windows

package core

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func terminateProcess(p *os.Process) error {
	// Windows has no portable SIGTERM for arbitrary processes. Kill is the
	// documented development fallback; production targets Linux systemd.
	return p.Kill()
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE (not exported by x/sys/windows)
}

func terminatePID(pid int) error {
	if pid <= 0 {
		return errors.New("invalid pid")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}

func killPID(pid int) error { return terminatePID(pid) }

func processMatchesBinary(pid int, binaryPath string) bool { return false }
