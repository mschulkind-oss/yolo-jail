package runtime

import (
	"strings"
	"testing"
)

func TestOOMKillerWarning(t *testing.T) {
	// Fires: macOS + podman + 137 + under-floor machine.
	msg, ok := OOMKillerWarning(137, "podman", true, "podman-machine-default", 2048, true)
	if !ok {
		t.Fatal("should fire")
	}
	for _, want := range []string{"'podman-machine-default'", "ran out of memory", "2048 MB", "4096 MB",
		PodmanMachineResizeHint()} {
		if !strings.Contains(msg, want) {
			t.Errorf("msg lacks %q: %q", want, msg)
		}
	}
	for _, bad := range []string{"OOM-killer", "floor"} {
		if strings.Contains(msg, bad) {
			t.Errorf("msg uses the term %q: %q", bad, msg)
		}
	}
	// Doesn't fire: not macOS.
	if _, ok := OOMKillerWarning(137, "podman", false, "m", 2048, true); ok {
		t.Error("non-macOS should not fire")
	}
	// Not exit 137.
	if _, ok := OOMKillerWarning(1, "podman", true, "m", 2048, true); ok {
		t.Error("non-137 should not fire")
	}
	// Not podman.
	if _, ok := OOMKillerWarning(137, "container", true, "m", 2048, true); ok {
		t.Error("non-podman should not fire")
	}
	// Machine unavailable.
	if _, ok := OOMKillerWarning(137, "podman", true, "", -1, false); ok {
		t.Error("unavailable machine should not fire")
	}
	// At/above floor.
	if _, ok := OOMKillerWarning(137, "podman", true, "m", 4096, true); ok {
		t.Error("at-floor should not fire")
	}
}
