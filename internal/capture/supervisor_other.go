//go:build !linux

package capture

import (
	"context"
	"fmt"
)

const InstallerSupervisorVerb = "capture-installer-supervise"

func InstallerSupervisorMain([]string) int { return 1 }

func (d *driver) installArtifacts(context.Context) error {
	return fmt.Errorf("yolo could not capture this program: this platform cannot confirm that every program the installer started has stopped. Capture it in a Linux jail instead. A native install is not affected.")
}

func (d *driver) artifactSnapshot() (snapshot, error) {
	return nil, fmt.Errorf("yolo could not capture this program: capture it in a Linux jail instead.")
}
func (d *driver) transferArtifacts(snapshot, *Result) error {
	return fmt.Errorf("yolo could not capture this program: capture it in a Linux jail instead.")
}

func (d *driver) pinArtifactHome() error {
	return fmt.Errorf("yolo could not capture this program: this platform cannot confirm that every program the installer started has stopped. Capture it in a Linux jail instead. A native install is not affected.")
}
