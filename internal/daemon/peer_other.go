//go:build !linux

package daemon

import "net"

func checkPeerCredentials(conn net.Conn, allowNonRoot bool) error { return nil }
