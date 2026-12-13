//go:build darwin

package launcher

import (
	"net"
	"syscall"
)

// peerPID uses LOCAL_PEERPID. WRITTEN FOR macOS BUT NOT RUN ON A MAC: this machine is Linux.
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
		const solLocal, localPeerPID = 0, 2
		p, err := syscall.GetsockoptInt(int(fd), solLocal, localPeerPID)
		if err == nil {
			pid, got = p, true
		}
	})
	return pid, got
}
