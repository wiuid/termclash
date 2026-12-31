package core

import (
	"context"
	"testing"
	"time"
)

func TestTUNTimeoutRestoresPreviousRuntime(t *testing.T) {
	env := newCoreEnv(t)
	p := env.add(t, "trial", "mode: rule\n", "mihomo")
	m := env.m
	ctx := context.Background()
	a, err := m.Start(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.TUN(ctx, "on", ""); err == nil {
		t.Fatal("development root allowed TUN")
	}
	m.mu.Lock()
	undo, err := m.rollbackPlanLocked(m.current.active)
	if err != nil {
		m.mu.Unlock()
		t.Fatal(err)
	}
	m.current.active.TUNBackup = undo.runtimePath
	m.current.active.TrialUntil = time.Now().Unix() - 1
	m.scheduleTUNLocked()
	m.mu.Unlock()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if got := m.ActiveInfo(); got != nil && got.PID != a.PID && !got.ManagedTUN && got.ProfileID == p.ID {
			return
		}
		time.Sleep(time.Millisecond * 5)
	}
	t.Fatal("trial was not reverted")
}
