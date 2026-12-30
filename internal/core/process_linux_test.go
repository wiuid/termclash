//go:build linux

package core

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestProcessHelperExit(t *testing.T) {
	if os.Getenv("TERMCLASH_TEST_PROCESS_HELPER") != "1" {
		return
	}
	os.Exit(0)
}

func TestProcessAliveRejectsZombie(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessHelperExit$")
	cmd.Env = append(os.Environ(), "TERMCLASH_TEST_PROCESS_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	defer func() { _ = cmd.Wait() }()

	pid := cmd.Process.Pid
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
		if err == nil {
			end := bytes.LastIndexByte(data, ')')
			if end >= 0 && end+2 < len(data) && data[end+2] == 'Z' {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper process %d did not become a zombie", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("processAlive(%d) = true for a zombie process", pid)
	}
}

func TestProcessIsDeadStatHandlesParenthesesInName(t *testing.T) {
	if !processIsDeadStat([]byte("42 (core (test)) Z 1 2 3")) {
		t.Fatal("zombie state was not detected")
	}
	if processIsDeadStat([]byte("42 (core (test)) S 1 2 3")) {
		t.Fatal("sleeping process was reported dead")
	}
	if processIsDeadStat([]byte("malformed")) {
		t.Fatal("malformed stat record was reported dead")
	}
}
