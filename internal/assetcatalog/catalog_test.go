package assetcatalog

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("eval temp dir: %v", err)
	}
	return resolved
}

func TestPublishImmutableSecondGenerationAndRollback(t *testing.T) {
	root := evalTempDir(t)
	store := NewStore(root)
	store.Now = func() time.Time { return time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC) }

	v1, err := store.Publish("android-images", "v1", map[string][]byte{
		"system.img": []byte("v1-image-bytes"),
		"meta/info":  []byte("v1-meta"),
	})
	if err != nil {
		t.Fatalf("publish v1: %v", err)
	}
	if v1.ID != "v1" || !strings.HasSuffix(v1.Dir, filepath.Join("android-images", "generations", "v1")) {
		t.Fatalf("unexpected v1 generation: %+v", v1)
	}
	if err := store.VerifyGeneration("android-images", "v1"); err != nil {
		t.Fatalf("verify v1: %v", err)
	}

	// Re-publishing the same generation ID must fail closed without mutating v1.
	if _, err := store.Publish("android-images", "v1", map[string][]byte{"system.img": []byte("tampered")}); !errors.Is(err, ErrGenerationExists) {
		t.Fatalf("re-publish v1 err = %v, want ErrGenerationExists", err)
	}
	gotV1, err := os.ReadFile(filepath.Join(v1.Dir, "system.img"))
	if err != nil || string(gotV1) != "v1-image-bytes" {
		t.Fatalf("v1 mutated after refused re-publish: got=%q err=%v", gotV1, err)
	}

	// Publish immutable second generation v2 and verify current flips atomically.
	v2, err := store.Publish("android-images", "v2", map[string][]byte{
		"system.img": []byte("v2-image-bytes"),
	})
	if err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	cur, err := store.ResolveCurrent("android-images")
	if err != nil || cur.ID != "v2" || cur.Dir != v2.Dir {
		t.Fatalf("current after v2 publish = %+v, err=%v", cur, err)
	}

	// Roll back to v1; v2 must remain intact on disk for any session still using it.
	rolled, err := store.Rollback("android-images", "")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.ID != "v1" {
		t.Fatalf("rolled back to %q, want v1", rolled.ID)
	}
	curAfterRollback, err := store.ResolveCurrent("android-images")
	if err != nil || curAfterRollback.ID != "v1" {
		t.Fatalf("current after rollback = %+v, err=%v", curAfterRollback, err)
	}
	if err := store.VerifyGeneration("android-images", "v2"); err != nil {
		t.Fatalf("v2 should survive rollback for pinned readers: %v", err)
	}

	// Explicit rollback target to v2 works too.
	rolledForward, err := store.Rollback("android-images", "v2")
	if err != nil || rolledForward.ID != "v2" {
		t.Fatalf("explicit rollback to v2 = %+v, err=%v", rolledForward, err)
	}

	// Path traversal and reserved manifest names are rejected.
	for _, badPath := range []string{"../escape", "/abs/path", "manifest.json", ""} {
		if _, err := store.Publish("android-images", "v3", map[string][]byte{badPath: []byte("x")}); err == nil {
			t.Errorf("expected error for bad asset path %q", badPath)
		}
	}
}

