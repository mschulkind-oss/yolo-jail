//go:build !linux && !darwin

package perf

func renameNoReplaceAt(dirfd int, old, new string) error {
	return traceDeclinedAccounting("atomic no-replace rename is unsupported on this platform")
}
