package check

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
)

// TestMacOSPlatformAsksForNoHostImageTool: an Apple Container Mac with neither
// skopeo nor podman on PATH is a complete setup, so the macOS Platform section
// must neither warn about it nor go looking for either tool.
//
// The section used to warn "No OCI conversion tool for Apple Container" and
// recommend `brew install skopeo`. That stopped being true at C9: delivery runs
// the flake-built copier by store path (image.ImageCopierBinary) and yolo tars
// the OCI layout itself, so a skopeo on PATH is never run. The warning was the
// one [WARN] every healthy fresh Mac showed, and the user guide had to tell
// people to ignore it.
//
// It drives the whole section rather than a helper, and records every PATH
// lookup, so re-adding the check anywhere in it fails here.
func TestMacOSPlatformAsksForNoHostImageTool(t *testing.T) {
	var out bytes.Buffer
	var looked []string
	o := &Options{IsMacOS: true, Stdout: &out, IsTTYStdout: func() bool { return false }}
	fillDefaults(o)
	o.Machine = "arm64"
	o.LookPath = func(name string) (string, bool) {
		looked = append(looked, name)
		return "/usr/local/bin/" + name, name == "container"
	}
	o.PathExists = func(p string) bool { return p == "/nix" }
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		switch strings.Join(argv, " ") {
		case "container system status":
			return ExecResult{Ran: true, RC: 0, Stdout: "apiserver is running\n"}
		case "sw_vers -productVersion":
			return ExecResult{Ran: true, RC: 0, Stdout: "26.0\n"}
		case "mount":
			return ExecResult{Ran: true, RC: 0, Stdout: "/dev/disk3s7 on /nix (apfs, local, journaled)\n"}
		}
		return ExecResult{Ran: false}
	}
	r := newReporter(&out, false)
	o.sectionMacOSPlatform(r, nil)

	got := out.String()
	if !strings.Contains(got, "Apple Container system: running") {
		t.Fatalf("the section did not reach the Apple Container branch, so this test "+
			"proves nothing:\n%s", got)
	}
	if r.warned != 0 || r.failed != 0 {
		t.Errorf("a healthy Apple Container Mac must report no WARN/FAIL; got %d/%d:\n%s",
			r.warned, r.failed, got)
	}
	if strings.Contains(strings.ToLower(got), "skopeo") || strings.Contains(got, "OCI conversion") {
		t.Errorf("the section still talks about a host image tool yolo never runs:\n%s", got)
	}
	for _, name := range looked {
		if name == "skopeo" {
			t.Errorf("the section looked up skopeo on PATH; image delivery never runs a " +
				"PATH skopeo (image.ImageCopierBinary), so its presence decides nothing")
		}
	}
}

// TestPodmanWorkloadsRowGradesEveryProbeOutcome pins PMW-D5's `yolo check` block: a positively
// absent machine warns, an unprovable inspect fails, stopped warns, running is clean, and a host
// mount fails naming the offending mount and the one recovery command.
func TestPodmanWorkloadsRowGradesEveryProbeOutcome(t *testing.T) {
	const recovery = "podman machine rm -f yolo-workloads"
	cases := []struct {
		name     string
		st       macosuser.PodmanWorkloadsState
		wantWarn int
		wantFail int
		want     []string
	}{
		{name: "positively missing", st: macosuser.PodmanWorkloadsState{Missing: true},
			wantWarn: 1, want: []string{"yolo-workloads: missing"}},
		{name: "inspect error", st: macosuser.PodmanWorkloadsState{Err: errors.New("exit status 125")},
			wantFail: 1, want: []string{"could not be inspected: exit status 125"}},
		{name: "stopped", st: macosuser.PodmanWorkloadsState{State: "stopped", MountErr: nil,
			CPUs: 4, MemoryMiB: 4096, DiskGiB: 60, Socket: "/var/folders/x/podman.sock"},
			wantWarn: 1, want: []string{"yolo-workloads: stopped", "zero host mounts proven",
				"4 CPUs, 4096 MiB memory, 60 GiB disk", "/var/folders/x/podman.sock"}},
		{name: "running clean", st: macosuser.PodmanWorkloadsState{State: "running", CPUs: 4,
			MemoryMiB: 4096, DiskGiB: 60, Socket: "/s.sock"},
			want: []string{"yolo-workloads: running", "zero host mounts proven"}},
		{name: "host mount", st: macosuser.PodmanWorkloadsState{State: "running",
			MountErr: errors.New("inspect Mounts has a host mount /Users/me; yolo-workloads must have zero mounts. Recovery: " + recovery)},
			wantFail: 1, want: []string{"zero-mount proof FAILED", "/Users/me", recovery}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r := newReporter(&out, false)
			renderPodmanWorkloads(r, tc.st)
			got := out.String()
			if r.warned != tc.wantWarn || r.failed != tc.wantFail {
				t.Errorf("warn/fail = %d/%d, want %d/%d:\n%s", r.warned, r.failed, tc.wantWarn, tc.wantFail, got)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("output lacks %q:\n%s", w, got)
				}
			}
		})
	}
}

