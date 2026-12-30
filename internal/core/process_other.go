//go:build !linux && !windows

package core

import (
	"errors"
	"os"
)

func terminateProcess(p *os.Process) error { return p.Kill() }

func processAlive(pid int) bool { return false }

func terminatePID(pid int) error {
	return errors.New("process signalling is not supported on this platform")
}

func killPID(pid int) error { return terminatePID(pid) }

func processMatchesBinary(pid int, binaryPath string) bool { return false }
