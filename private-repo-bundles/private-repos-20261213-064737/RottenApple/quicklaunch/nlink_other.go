//go:build !(linux || darwin)

package quicklaunch

import "io/fs"

// linkCount is not available on this platform; hard links are then only caught at pack time
// (WriteArchive never records them) and by the macOS/Linux builds of ql.
func linkCount(info fs.FileInfo) uint64 { return 1 }
