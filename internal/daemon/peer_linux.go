//go:build linux

package daemon

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// checkPeerCredentials is defence in depth on top of the 0600 socket: only UID
// 0 may issue management RPCs in production.
func checkPeerCredentials(conn net.Conn, allowNonRoot bool) error {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("RPC connection is not a Unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if sockErr != nil {
		return sockErr
	}
	if cred == nil {
		return fmt.Errorf("peer credentials are unavailable")
	}
	if !allowNonRoot && cred.Uid != 0 {
		return fmt.Errorf("management socket only accepts root peers (uid=%d)", cred.Uid)
	}
	return nil
}
