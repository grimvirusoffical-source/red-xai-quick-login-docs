//go:build linux || darwin

package quicklaunch

import (
	"io/fs"
	"syscall"
)

// linkCount returns the hard-link count of a file (1 if unknown).
func linkCount(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
