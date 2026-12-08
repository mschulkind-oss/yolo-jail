//go:build !linux && !darwin

package run

func watchTargetPath(string) pathWatcher { return nil }
