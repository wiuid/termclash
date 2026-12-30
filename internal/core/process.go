package core

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Process is the narrow lifecycle surface Core Manager needs. It is an
// interface so rollback and health-failure paths can be tested deterministically
// without spawning real proxy cores.
type Process interface {
	PID() int
	Done() <-chan error
	Terminate() error
	Kill() error
}

// Starter launches a managed process. The production implementation is
// startRealProcess; tests replace it in the same package.
type Starter func(binary string, args []string, workDir, logPath string) (Process, error)

type realProcess struct {
	cmd  *exec.Cmd
	log  *os.File
	done chan error
}

func (p *realProcess) PID() int           { return p.cmd.Process.Pid }
func (p *realProcess) Done() <-chan error { return p.done }
func (p *realProcess) Terminate() error   { return terminateProcess(p.cmd.Process) }
func (p *realProcess) Kill() error        { return p.cmd.Process.Kill() }

func startRealProcess(binary string, args []string, workDir, logPath string) (Process, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open core log: %w", err)
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = workDir
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, err
	}
	p := &realProcess{cmd: cmd, log: logFile, done: make(chan error, 1)}
	go func() {
		err := cmd.Wait()
		_ = logFile.Close()
		p.done <- err
		close(p.done)
	}()
	return p, nil
}

// externalProcess supervises a core that survived a daemon restart. It polls
// whether the PID still exists and signals it through the OS when requested.
type externalProcess struct {
	pid  int
	done chan error
	once sync.Once
	stop chan struct{}
}

func newExternalProcess(pid int) *externalProcess {
	p := &externalProcess{
		pid:  pid,
		done: make(chan error, 1),
		stop: make(chan struct{}),
	}
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if !processAlive(pid) {
					p.finish(errors.New("managed process is no longer running"))
					return
				}
			case <-p.stop:
				return
			}
		}
	}()
	return p
}

func (p *externalProcess) finish(err error) {
	p.once.Do(func() {
		close(p.stop)
		p.done <- err
		close(p.done)
	})
}

func (p *externalProcess) PID() int           { return p.pid }
func (p *externalProcess) Done() <-chan error { return p.done }
func (p *externalProcess) Terminate() error {
	if !processAlive(p.pid) {
		return nil
	}
	return terminatePID(p.pid)
}
func (p *externalProcess) Kill() error {
	if !processAlive(p.pid) {
		return nil
	}
	return killPID(p.pid)
}
