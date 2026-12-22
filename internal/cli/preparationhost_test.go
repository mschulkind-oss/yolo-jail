package cli

import (
	"bytes"
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreparationHostRejectsDiagnosticReadyWithoutGood(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true,"agent_updates":{"agentpack":true}`)
	stubSpawn(t)
	selected := preparationSubscription{Key: fx.tree(t).Key(), Runtime: captureRuntime(), Platform: capture.Platform()}
	snapshot := preparationSnapshot{Key: selected.Key, Runtime: selected.Runtime, Platform: selected.Platform,
		InputIdentity: "stale-input", Generation: 19, Phase: "ready", ServingEntry: "not-an-admitted-entry"}
	if err := withPreparationState(func(state *preparationState) error {
		state.Subscriptions = append(state.Subscriptions, preparationRecord{Key: snapshot.Key, Runtime: snapshot.Runtime, Platform: snapshot.Platform, InputIdentity: snapshot.InputIdentity, Generation: snapshot.Generation, Phase: snapshot.Phase, ServingEntry: snapshot.ServingEntry})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stubBins(t, "tool")
	got := captureHostExec(t)
	var out bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &out, nil); rc != 0 || !got.execed {
		t.Fatalf("cold rc=%d: %s", rc, out.String())
	}
	if len(fx.builds) != 1 {
		t.Fatal("diagnostic snapshot bypassed cold readiness")
	}
}

func TestPreparationHostRejectsStaleRecipe(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn)
	advanceHostTrees(io.Discard, false, "tool", nil)
	manifest := filepath.Join(fx.treeDir, "pack.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, manifest, strings.Replace(string(data), `"build":"true"`, `"build":"echo changed"`, 1))
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true,"agent_updates":{"agentpack":true}`)
	stubSpawn(t)
	stubBins(t, "tool")
	captureHostExec(t)
	var out bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &out, nil); rc != 0 {
		t.Fatalf("edited readiness rc=%d: %s", rc, out.String())
	}
	if len(fx.builds) != 2 {
		t.Fatalf("stale recipe bypassed readiness: %d builds", len(fx.builds))
	}
}

func TestPreparationHostUnownedLaunchRegistersNothing(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true,"agent_updates":{"agentpack":true}`)
	stubSpawn(t)
	stubBins(t, "other")
	got := captureHostExec(t)
	var out bytes.Buffer
	if rc := hostExec(nil, []string{"other"}, io.Discard, &out, nil); rc != 0 || !got.execed {
		t.Fatalf("unowned rc=%d: %s", rc, out.String())
	}
	values, err := readPreparationSubscriptions(filepath.Join(paths.BackgroundAdvanceDir(), "scheduler"))
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 0 || len(fx.builds) != 0 {
		t.Fatal("unowned launch registered or built another owner's key")
	}
}

func TestPreparationHostStatusIsDiagnosticAndPlatformQualified(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	newPatchedFixture(t, "")
	selected := preparationSubscription{Key: "forkpack/tool", Runtime: captureRuntime(), Platform: capture.Platform()}
	root := preparationRoot()
	snapshot := preparationSnapshot{Key: selected.Key, Runtime: selected.Runtime, Platform: selected.Platform,
		InputIdentity: "old-input", Generation: 3, Phase: "inactive", Reason: "owner removed; select it before restarting"}
	path := preparationStatePath()
	registered, err := registerPreparationSubscriptions(root, []preparationSubscription{{Key: snapshot.Key, Runtime: snapshot.Runtime, Platform: snapshot.Platform, InputIdentity: snapshot.InputIdentity}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Generation = registered[0].Generation
	if err := publishPreparationSnapshot(root, snapshot); err != nil {
		t.Fatal(err)
	}
	other := snapshot
	other.Platform = strings.Replace(selected.Platform, "linux", "darwin", 1)
	if other.Platform == selected.Platform {
		other.Platform = strings.Replace(selected.Platform, "darwin", "linux", 1)
	}
	other.Phase = "ready"
	other.Reason = "container-only-evidence"
	registered, err = registerPreparationSubscriptions(root, []preparationSubscription{{Key: other.Key, Runtime: other.Runtime, Platform: other.Platform, InputIdentity: other.InputIdentity}})
	if err != nil {
		t.Fatal(err)
	}
	other.Generation = registered[0].Generation
	if err := publishPreparationSnapshot(root, other); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	var out, errw bytes.Buffer
	if rc := packMain([]string{"status", selected.Key}, &out, &errw, false); rc != 0 {
		t.Fatalf("status rc=%d: %s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "build ") || !strings.Contains(out.String(), snapshot.Reason) || strings.Contains(out.String(), other.Reason) {
		t.Fatalf("unqualified or missing diagnostics: %s", out.String())
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("status mutated scheduler evidence")
	}
}

func TestPreparationHostRetainsThreeUnknownVersions(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn)
	if !advanceHostTrees(io.Discard, false, "tool", nil) {
		t.Fatal("initial preparation failed")
	}
	fx.renderTrees(t, true)
	current, err := os.Readlink(fx.link())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(current)
	first, second, third := filepath.Join(dir, "first"), filepath.Join(dir, "second"), filepath.Join(dir, "third")
	for _, path := range []string{first, second, third} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Real host rendering may swap its selected link, but has no liveness proof for these versions.
	fx.renderTrees(t, true)
	for _, path := range []string{first, second, third} {
		if !isDir(path) {
			t.Fatalf("unproven version retired: %s", path)
		}
	}
}