// TestMacOSPlatformRendersPodmanWorkloadsWhenPodmanIsOnPath pins the call site: the section asks
// the injected probe once podman is on PATH, so deleting the call fails here.
func TestMacOSPlatformRendersPodmanWorkloadsWhenPodmanIsOnPath(t *testing.T) {
	var out bytes.Buffer
	asked := false
	o := &Options{IsMacOS: true, Stdout: &out, IsTTYStdout: func() bool { return false }}
	fillDefaults(o)
	o.Machine = "arm64"
	o.LookPath = func(name string) (string, bool) { return "/opt/homebrew/bin/" + name, name == "podman" }
	o.PathExists = func(string) bool { return false }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: false} }
	o.PodmanWorkloads = func() macosuser.PodmanWorkloadsState {
		asked = true
		return macosuser.PodmanWorkloadsState{State: "running", CPUs: 4, MemoryMiB: 4096, DiskGiB: 60}
	}
	o.sectionMacOSPlatform(newReporter(&out, false), nil)
	if !asked || !strings.Contains(out.String(), "yolo-workloads: running") {
		t.Fatalf("the section did not render the yolo-workloads probe (asked=%v):\n%s", asked, out.String())
	}
}

// TestPodmanWorkloadsNeverClaimsZeroMountsOnUnrecognizedState pins the false-success path: an
// unrecognized machine state returns before the zero-mount proof runs, so no proof may be printed.
func TestPodmanWorkloadsNeverClaimsZeroMountsOnUnrecognizedState(t *testing.T) {
	var out bytes.Buffer
	r := newReporter(&out, false)
	renderPodmanWorkloads(r, macosuser.PodmanWorkloadsState{State: "wedged",
		Err: errors.New("yolo-workloads reports unrecognized state \"wedged\"")})
	got := out.String()
	if strings.Contains(got, "zero host mounts proven") {
		t.Fatalf("an unproven machine must not claim zero host mounts:\n%s", got)
	}
	if !strings.Contains(got, "zero-mount proof unavailable") || r.failed != 3 {
		t.Errorf("want the proof reported unavailable as a failure, fail count 3; got fail=%d:\n%s", r.failed, got)
	}
}

func TestPodmanWorkloadsStoppedDoesNotFailOnMissingSocket(t *testing.T) {
	var out bytes.Buffer
	r := newReporter(&out, false)
	renderPodmanWorkloads(r, macosuser.PodmanWorkloadsState{
		State: "stopped",
		Err:   errors.New("podman socket /var/folders/x/T/podman/yolo-workloads-api.sock does not resolve: no such file or directory"),
	})
	got := out.String()
	if r.failed != 0 {
		t.Fatalf("stopped machine must not fail on missing socket (fail=%d):\n%s", r.failed, got)
	}
	if strings.Contains(got, "socket unusable") {
		t.Fatalf("stopped machine must not report socket unusable:\n%s", got)
	}
	if !strings.Contains(got, "yolo-workloads: stopped") || !strings.Contains(got, "zero host mounts proven") {
		t.Fatalf("expected stopped warning and zero-mount proof:\n%s", got)
	}
}

