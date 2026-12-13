//go:build linux

package launcher

import (
	"net"
	"syscall"
)

// peerPID returns the process id on the other end of a unix socket (SO_PEERCRED).
func peerPID(c net.Conn) (int, bool) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	pid, got := 0, false
	_ = raw.Control(func(fd uintptr) {
		cr, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if err == nil {
			pid, got = int(cr.Pid), true
		}
	})
	return pid, got
}
