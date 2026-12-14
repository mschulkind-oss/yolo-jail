//go:build !linux

package entrypoint

func makeContextMountReadOnly(string, []contextKernelMount) error { return nil }
