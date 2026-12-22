package paths

import "testing"

// HostOSEnv names the launcher's host OS for the jail and the macOS-user bootstrap (HCH-D5).
func TestHostOSEnvIsTheLauncherFact(t *testing.T) {
	if HostOSEnv != "YOLO_HOST_OS" {
		t.Fatalf("HostOSEnv = %q", HostOSEnv)
	}
}
