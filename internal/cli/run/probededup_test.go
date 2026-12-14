package run

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// TestFreshLaunchDeduplicatesRuntimeProbes verifies that a fresh podman launch
// satisfies probe_running_container, recheck_running_container, find_stale_container,
// retire_stale_state, and resolve_mise_store cutover from the two already-executed
// liveYoloContainers queries (reap_orphaned_jails and probe_store_prune) instead of
// issuing duplicate podman ps invocations.
func TestFreshLaunchDeduplicatesRuntimeProbes(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	t.Setenv("PATH", t.TempDir())

	cname := yoloruntime.JailName(ws, "podman-self")

	// Seed legacy pack staging and a matching prepared-HTTP ownership record so
	// retire_stale_state has real work to do without re-probing.
	legacyDir := paths.LegacyPackStagingDir(cname)
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ownerPIDDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	ownerRec := preparedHTTPOwnershipRecord{
		Version:   preparedHTTPOwnershipVersion,
		Container: cname,
		Runtime:   "podman",
	}
	ownerBytes, err := json.Marshal(ownerRec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(preparedHTTPOwnershipPath(cname), ownerBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	recordingOn(o)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool {
		return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint")
	}
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		return image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test"}
	}

	var psFormatCalls, psFilterRunningCalls, psFilterAllCalls int
	inPostLaunch := false
	cachedSpans := map[string]bool{}
	o.Perf = perf.New(o.Now, func(ev perf.Event) {
		if ev.Kind == perf.KindEnd {
			if ev.Name == "launch.assemble_argv" {
				inPostLaunch = true
			}
			for _, a := range ev.Attrs {
				if a.Key == "cached" && a.Value == "true" {
					cachedSpans[ev.Name] = true
				}
			}
		}
	})
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		joined := strings.Join(argv, " ")
		if !inPostLaunch && len(argv) >= 2 && argv[1] == "ps" {
			switch {
			case strings.Contains(joined, "--format"):
				psFormatCalls++
			case strings.Contains(joined, "-a -q") && strings.Contains(joined, "name=^/"+cname+"$"):
				psFilterAllCalls++
			case strings.Contains(joined, "-q") && strings.Contains(joined, "name=^/"+cname+"$"):
				psFilterRunningCalls++
			}
		}
		return ExecResult{Ran: true, RC: 0}
	}

	_ = Run(*o)

	// One ps -a --format for reap_orphaned_jails (Window 1) and one for probe_store_prune (Window 2).
	if psFormatCalls != 2 {
		t.Errorf("podman ps -a --format calls = %d, want 2 (reap + store_prune)", psFormatCalls)
	}
	if psFilterRunningCalls != 0 {
		t.Errorf("podman ps -q calls = %d, want 0 (reused reap snapshot + continuous launch lock)", psFilterRunningCalls)
	}
	if psFilterAllCalls != 0 {
		t.Errorf("podman ps -a -q calls = %d, want 0 (reused reap snapshot + known-gone retire)", psFilterAllCalls)
	}
	if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
		t.Errorf("legacy pack staging %s still exists after known-gone retire", legacyDir)
	}
	for _, want := range []string{
		"launch.probe_running_container",
		"launch.recheck_running_container",
		"launch.find_stale_container",
	} {
		if !cachedSpans[want] {
			t.Errorf("span %s missing cached=true end attr", want)
		}
	}
}

