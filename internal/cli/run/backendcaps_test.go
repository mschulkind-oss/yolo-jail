package run

import "testing"

// TestBackendCapsBackgroundPreparation pins BackgroundChecksOn and BackgroundBuildsOn across
// every runtime and platform. XB-D21 is lifted for macos-user on Darwin (YOLO-JAIL-50): each
// Seatbelt build isolates by BuildID, so macos-user checks and builds Darwin candidates beside a
// running jail, while Apple Container remains check-only on Linux.
func TestBackendCapsBackgroundPreparation(t *testing.T) {
	checkCases := []struct {
		rt, platform string
		want         bool
	}{
		{"podman", "linux/amd64", true},
		{"podman", "linux/arm64", true},
		{"podman", "darwin/arm64", false},
		{"podman", "darwin/amd64", false},
		{"podman", "linux/other", false},
		{"container", "linux/amd64", true},
		{"container", "linux/arm64", true},
		{"container", "darwin/arm64", false},
		{"macos-user", "darwin/arm64", true},
		{"macos-user", "darwin/amd64", true},
		{"macos-user", "linux/amd64", false},
		{"macos-user", "linux/arm64", false},
		{"macos-user", "darwin/other", false},
		{"unknown", "linux/amd64", false},
		{"", "darwin/arm64", false},
	}
	for _, tc := range checkCases {
		if got := BackgroundChecksOn(tc.rt, tc.platform); got != tc.want {
			t.Errorf("BackgroundChecksOn(%q, %q) = %v, want %v", tc.rt, tc.platform, got, tc.want)
		}
	}

	buildCases := []struct {
		rt   string
		want bool
	}{
		{"podman", true},
		{"macos-user", true},
		{"container", false},
		{"unknown", false},
		{"", false},
	}
	for _, tc := range buildCases {
		if got := BackgroundBuildsOn(tc.rt); got != tc.want {
			t.Errorf("BackgroundBuildsOn(%q) = %v, want %v", tc.rt, tc.want, tc.want)
		}
	}
}