func TestForegroundPinIsolationAndFreshWorkerLookup(t *testing.T) {
	root := evalTempDir(t)
	store := NewStore(filepath.Join(root, "catalogs"))
	pins := NewSessionPins(filepath.Join(root, "pins"))

	if _, err := store.Publish("weights", "gen-1", map[string][]byte{"model.bin": []byte("one")}); err != nil {
		t.Fatalf("publish gen-1: %v", err)
	}

	// Foreground session pins gen-1.
	fgDelivery, err := pins.PinForeground(store, "weights", "fg-session-1", "")
	if err != nil {
		t.Fatalf("pin foreground: %v", err)
	}
	if fgDelivery.GenerationID != "gen-1" || !fgDelivery.Pinned {
		t.Fatalf("unexpected fg delivery: %+v", fgDelivery)
	}

	// Publish gen-2 while foreground session is active.
	if _, err := store.Publish("weights", "gen-2", map[string][]byte{"model.bin": []byte("two")}); err != nil {
		t.Fatalf("publish gen-2: %v", err)
	}

	// Foreground session remains isolated on gen-1.
	fgAgain, err := pins.PinForeground(store, "weights", "fg-session-1", "")
	if err != nil {
		t.Fatalf("re-resolve foreground pin: %v", err)
	}
	if fgAgain.GenerationID != "gen-1" || fgAgain.HostDir != fgDelivery.HostDir {
		t.Fatalf("foreground pin drifted: got %+v, want gen-1 (%s)", fgAgain, fgDelivery.HostDir)
	}

	// Fresh worker/subagent lookup resolves gen-2 without touching fg-session-1's pin.
	workerDelivery, err := LookupWorker(store, "weights", "")
	if err != nil {
		t.Fatalf("lookup worker: %v", err)
	}
	if workerDelivery.GenerationID != "gen-2" || workerDelivery.Pinned {
		t.Fatalf("unexpected worker delivery: %+v", workerDelivery)
	}

	// Re-check foreground pin is still gen-1 after worker lookup.
	fgAfterWorker, err := pins.PinForeground(store, "weights", "fg-session-1", "")
	if err != nil || fgAfterWorker.GenerationID != "gen-1" {
		t.Fatalf("foreground pin changed after worker lookup: %+v, err=%v", fgAfterWorker, err)
	}

	// Both gen-1 (pinned by fg-session-1) and gen-2 (current) are protected from cleanup.
	protected, err := pins.ProtectedGenerations(store, "weights")
	if err != nil {
		t.Fatalf("protected generations: %v", err)
	}
	if !protected["gen-1"] || !protected["gen-2"] {
		t.Fatalf("protected = %v, want gen-1 and gen-2", protected)
	}

	// Read-only mount args target immutable generation directories, never symlinks.
	args, err := MountArgs([]Delivery{fgDelivery})
	if err != nil {
		t.Fatalf("mount args: %v", err)
	}
	wantArgs := []string{"-v", fgDelivery.HostDir + ":" + DefaultContainerRoot + "/weights:ro"}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("mount args = %v, want %v", args, wantArgs)
	}

	// Passing the mutable `current` symlink directly to MountArgs must fail closed.
	symlinkDelivery := fgDelivery
	symlinkDelivery.HostDir = filepath.Join(store.Root, "weights", "current")
	if _, err := MountArgs([]Delivery{symlinkDelivery}); err == nil {
		t.Fatal("expected MountArgs to reject mutable current symlink")
	}

	// Release foreground session pin and roll back; fresh worker sees rolled-back gen-1.
	if err := pins.ReleaseSession("fg-session-1"); err != nil {
		t.Fatalf("release session: %v", err)
	}
	if _, err := store.Rollback("weights", "gen-1"); err != nil {
		t.Fatalf("rollback to gen-1: %v", err)
	}
	workerAfterRollback, err := LookupWorker(store, "weights", "")
	if err != nil || workerAfterRollback.GenerationID != "gen-1" {
		t.Fatalf("worker after rollback = %+v, err=%v", workerAfterRollback, err)
	}
}

