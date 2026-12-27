package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

func setupLivePackTree(t *testing.T, ws, cname string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	tree, _, _, err := o.stagePacks(cname)
	if err != nil {
		t.Fatalf("stagePacks: %v\n%s", err, stderr.String())
	}
	if err := writeLivePackTree(cname, tree); err != nil {
		t.Fatalf("writeLivePackTree: %v", err)
	}
	return tree
}

func fakePodmanExecOnPath(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "execed")
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\n: > '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	return marker
}

func mockRunningPodmanExec(cname string, execRec *[][]string) func([]string, string, []string, time.Duration) ExecResult {
	var mu sync.Mutex
	return func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		mu.Lock()
		*execRec = append(*execRec, argv)
		mu.Unlock()
		joined := strings.Join(argv, " ")
		switch {
		case len(argv) >= 2 && argv[1] == "ps" && strings.Contains(joined, "--format"):
			return ExecResult{Ran: true, RC: 0, Stdout: cname + " running\n"}
		case len(argv) >= 2 && argv[1] == "ps" && strings.Contains(joined, "name=^/"+cname+"$"):
			return ExecResult{Ran: true, RC: 0, Stdout: "abc123\n"}
		case len(argv) >= 2 && argv[1] == "inspect":
			return ExecResult{Ran: true, RC: 0, Stdout: podmanInspectFixture(podmanSetupNetworkEnv + "YOLO_VERSION=9.9.9-test\n" + entrypointContractTagsLine() + "\n")}
		}
		return ExecResult{Ran: true, RC: 0}
	}
}

func readPackTreeNames(t *testing.T, cname string) []string {
	t.Helper()
	ents, err := os.ReadDir(paths.PackTreeRoot(cname))
	if err != nil {
		t.Fatalf("ReadDir(PackTreeRoot): %v", err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func readPerfLog(t *testing.T, ws string) string {
	t.Helper()
	data, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName))
	if err != nil {
		t.Fatalf("ReadFile(HostPerfLogName): %v", err)
	}
	return string(data)
}

func TestWarmAttachFastPathSkipsRefreshAndStaging(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	liveTree := setupLivePackTree(t, ws, cname)
	beforeTrees := readPackTreeNames(t, cname)
	marker := fakePodmanExecOnPath(t)

	var stdout, stderr bytes.Buffer
	var execRec [][]string
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
	o.Timing = true
	o.Exec = mockRunningPodmanExec(cname, &execRec)

	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}

	perfLog := readPerfLog(t, ws)
	if strings.Contains(perfLog, "launch.refresh_configured_packs") {
		t.Errorf("warm attach ran launch.refresh_configured_packs; perf log:\n%s", perfLog)
	}
	if strings.Contains(perfLog, "launch.stage_packs") {
		t.Errorf("warm attach ran launch.stage_packs; perf log:\n%s", perfLog)
	}

	afterTrees := readPackTreeNames(t, cname)
	if len(afterTrees) != len(beforeTrees) {
		t.Errorf("warm attach created/removed pack trees: before=%v after=%v (live=%s)",
			beforeTrees, afterTrees, filepath.Base(liveTree))
	}

	if strings.Contains(stderr.String(), "your configured packs differ") {
		t.Errorf("unexpected drift notice when packs match:\n%s", stderr.String())
	}

	if _, err := os.Stat(marker); err != nil {
		t.Errorf("warm attach did not exec into container (marker %s): %v", marker, err)
	}
}

func TestWarmAttachFastPathPreservesDriftDisclosure(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	_ = setupLivePackTree(t, ws, cname)
	beforeTrees := readPackTreeNames(t, cname)

	// Add an embedded pack to config after the jail booted.
	writeUserPacks(t, home, `["claude", "pi"]`)
	marker := fakePodmanExecOnPath(t)

	var stdout, stderr bytes.Buffer
	var execRec [][]string
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
	o.Timing = true
	o.Exec = mockRunningPodmanExec(cname, &execRec)

	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}

	perfLog := readPerfLog(t, ws)
	if strings.Contains(perfLog, "launch.refresh_configured_packs") {
		t.Errorf("warm attach with drift ran launch.refresh_configured_packs; perf log:\n%s", perfLog)
	}
	if strings.Contains(perfLog, "launch.stage_packs") {
		t.Errorf("warm attach with drift ran launch.stage_packs; perf log:\n%s", perfLog)
	}

	afterTrees := readPackTreeNames(t, cname)
	if len(afterTrees) != len(beforeTrees) {
		t.Errorf("warm attach created/removed pack trees: before=%v after=%v", beforeTrees, afterTrees)
	}

	if !strings.Contains(stderr.String(), "your configured packs differ from the ones this jail booted with") ||
		!strings.Contains(stderr.String(), "added pi") {
		t.Errorf("warm attach did not disclose pack drift:\n%s", stderr.String())
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("warm attach with drift did not exec into container: %v", err)
	}
}

