//go:build !linux && !darwin

package run

// watchProcessExit cannot watch a process here: the wait polls.
func watchProcessExit(int) (<-chan struct{}, func()) { return nil, func() {} }
