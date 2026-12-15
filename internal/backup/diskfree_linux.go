//go:build linux

package backup

import "syscall"

// freeDiskBytes reports the space available to this process on the
// filesystem holding path.
func freeDiskBytes(path string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, false
	}
	return st.Bavail * uint64(st.Bsize), true
}