func TestWorkspaceRequestHostGrantSeparationAndRemoval(t *testing.T) {
	dir := evalTempDir(t)
	wsFile := filepath.Join(dir, "yolo-jail.toml")
	hostFile := filepath.Join(dir, "user-config.toml")

	wsContent := `# Workspace config
[requests.git]
push = ["main"]

[requests.catalogs.alpha]
pinned_generation = "v1"

[requests.catalogs.beta]
pinned_generation = "v2"
`
	hostContent := `# Host user config
[allow.git]
always = ["fetch", "push"]

[allow.catalogs.alpha]
mode = "on_request"
allowed_generations = ["v1", "v2"]
`
	if err := os.WriteFile(wsFile, []byte(wsContent), 0o600); err != nil {
		t.Fatalf("write wsFile: %v", err)
	}
	if err := os.WriteFile(hostFile, []byte(hostContent), 0o600); err != nil {
		t.Fatalf("write hostFile: %v", err)
	}

	gitOnly := &GitGrants{
		Repos:     []string{"alpha", "*"},
		Always:    []string{"fetch", "push"},
		OnRequest: []string{"push"},
	}

	// Git grants alone never confer catalog authority.
	if err := Authorize("alpha", "v1", nil, []WorkspaceRequest{{Catalog: "alpha"}}, gitOnly); !errors.Is(err, ErrCatalogHostGrantMissing) {
		t.Fatalf("git-only host grant err = %v, want ErrCatalogHostGrantMissing", err)
	}
	// Host grant alone without workspace request is refused.
	if err := Authorize("alpha", "v1", []HostGrant{{Catalog: "alpha", Mode: "on_request"}}, nil, gitOnly); !errors.Is(err, ErrCatalogWorkspaceRequestMissing) {
		t.Fatalf("missing workspace request err = %v, want ErrCatalogWorkspaceRequestMissing", err)
	}
	// Generation outside allowed_generations or mismatched pin is refused.
	if err := Authorize("alpha", "v3",
		[]HostGrant{{Catalog: "alpha", Mode: "on_request", AllowedGenerations: []string{"v1", "v2"}}},
		[]WorkspaceRequest{{Catalog: "alpha"}}, gitOnly); !errors.Is(err, ErrCatalogGenerationNotAllowed) {
		t.Fatalf("disallowed generation err = %v, want ErrCatalogGenerationNotAllowed", err)
	}
	// Explicit host grant + explicit workspace request succeeds.
	if err := Authorize("alpha", "v1",
		[]HostGrant{{Catalog: "alpha", Mode: "on_request", AllowedGenerations: []string{"v1", "v2"}}},
		[]WorkspaceRequest{{Catalog: "alpha", PinnedGeneration: "v1"}}, gitOnly); err != nil {
		t.Fatalf("valid authorize err = %v", err)
	}

	// Remove one named workspace request (`alpha`) without touching siblings (`beta`, `git`) or hostFile.
	changed, err := RemoveWorkspaceRequest(wsFile, "alpha")
	if err != nil || !changed {
		t.Fatalf("RemoveWorkspaceRequest(alpha) changed=%v err=%v", changed, err)
	}

	wsAfter, err := os.ReadFile(wsFile)
	if err != nil {
		t.Fatalf("read wsFile after: %v", err)
	}
	wsText := string(wsAfter)
	if strings.Contains(wsText, "alpha") {
		t.Fatalf("removed request alpha still present:\n%s", wsText)
	}
	lines := strings.Split(wsText, "\n")
	for _, kept := range []string{"[requests.git]", `push = ["main"]`, "[requests.catalogs.beta]", `pinned_generation = "v2"`} {
		if !slices.Contains(lines, kept) {
			t.Fatalf("sibling line %q was lost or altered:\n%s", kept, wsText)
		}
	}

	// Host grant file must be byte-for-byte untouched.
	hostAfter, err := os.ReadFile(hostFile)
	if err != nil || string(hostAfter) != hostContent {
		t.Fatalf("hostFile was modified:\n%s", hostAfter)
	}

	// Removing an already-absent request is a clean no-op.
	changedAgain, err := RemoveWorkspaceRequest(wsFile, "alpha")
	if err != nil || changedAgain {
		t.Fatalf("second RemoveWorkspaceRequest(alpha) changed=%v err=%v, want false/nil", changedAgain, err)
	}
}