func TestWarmAttachFastPathPreservesPackSkewRefusal(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	_ = setupLivePackTree(t, ws, cname)

	// Add zai after boot and select -p zai, which the booted jail cannot serve.
	writeUserPacks(t, home, `["claude", "zai"]`)

	var stdout, stderr bytes.Buffer
	var execRec [][]string
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
	o.ProfileName = "zai"
	o.Stdin = strings.NewReader("")
	o.Exec = mockRunningPodmanExec(cname, &execRec)

	if rc := Run(*o); rc == 0 {
		t.Fatalf("Run() = 0, want non-zero skew refusal\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "was launched without zai") {
		t.Errorf("skew refusal did not name missing pack zai:\n%s", stderr.String())
	}
	for _, argv := range execRec {
		if len(argv) >= 2 && argv[1] == "exec" {
			t.Errorf("attach ran exec despite pack skew: %v", argv)
		}
	}
}

func TestWarmAttachFastPathFallsBackWhenLiveTreeMissingOrUnreadable(t *testing.T) {
	t.Run("missing live tree", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `["claude"]`)
		ws := t.TempDir()
		cname := yoloruntime.JailName(ws, "podman-self")
		_ = fakePodmanExecOnPath(t)

		var stdout, stderr bytes.Buffer
		var execRec [][]string
		o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
		o.Timing = true
		o.Exec = mockRunningPodmanExec(cname, &execRec)

		if rc := Run(*o); rc != 0 {
			t.Fatalf("Run() = %d, want 0\nstderr:\n%s", rc, stderr.String())
		}
		perfLog := readPerfLog(t, ws)
		if !strings.Contains(perfLog, "launch.stage_packs") {
			t.Errorf("missing live tree did not fall back to launch.stage_packs; perf log:\n%s", perfLog)
		}
	})

	t.Run("unreadable live tree", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `["claude"]`)
		ws := t.TempDir()
		cname := yoloruntime.JailName(ws, "podman-self")
		liveTree := setupLivePackTree(t, ws, cname)
		// Corrupt the recorded pack manifest so loadPackTree fails.
		if err := os.WriteFile(filepath.Join(liveTree, "_official", "claude", "pack.toml"), []byte("not = [valid\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = fakePodmanExecOnPath(t)

		var stdout, stderr bytes.Buffer
		var execRec [][]string
		o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
		o.Timing = true
		o.Stdin = strings.NewReader("")
		o.Exec = mockRunningPodmanExec(cname, &execRec)

		if rc := Run(*o); rc == 0 {
			t.Fatalf("Run() = 0, want non-zero skew refusal for unreadable live tree")
		}
		perfLog := readPerfLog(t, ws)
		if !strings.Contains(perfLog, "launch.stage_packs") {
			t.Errorf("unreadable live tree did not fall back to launch.stage_packs; perf log:\n%s", perfLog)
		}
		if !strings.Contains(stderr.String(), "could not read the pack tree it booted from") {
			t.Errorf("unreadable live tree did not report attachPackSkew:\n%s", stderr.String())
		}
	})

	t.Run("stale live tree when container stopped", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `["claude"]`)
		ws := t.TempDir()
		cname := yoloruntime.JailName(ws, "podman-self")
		_ = setupLivePackTree(t, ws, cname)
		_ = fakePodmanExecOnPath(t)

		var stdout, stderr bytes.Buffer
		var execRec [][]string
		o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
		o.Timing = true
		o.Stdin = strings.NewReader("n\n")
		o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
			execRec = append(execRec, argv)
			if len(argv) >= 2 && argv[1] == "ps" && strings.Contains(strings.Join(argv, " "), "name=^/"+cname+"$") {
				return ExecResult{Ran: true, RC: 0, Stdout: ""}
			}
			// Fail at image/container check on fresh path so we don't try to run a real container.
			if len(argv) >= 2 && argv[1] == "image" {
				return ExecResult{Ran: true, RC: 1}
			}
			return ExecResult{Ran: true, RC: 0}
		}

		_ = Run(*o)
		perfLog := readPerfLog(t, ws)
		if !strings.Contains(perfLog, "launch.stage_packs") {
			t.Errorf("stale live tree with no running container did not fall back to launch.stage_packs; perf log:\n%s", perfLog)
		}
	})
}

// TestWarmAttachFastPathDeclinesForNonJailSetup pins the guard on the non-jail side: a macos-user
// (setup.KindGuest) launch with a pack-trees/.live tree already present must decline the warm-attach
// fast path and still run launch.stage_packs. Removing the setup-kind guard makes the fast path
// take this tree, so the span is missing and this test fails.
func TestWarmAttachFastPathDeclinesForNonJailSetup(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, testSetupForRuntime("macos-user"))

	var seedOut, seedErr bytes.Buffer
	seed := dispatchOptions(t, ws, "macos-user", &seedOut, &seedErr, nil)
	tree, _, _, err := seed.stagePacks(cname)
	if err != nil {
		t.Fatalf("stagePacks: %v\n%s", err, seedErr.String())
	}
	if err := writeLivePackTree(cname, tree); err != nil {
		t.Fatalf("writeLivePackTree: %v", err)
	}
	if liveDir, _ := runningJailPackTree(cname, "macos-user"); liveDir == "" {
		t.Fatalf("precondition: no live pack tree for %s", cname)
	}

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
	recordingOn(o)
	o.MacosUserRun = fakeMacosUserRun(func(macosUserCall) int { return 0 })
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}

	tt := readLaunchTrace(t)
	starts := 0
	for _, m := range tt.lane {
		if m["name"] == "launch.stage_packs" && m["k"] == "start" {
			starts++
		}
	}
	if starts != 1 {
		t.Errorf("macos-user launch with a live tree: launch.stage_packs starts=%d, want 1 (fast path must decline)", starts)
	}
}
