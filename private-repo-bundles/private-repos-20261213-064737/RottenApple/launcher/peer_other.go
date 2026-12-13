//go:build !linux && !darwin

package launcher

import "net"

// peerPID is not implemented here (Windows uses a named pipe in the shell; see docs/STATUS.md).
func peerPID(net.Conn) (int, bool) { return 0, false }