// TestFreshLaunchTriStateRefusalPreservedWhenReapProbeFails verifies that if
// reap_orphaned_jails cannot enumerate containers, probe_running_container still
// runs its own probe and refuses the launch on unknown state.
func TestFreshLaunchTriStateRefusalPreservedWhenReapProbeFails(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	if realWS, err := filepath.EvalSymlinks(ws); err == nil {
		ws = realWS
	}
	t.Setenv("PATH", t.TempDir())
	cname := yoloruntime.JailName(ws, "podman-self")

	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	var psFilterRunningCalls int
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		joined := strings.Join(argv, " ")
		if len(argv) >= 2 && argv[1] == "ps" && strings.Contains(joined, "name=^/"+cname+"$") && !slices.Contains(argv, "-a") {
			psFilterRunningCalls++
		}
		return ExecResult{Ran: true, RC: 125, Stderr: "cannot connect"}
	}

	rc := Run(*o)
	if rc != 1 {
		t.Fatalf("Run rc = %d, want 1 refusal", rc)
	}
	if psFilterRunningCalls != 1 {
		t.Errorf("podman ps -q fallback calls = %d, want 1 when reap probe failed", psFilterRunningCalls)
	}
	if !strings.Contains(errOut.String(), "Refusing to launch: could not ask podman") {
		t.Errorf("missing tri-state refusal in stderr:\n%s", errOut.String())
	}
}

// TestAttachDeduplicatesRuntimeProbesAndInspectsOnce verifies that on an attach
// to a running podman jail:
//   - reap_orphaned_jails's ps -a --format satisfies probe_running_container (0 ps -q calls)
//   - one podman inspect serves both inspectContainerEnv and warnAttachMiseStoreMismatch
//   - attach-never-restages (OQ-PK2) and mise_store mismatch warning are preserved.
func TestAttachDeduplicatesRuntimeProbesAndInspectsOnce(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	cname := yoloruntime.JailName(ws, "podman-self")

	otherMise := t.TempDir()
	mountsJSON, err := json.Marshal([]podmanMountEntry{{
		Destination: "/mise",
		Source:      otherMise,
		Type:        "bind",
	}})
	if err != nil {
		t.Fatal(err)
	}
	inspectOut := "YOLO_VERSION=9.9.9-test\n" +
		setup.EnvVar + "=podman-self\n" +
		paths.HostLoopbackEnvVar + "=" + paths.HostLoopbackRequested + "\n" +
		entrypointContractTagsLine() + "\n" +
		attachInspectMountsMarker + string(mountsJSON) + "\n"

	var psFormatCalls, psFilterCalls, inspectCalls int
	res := attachThroughRun(t, ws, func(o *Options) {
		o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
			joined := strings.Join(argv, " ")
			switch {
			case len(argv) >= 2 && argv[1] == "ps" && strings.Contains(joined, "--format"):
				psFormatCalls++
				return ExecResult{Ran: true, RC: 0, Stdout: cname + " running\n"}
			case len(argv) >= 2 && argv[1] == "ps" && strings.Contains(joined, "name=^/"+cname+"$"):
				psFilterCalls++
				return ExecResult{Ran: true, RC: 0, Stdout: "abc123\n"}
			case len(argv) >= 2 && argv[1] == "ps":
				return ExecResult{Ran: true, RC: 0}
			case len(argv) >= 2 && argv[1] == "inspect":
				inspectCalls++
				return ExecResult{Ran: true, RC: 0, Stdout: inspectOut}
			}
			return ExecResult{Ran: true, RC: 0}
		}
	})

	if psFormatCalls != 1 {
		t.Errorf("podman ps -a --format calls = %d, want 1", psFormatCalls)
	}
	if psFilterCalls != 0 {
		t.Errorf("podman ps -q calls = %d, want 0 (reused reap snapshot)", psFilterCalls)
	}
	if inspectCalls != 1 {
		t.Errorf("podman inspect calls = %d, want 1 (shared env + mounts)", inspectCalls)
	}
	if !strings.Contains(res.stderr, "mounts /mise from "+otherMise) {
		t.Errorf("missing attach mise_store mismatch warning in stderr:\n%s", res.stderr)
	}
	// OQ-PK2: attach never re-stages; only the running jail's pack tree (and its digests sidecar) is present.
	wantBase := filepath.Base(tree)
	for _, entry := range res.treesAtExec {
		if entry != wantBase && entry != wantBase+".digests.json" {
			t.Errorf("unexpected tree at exec %q (trees=%v, want only %s)", entry, res.treesAtExec, wantBase)
		}
	}
}