func TestPodmanWorkloadsRowReportsConflictingMachine(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			n := 2
			st := macosuser.PodmanWorkloadsState{Missing: missing, State: "stopped", Conflict: &macosuser.PodmanWorkloadsConflict{Name: "podman-machine-default", State: "running", RunningContainers: &n}}
			var out bytes.Buffer
			renderPodmanWorkloads(newReporter(&out, false), st)
			got := out.String()
			for _, want := range []string{"podman-machine-default is currently running (2 running containers)", "\n", "podman machine stop podman-machine-default\n", "Then retry the launch"} {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q: %s", want, got)
				}
			}
			if !missing && strings.Contains(got, "yolo-workloads: missing") {
				t.Fatal(got)
			}
		})
	}
}

// TestAppleContainerStatusFailureFallsBackToImageLs pins the Apple Container 1.8.0 Aqua
// fallback: `container system status` fails in a gui-domain session while the apiserver answers
// `container image ls`, so the section reports the system running. Both failing is still a
// warning, never a healthy system.
func TestAppleContainerStatusFailureFallsBackToImageLs(t *testing.T) {
	for _, tc := range []struct {
		name        string
		lsRC        int
		wantRunning bool
	}{
		{"image ls answers", 0, true},
		{"image ls fails too", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			o := &Options{IsMacOS: true, Stdout: &out, IsTTYStdout: func() bool { return false }}
			fillDefaults(o)
			o.Machine = "arm64"
			o.LookPath = func(name string) (string, bool) {
				return "/usr/local/bin/" + name, name == "container"
			}
			o.PathExists = func(p string) bool { return p == "/nix" }
			o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				switch strings.Join(argv, " ") {
				case "container system status":
					return ExecResult{Ran: true, RC: 1, Stderr: "apiserver is not running and not registered with launchd"}
				case "container image ls":
					return ExecResult{Ran: true, RC: tc.lsRC}
				case "sw_vers -productVersion":
					return ExecResult{Ran: true, RC: 0, Stdout: "26.0\n"}
				case "mount":
					return ExecResult{Ran: true, RC: 0, Stdout: "/dev/disk3s7 on /nix (apfs, local, journaled)\n"}
				}
				return ExecResult{Ran: false}
			}
			r := newReporter(&out, false)
			o.sectionMacOSPlatform(r, nil)
			got := out.String()
			if running := strings.Contains(got, "Apple Container system: running"); running != tc.wantRunning {
				t.Fatalf("running reported = %v, want %v:\n%s", running, tc.wantRunning, got)
			}
			if !tc.wantRunning && !strings.Contains(got, "[WARN] Apple Container") {
				t.Errorf("both probes failed but the section named no Apple Container problem:\n%s", got)
			}
		})
	}
}

// TestAppleContainerConnectableFallsBackToImageLs pins the same fallback where check decides
// whether the runtime is connectable, and that both failing is not connectable.
func TestAppleContainerConnectableFallsBackToImageLs(t *testing.T) {
	for _, tc := range []struct {
		name string
		lsRC int
		want bool
	}{
		{"image ls answers", 0, true},
		{"image ls fails too", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := &Options{}
			fillDefaults(o)
			o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				switch strings.Join(argv, " ") {
				case "container system status":
					return ExecResult{Ran: true, RC: 1, Stderr: "apiserver is not running and not registered with launchd"}
				case "container image ls":
					return ExecResult{Ran: true, RC: tc.lsRC}
				}
				return ExecResult{Ran: false}
			}
			if got := o.runtimeIsConnectable("container"); got != tc.want {
				t.Errorf("runtimeIsConnectable(container) = %v, want %v", got, tc.want)
			}
		})
	}
}
