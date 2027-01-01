//go:build !linux && !darwin

package run

// watchLogWrites cannot watch a file here: the wait polls.
func watchLogWrites(string) (<-chan struct{}, func()) { return nil, func() {} }
