//go:build !linux

package backup

// freeDiskBytes is only implemented on Linux; elsewhere the free-space check
// before a restore is skipped.
func freeDiskBytes(string) (uint64, bool) { return 0, false }
