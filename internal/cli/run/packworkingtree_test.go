package run

// packworkingtree_test.go pins the LAUNCH's side of the working-tree staging (docs/reference/local-pack-clones.md#what-is-staged):
// stagePackEntry stages a `local` pack from its clone's working tree, and says on stderr,
// as a disclosure, when the clone was to run and origin's held copy runs instead.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func localPackEntry(t *testing.T, dirty bool) (config.PackEntry, string) {
	t.Helper()
	packHome(t)
	origin := t.TempDir()
	if err := os.WriteFile(filepath.Join(origin, "pack.json"), []byte(`{"name":"loc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, origin, "init", "-q", "-b", "main")
	runGit(t, origin, "add", "-A")
	runGit(t, origin, "commit", "-qm", "pack")
	clone := filepath.Join(t.TempDir(), "clone")
	runGit(t, filepath.Dir(clone), "clone", "-q", origin, clone)
	if err := os.WriteFile(filepath.Join(clone, "note.md"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := config.PackEntry{Source: "git+file://" + origin + "?ref=main", Name: "loc", Local: clone, LocalDirty: dirty}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	outs, err := store.Refresh([]packsrc.RefreshPack{entry.RefreshSpec(false)}, packsrc.RefreshOptions{})
	if err != nil || outs[0].Local == nil || outs[0].Local.Copy != packsrc.CopyWorkingTree {
		t.Fatalf("refresh = %+v, %v: want a decision that runs the local clone", outs, err)
	}
	return entry, clone
}

func TestStagePackEntryStagesTheCloneAndWarnsWhenItCannot(t *testing.T) {
	entry, clone := localPackEntry(t, true)
	var stderr bytes.Buffer
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &stderr}
	dest := filepath.Join(t.TempDir(), "loc")
	if _, err := o.stagePackEntry(entry, dest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "note.md")); err != nil || string(b) != "uncommitted" {
		t.Fatalf("the clone's untracked file did not reach the launch's staged tree: %q, %v", b, err)
	}
	if strings.Contains(stderr.String(), "was not staged") {
		t.Errorf("a staged clone warned: %q", stderr.String())
	}

	if err := os.Symlink("/etc/hostname", filepath.Join(clone, "leak")); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	dest = filepath.Join(t.TempDir(), "loc")
	if _, err := o.stagePackEntry(entry, dest); err != nil {
		t.Fatal(err)
	}
	if out := stderr.String(); !strings.Contains(out, "Warning: pack loc: the working tree of "+clone+" was not staged") ||
		!strings.Contains(out, "leak") {
		t.Errorf("stderr = %q, want the fallback warning naming the clone and the link", out)
	}
	if _, err := os.Stat(filepath.Join(dest, "note.md")); err == nil {
		t.Errorf("the clone's file staged although origin's copy runs")
	}
}

func TestStagePackEntryDefaultsToCommittedBranchTip(t *testing.T) {
	entry, _ := localPackEntry(t, false)
	var stderr bytes.Buffer
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &stderr}
	dest := filepath.Join(t.TempDir(), "loc")
	if _, err := o.stagePackEntry(entry, dest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "pack.json")); err != nil || string(b) != `{"name":"loc"}` {
		t.Fatalf("pack.json = %q, %v; want committed pack.json", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "note.md")); err == nil {
		t.Fatalf("uncommitted note.md reached the staged tree when dirty = false")
	}
}

// TestDiffPackSetsWorkingTreeSurvivesSnapshotRemoval pins the attach notice for a `local` pack: declaration-mode
// resolution removes its working-tree snapshot on return, so the attach diff must compare the digest taken
// before that removal. Hashing the removed root reported "could not compare ... no such file" on every attach.
func TestDiffPackSetsWorkingTreeSurvivesSnapshotRemoval(t *testing.T) {
	entry, _ := localPackEntry(t, true)
	res, err := config.ResolvePack(entry, config.ResolvePackSpec{ReadOnlyStore: true})
	if err != nil || res.Pack == nil || res.WorkingTree == nil {
		t.Fatalf("ResolvePack = %+v, %v: want the local clone's working tree", res, err)
	}
	if _, err := os.Stat(res.Pack.Root); !os.IsNotExist(err) {
		t.Fatalf("declaration-mode snapshot %s still exists (%v): the test no longer exercises the removal", res.Pack.Root, err)
	}
	if res.Pack.WorkingTreeDigest == "" {
		t.Fatal("ResolvePack did not record the working-tree digest before the snapshot was removed")
	}

	booted := t.TempDir()
	for name, body := range map[string]string{"pack.json": `{"name":"loc"}`, "note.md": "uncommitted"} {
		if err := os.WriteFile(filepath.Join(booted, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bootedPack := &packload.Pack{Name: "loc", Root: booted}
	key := packDiffKey(res.Pack)
	fresh := stagedPacks{packs: []*packload.Pack{res.Pack}, meta: map[string]packStageMeta{key: {WorkingTree: true, Local: true}}}

	d := diffPackSetsWithMeta(fresh, "", []*packload.Pack{bootedPack})
	if len(d.Unreadable) != 0 || len(d.Changed) != 0 {
		t.Fatalf("unchanged working tree diff = %+v: want no unreadable and no changed packs", d)
	}

	if err := os.WriteFile(filepath.Join(booted, "note.md"), []byte("older"), 0o644); err != nil {
		t.Fatal(err)
	}
	d = diffPackSetsWithMeta(fresh, "", []*packload.Pack{bootedPack})
	if len(d.Unreadable) != 0 || len(d.Changed) != 1 {
		t.Fatalf("edited booted copy diff = %+v: want one changed pack and no unreadable", d)
	}
}
