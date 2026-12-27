package check

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// tmpfsHintCase is one sectionEphemeralTmpfsHint run with its probes injected: the filesystem
// type under every path, host RAM, the host OS, the backend, and the configured mode.
type tmpfsHintCase struct {
	name    string
	mode    any
	fsType  string
	ram     uint64
	hostOS  string
	macOS   bool
	runtime string
	inJail  bool
}

const gib = uint64(1) << 30

func runTmpfsHint(t *testing.T, c tmpfsHintCase) string {
	t.Helper()
	var out bytes.Buffer
	env := map[string]string{}
	if c.inJail {
		env["YOLO_VERSION"] = "9.9.9-test"
	}
	o := &Options{Stdout: &out, IsTTYStdout: func() bool { return false }}
	fillDefaults(o)
	o.Getenv = func(k string) string { return env[k] }
	answeringPodman(o, `{"host":{},"store":{"graphDriverName":"overlay","graphRoot":"/var/lib/containers/storage"}}`)
	o.IsMacOS = c.macOS
	o.tmpfsHostOS = c.hostOS
	o.tmpfsHostRAM = func() uint64 { return c.ram }
	o.tmpfsFSType = func(string) string { return c.fsType }
	merged := jsonx.NewOrderedMap()
	if c.mode != nil {
		merged.Set("ephemeral_storage", c.mode)
	}
	r := newReporter(&out, false)
	o.sectionEphemeralTmpfsHint(r, merged, c.runtime)
	return out.String()
}

// TestEphemeralTmpfsHintEmitsOnHighRAMBtrfsVolume: the hint names the command when mode is
// "volume", storage is btrfs, host RAM is at least 64 GiB, on Linux Podman.
func TestEphemeralTmpfsHintEmitsOnHighRAMBtrfsVolume(t *testing.T) {
	got := runTmpfsHint(t, tmpfsHintCase{name: "emit", mode: "volume", fsType: "btrfs", ram: 64 * gib,
		hostOS: "linux", runtime: "podman"})
	if !strings.Contains(got, "yolo config set ephemeral_storage tmpfs --user") {
		t.Fatalf("hint missing the command:\n%s", got)
	}
	if !strings.Contains(got, "Temporary storage (ephemeral_storage)") {
		t.Fatalf("hint missing its section:\n%s", got)
	}
}

// TestEphemeralTmpfsHintIsSuppressed: each case that must emit nothing, one per condition.
func TestEphemeralTmpfsHintIsSuppressed(t *testing.T) {
	cases := []tmpfsHintCase{
		{name: "tmpfs mode already set", mode: "tmpfs", fsType: "btrfs", ram: 128 * gib, hostOS: "linux", runtime: "podman"},
		{name: "auto mode resolves to tmpfs on high RAM", mode: "auto", fsType: "btrfs", ram: 128 * gib, hostOS: "linux", runtime: "podman"},
		{name: "unset mode resolves to tmpfs on high RAM", mode: nil, fsType: "btrfs", ram: 128 * gib, hostOS: "linux", runtime: "podman"},
		{name: "not btrfs", mode: "volume", fsType: "ext4", ram: 128 * gib, hostOS: "linux", runtime: "podman"},
		{name: "RAM just below 64 GiB", mode: "volume", fsType: "btrfs", ram: 64*gib - 1, hostOS: "linux", runtime: "podman"},
		{name: "RAM unknown", mode: "volume", fsType: "btrfs", ram: 0, hostOS: "linux", runtime: "podman"},
		{name: "macOS host", mode: "volume", fsType: "btrfs", ram: 128 * gib, hostOS: "darwin", macOS: true, runtime: "podman"},
		{name: "non-linux host", mode: "volume", fsType: "btrfs", ram: 128 * gib, hostOS: "darwin", runtime: "podman"},
		{name: "apple container backend", mode: "volume", fsType: "btrfs", ram: 128 * gib, hostOS: "linux", runtime: "container"},
		{name: "inside a jail", mode: "volume", fsType: "btrfs", ram: 128 * gib, hostOS: "linux", runtime: "podman", inJail: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := runTmpfsHint(t, c); got != "" {
				t.Fatalf("expected no hint, got:\n%s", got)
			}
		})
	}
}
