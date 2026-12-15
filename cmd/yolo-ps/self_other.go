//go:build !darwin && !linux

package main

import (
	"fmt"
	"runtime"
)

func readSelfProcs() ([]selfProc, error) {
	return nil, fmt.Errorf("--self is not supported on %s", runtime.GOOS)
}
