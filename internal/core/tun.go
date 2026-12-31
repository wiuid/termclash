package core

import (
	"context"
	"net"
	"os"
	"time"

	"github.com/termclash/termclash/internal/adapter"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
)

func tunState(msg string) (model.OperationResult, error) {
	return model.OperationResult{}, apperr.New(apperr.CodeFailedPrecondition, "%s", msg)
}
func tunOK(msg string) (model.OperationResult, error) {
	return model.OperationResult{Message: msg, Changed: true}, nil
}

// Managed TUNs live for one running session. Keep a byte copy until the
// operator disables the interface. Never generate routes unless requested.
func (m *Manager) TUN(ctx context.Context, action, exclude string) (model.OperationResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return tunState("no active core")
	}
	a := m.current.active
	switch action {
	case "confirm":
		if a.TrialUntil == 0 || time.Now().Unix() >= a.TrialUntil {
			return tunState("no pending TUN trial")
		}
		m.state.Active.TrialUntil = 0
		if err := m.saveStateLocked(); err != nil {
			m.state.Active.TrialUntil = a.TrialUntil
			return model.OperationResult{}, err
		}
		m.current.active.TrialUntil = 0
		return tunOK("TUN confirmed for this session")
	case "off":
		if a.TUNBackup == "" {
			return tunState("no managed TUN")
		}
		if err := m.undoTUNLocked(); err != nil {
			return model.OperationResult{}, err
		}
		return tunOK("Previous runtime restored")
	case "check", "on":
	default:
		return model.OperationResult{}, apperr.New(apperr.CodeInvalidArgument, "invalid TUN action")
	}
	if a.TUNBackup != "" {
		return tunState("managed TUN is already active")
	}
	data, err := os.ReadFile(a.ConfigPath)
	if err != nil {
		return model.OperationResult{}, err
	}
	data, err = adapter.TUNConfig(a.Core, data, exclude)
	if err != nil {
		return model.OperationResult{}, err
	}
	trial, err := m.rollbackPlanLocked(a)
	if err != nil {
		return model.OperationResult{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(trial.runtimePath)
		}
	}()
	if err = fsutil.WriteFileAtomic(trial.runtimePath, data, 0600); err != nil {
		return model.OperationResult{}, err
	}
	if err = m.adapters[a.Core].Validate(ctx, a.BinaryPath, trial.runtimePath); err != nil {
		return model.OperationResult{}, err
	}
	if action == "check" {
		return model.OperationResult{Message: "TUN configuration validated; no routes changed"}, nil
	}
	if m.p.Root != paths.DefaultRoot {
		return tunState("managed TUN disabled in development roots")
	}
	if _, err = os.Stat("/dev/net/tun"); err != nil {
		return tunState("/dev/net/tun unavailable")
	}
	if _, err = net.InterfaceByName(adapter.TUNDevice); err == nil {
		return tunState("tc-tun0 already exists")
	}
	previous, err := m.rollbackPlanLocked(a)
	if err != nil {
		return model.OperationResult{}, err
	}
	if _, err = m.stopLocked(ctx, "TUN trial"); err != nil {
		_ = os.Remove(previous.runtimePath)
		return model.OperationResult{}, err
	}
	trial.backup = previous.runtimePath
	trial.routed = exclude != ""
	trial.until = time.Now().Add(time.Minute).Unix()
	_, _, err = m.launchPreparedLocked(ctx, trial)
	if err != nil {
		recovery, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, _, e := m.launchPreparedLocked(recovery, previous); e != nil {
			return tunState("TUN failed and the previous core could not restart")
		}
		return tunState("TUN failed; previous core restored")
	}
	keep = true
	if iface, e := net.InterfaceByName(adapter.TUNDevice); e != nil || iface.Flags&net.FlagUp == 0 {
		if err = m.undoTUNLocked(); err != nil {
			return model.OperationResult{}, err
		}
		return tunState("TUN interface did not come up; previous core restored")
	}
	m.scheduleTUNLocked()
	return tunOK("TUN trial active. Verify access and run termclash tun confirm within 60 seconds or it will revert.")
}

func (m *Manager) scheduleTUNLocked() {
	rp := m.current
	if rp == nil || rp.active.TrialUntil == 0 {
		return
	}
	time.AfterFunc(time.Until(time.Unix(rp.active.TrialUntil, 0)), func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.current == rp && rp.active.TrialUntil != 0 {
			if err := m.undoTUNLocked(); err != nil {
				m.logger.Error("TUN timeout recovery failed")
			}
		}
	})
}

func (m *Manager) undoTUNLocked() error {
	a := m.current.active
	previous := launchPlan{core: a.Core, revision: a.Revision, profileID: a.ProfileID, profileName: a.ProfileName,
		runtimePath: a.TUNBackup, apiAddr: a.APIAddr, secret: a.APISecret, binaryPath: a.BinaryPath, version: a.Version}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if _, err := m.stopLocked(ctx, "TUN restore"); err != nil {
		return err
	}
	_, _, err := m.launchPreparedLocked(ctx, previous)
	return err
}
