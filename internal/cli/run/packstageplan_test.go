package run

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// resolvedForMaterialize resolves ws's configured packs the way a container launch does before it
// knows whether it will attach.
func resolvedForMaterialize(t *testing.T, ws string) (*Options, stagedPacks, string) {
	t.Helper()
	var out bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &out, nil)
	o.snapshotDir = filepath.Join(t.TempDir(), "snaps")
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("config:\n%s", out.String())
	}
	o.stagingCfg = cfg
	cname := yoloruntime.JailName(ws, "podman-self")
	resolved, ok := o.resolveRunPacks(cname)
	if !ok {
		t.Fatalf("resolveRunPacks:\n%s", out.String())
	}
	if resolved.root != "" {
		t.Fatalf("resolving staged a tree at %s", resolved.root)
	}
	return o, resolved, cname
}

// settleTree backdates everything under root, so a plan does not read it as edited a moment ago.
func settleTree(t *testing.T, root string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, old, old)
	}); err != nil {
		t.Fatal(err)
	}
}

func materialized(t *testing.T, o *Options, cname string, resolved stagedPacks) stagedPacks {
	t.Helper()
	got, ok := o.materializeRunPacks(cname, resolved)
	if !ok {
		t.Fatalf("materializeRunPacks: %s", o.Stderr)
	}
	t.Cleanup(func() { discardPackTree(cname, got.root) })
	return got
}

// TestMaterializingStagesFromThePlanAlone: the entries are taken away, so a materialization that
// resolved anything again would have nothing to stage. What it stages must be what the full path
// stages: the same packs in the same order, the same recorded digests, the same briefings. Red if
// materializeRunPacks stops handing the plan on.
func TestMaterializingStagesFromThePlanAlone(t *testing.T) {
	_, ws, _, local := attachStagingFixture(t)
	settleTree(t, local)
	o, resolved, cname := resolvedForMaterialize(t, ws)

	full := resolved
	full.plan = nil
	want := materialized(t, o, cname, full)
	wantSkills := packSkillDirsUnder(want.root)

	planned := resolved
	planned.entries = nil
	got := materialized(t, o, cname, planned)

	if len(got.packs) != len(want.packs) || len(got.packs) < 3 {
		t.Fatalf("staged %d packs from the plan, want %d", len(got.packs), len(want.packs))
	}
	for i := range want.packs {
		g, w := *got.packs[i], *want.packs[i]
		if rel(got.root, g.Root) != rel(want.root, w.Root) {
			t.Errorf("pack %s is staged at %s, want %s", w.Name, g.Root, w.Root)
		}
		g.Root, w.Root = "", ""
		if !reflect.DeepEqual(g, w) {
			t.Errorf("pack %s from the plan differs:\n got %+v\nwant %+v", w.Name, g, w)
		}
	}
	if g, w := readPackTreeDigests(got.root), readPackTreeDigests(want.root); len(g) == 0 || !reflect.DeepEqual(g, w) {
		t.Errorf("recorded digests = %+v, want %+v", g, w)
	}
	if !reflect.DeepEqual(got.briefings, want.briefings) {
		t.Errorf("briefings = %+v, want %+v", got.briefings, want.briefings)
	}
	if g := packSkillDirsUnder(got.root); !reflect.DeepEqual(g, wantSkills) {
		t.Errorf("published skills = %v, want %v", g, wantSkills)
	}
	if o.packTree != got.root {
		t.Errorf("the launch owns tree %s, want %s", o.packTree, got.root)
	}
}

// packSkillDirsUnder is the skills sources last published, with root taken off each path.
func packSkillDirsUnder(root string) []string {
	var out []string
	for _, src := range jailcontent.PackSkillDirs() {
		out = append(out, strings.ReplaceAll(fmt.Sprintf("%s %s %v %s", src.Pack, src.Dir, src.Into, src.Tier), root, "<tree>"))
	}
	return out
}

func rel(base, p string) string {
	r, _ := filepath.Rel(base, p)
	return r
}

// TestMaterializingAnEditedLocalPackStagesTheEdit: the plan is stale, so the pack is read again and
// both its files and its declaration are the edited ones. The embedded packs beside it are staged
// once, from the plan.
func TestMaterializingAnEditedLocalPackStagesTheEdit(t *testing.T) {
	_, ws, _, local := attachStagingFixture(t)
	settleTree(t, local)
	o, resolved, cname := resolvedForMaterialize(t, ws)
	if err := os.WriteFile(filepath.Join(local, "tree", "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePack(t, local, `{"name":"treepack","contributes":[{"kind":"files","from":"tree","into":".edited/tree"}]}`)
	got := materialized(t, o, cname, resolved)
	if staged, want := int(o.fastPath.hit+o.fastPath.miss), len(got.packs)-1; staged != want || want < 2 {
		t.Errorf("%d embedded pack stagings, want one for each of the %d unedited packs", staged, want)
	}
	var pack *packload.Pack
	for _, p := range got.packs {
		if p.Local {
			pack = p
		}
	}
	if pack == nil {
		t.Fatal("the local pack was not staged")
	}
	if b, err := os.ReadFile(filepath.Join(pack.Root, "tree", "a.txt")); err != nil || string(b) != "edited" {
		t.Errorf("staged a.txt = %q %v, want the edit", b, err)
	}
	if raw, _ := json.Marshal(pack.Decl); !strings.Contains(string(raw), ".edited/tree") {
		t.Errorf("the staged pack declares %s, want the edited destination", raw)
	}
}

// TestMaterializingAnEditThatDropsANeedDropsThePack: the edit changed the selection, so a pack only
// the old declaration pulled in is neither selected nor left in the tree, which the jail renders whole.
func TestMaterializingAnEditThatDropsANeedDropsThePack(t *testing.T) {
	home := packHome(t)
	local := t.TempDir()
	writePack(t, local, `{"name":"needy","needs":[{"pack":"hello-daemon"}]}`)
	settleTree(t, local)
	writeUserPacks(t, home, `["claude", "file://`+local+`"]`)
	o, resolved, cname := resolvedForMaterialize(t, t.TempDir())
	before := len(resolved.packs)
	writePack(t, local, `{"name":"needy"}`)
	got := materialized(t, o, cname, resolved)
	if len(got.packs) != before-1 {
		t.Errorf("%d packs selected after the edit, want %d", len(got.packs), before-1)
	}
	for name, want := range map[string]bool{"claude": true, "hello-daemon": false} {
		if _, err := os.Stat(filepath.Join(got.root, officialStagingDir, name)); (err == nil) != want {
			t.Errorf("%s in the staged tree = %t, want %t", name, err == nil, want)
		}
	}
}

// TestMaterializingARefusedEditRefusesTheLaunch: an edit that breaks the manifest is refused as it
// would be at any launch, not covered by the plan.
func TestMaterializingARefusedEditRefusesTheLaunch(t *testing.T) {
	_, ws, _, local := attachStagingFixture(t)
	settleTree(t, local)
	o, resolved, cname := resolvedForMaterialize(t, ws)
	writePack(t, local, `{"contributes":[{"kind":"files"}]}`)
	if got, ok := o.materializeRunPacks(cname, resolved); ok {
		discardPackTree(cname, got.root)
		t.Fatal("a pack whose manifest no longer loads was staged")
	}
}

// TestMaterializingPointsAForkAtTheStagedTree: a forked program names its fork pack's directory,
// which must be the copy this launch mounts and not the directory the plan was read from.
func TestMaterializingPointsAForkAtTheStagedTree(t *testing.T) {
	forkLaunchHome(t, forkPinSource)
	o, resolved, cname := resolvedForMaterialize(t, t.TempDir())
	resolved.entries = nil
	got := materialized(t, o, cname, resolved)
	found := false
	for _, p := range got.packs {
		for _, c := range p.Decl.Contributes {
			if c.ForkRoot == "" {
				continue
			}
			found = true
			if !strings.HasPrefix(c.ForkRoot, got.root+string(filepath.Separator)) {
				t.Errorf("the forked program reads %s, outside the staged tree %s", c.ForkRoot, got.root)
			}
		}
	}
	if !found {
		t.Fatal("no fork was applied to the materialized packs")
	}
}

// TestMaterializingReusesASnapshotsDigest: with every link failing, the pack is copied instead of
// linked, and the digest recorded for it is still the snapshot's, not a second hash.
func TestMaterializingReusesASnapshotsDigest(t *testing.T) {
	if _, ok := packload.EmbeddedHash(); !ok {
		t.Skip("no embedded packs registered")
	}
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	o, resolved, cname := resolvedForMaterialize(t, ws)
	materialized(t, o, cname, resolved) // stores the snapshots
	resolved, ok := o.resolveRunPacks(cname)
	if !ok || resolved.plan == nil {
		t.Fatal("no plan")
	}
	for _, r := range resolved.plan.packs {
		if r.digest.ContentDigest == "" {
			t.Fatalf("pack %s's plan carries no snapshot digest", r.entry.Name)
		}
		r.digest.ContentDigest = "recorded-" + r.entry.Name
	}
	// A snapshot this launch cannot use: the files are staged from the source.
	o.snapshotDir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(o.snapshotDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got := materialized(t, o, cname, resolved)
	for key, e := range readPackTreeDigests(got.root) {
		if !strings.HasPrefix(e.ContentDigest, "recorded-") {
			t.Errorf("pack %s was hashed again: %s", key, e.ContentDigest)
		}
	}
}

// TestAPackTreePinReadsTheDigestStagingRecorded: a pack-tree program's pin is its source directory's
// digest on the FIRST launch of that content, and nothing reads the directory to get it. The staged
// copy is changed before the pins are taken, so a pin that hashed it would differ.
func TestAPackTreePinReadsTheDigestStagingRecorded(t *testing.T) {
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	pack := t.TempDir()
	writePack(t, pack, `{"contributes":[{"kind":"program","bin":"x","via":"pack","from":"tools/x","build":"make","run":"x"}]}`)
	source := filepath.Join(pack, "tools", "x")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	digest := func(dir, body string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		settleTree(t, pack)
		d, err := packload.PackTreeDigest(dir)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	userConfig := `[{"source":"file://` + pack + `","name":"fx"}]`
	writeUserPacks(t, home, userConfig)
	store := t.TempDir()
	pin := func(eager bool) string {
		t.Helper()
		o, resolved, cname := resolvedForMaterialize(t, t.TempDir())
		o.CapturesDir = func() string { return store }
		var got stagedPacks
		if eager { // macos-user stages in one step
			var ok bool
			if got, ok = o.stageRunPacks(cname); !ok {
				t.Fatal("stageRunPacks failed")
			}
			t.Cleanup(func() { discardPackTree(cname, got.root) })
		} else {
			got = materialized(t, o, cname, resolved)
		}
		if err := os.WriteFile(filepath.Join(got.packs[0].Root, "tools", "x", "VERSION"), []byte("not read"), 0o644); err != nil {
			t.Fatal(err)
		}
		o.addPackTreePins(got.packs, "podman")
		if len(o.forkPinned) != 1 {
			t.Fatalf("pins = %+v, want one", o.forkPinned)
		}
		return o.forkPinned[0].Commit
	}
	first := digest(source, "1\n")
	for _, eager := range []bool{false, true} {
		if got := pin(eager); got != first {
			t.Errorf("eager=%t: first pin = %s, want the source digest %s", eager, got, first)
		}
	}
	if want, got := digest(source, "2\n"), pin(false); got != want || want == first {
		t.Errorf("edited content's pin = %s, want %s", got, want)
	}
	// The user's checkout sits outside the staged tree, so the record does not speak for it.
	checkout := t.TempDir()
	want := digest(checkout, "dev\n")
	writeUserPacks(t, home, userConfig+`, "programs": {"overrides": {"x": {"path": "`+checkout+`"}}}`)
	if got := pin(false); got != want {
		t.Errorf("checkout pin = %s, want the checkout's own digest %s", got, want)
	}
}

// TestASnapshotRecordsItsSourceDigests: the same for a fetched pack, whose files come from a snapshot:
// both the launch that stores it and the one it serves have the digest without reading the directory.
func TestASnapshotRecordsItsSourceDigests(t *testing.T) {
	src := t.TempDir()
	writePack(t, src, `{"contributes":[{"kind":"program","bin":"x","via":"pack","from":"tools/x","build":"make","run":"x"}]}`)
	dir := filepath.Join(src, "tools", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build.sh"), []byte("make\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := packload.PackTreeDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	o := &Options{snapshotDir: filepath.Join(t.TempDir(), "snaps")}
	t.Cleanup(func() { removeReadOnlyTree(o.snapshotDir) })
	for _, launch := range []string{"stores", "is served"} {
		req := gitStageRequest(t, src, filepath.Join(t.TempDir(), "fp"))
		if _, err := o.snapshotStage(req); err != nil {
			t.Fatal(err)
		}
		e, _ := snapshotDigests.Load(req.Spec.Dest)
		if got := e.(packTreeDigestEntry).SourceDigests["tools/x"]; got != want {
			t.Errorf("the launch that %s has source digest %q, want %s", launch, got, want)
		}
		if got := o.snapshotDigest(req).SourceDigests["tools/x"]; got != want {
			t.Errorf("the launch that %s plans source digest %q, want %s", launch, got, want)
		}
	}
}

// TestADeclinedFastAttachLoadsTheRunningTreeOnce: the fast path reads the running jail's tree, then
// declines over a configured pack it cannot compare; the full path's view must use that load. The
// tree's manifests are made unreadable in between, so a second load fails.
func TestADeclinedFastAttachLoadsTheRunningTreeOnce(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	setupLivePackTree(t, ws, cname)
	liveDir, booted := liveAttachTree(t, cname)

	var out bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &out, nil)
	o.Setup = setup.Setup{Name: "podman-self", Confinement: setup.ConfinementPodman}
	writeUserPacks(t, home, `["claude", "file://`+filepath.Join(home, "no-such-pack")+`"]`)
	if _, _, reason := o.tryFastWarmAttachPacks(cname, "podman"); !strings.Contains(reason, "cannot be compared in place") {
		t.Fatalf("the fast path answered %q, want a decline after the load", reason)
	}
	writeUserPacks(t, home, `["claude"]`)
	o.shared = nil // what the gate resolved before the config changed back
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("config:\n%s", out.String())
	}
	o.stagingCfg = cfg
	fresh, ok := o.stageRunPacks(cname)
	if !ok {
		t.Fatalf("stageRunPacks:\n%s", out.String())
	}
	t.Cleanup(func() { discardPackTree(cname, fresh.root) })

	for _, p := range booted {
		for _, name := range []string{"pack.toml", "pack.json"} {
			if f := filepath.Join(p.Root, name); fileExists(f) {
				if err := os.Remove(f); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(f, []byte("{{ not a manifest"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if _, err := loadPackTree(liveDir); err == nil {
		t.Fatal("the broken tree still loads, so this test proves nothing")
	}
	view, skew := o.runningJailPackView(cname, "podman", cfg, fresh, nil, "true")
	if skew != nil {
		t.Fatalf("the running tree was loaded again: %+v", skew)
	}
	if view.staged.root != liveDir || len(view.staged.packs) != len(booted) || !view.diff.empty() {
		t.Errorf("view = %+v, want the running jail's own packs", view.staged)
	}
	// Another tree is not the one that was read.
	if _, err := o.loadBootedPackTree(fresh.root); err != nil {
		t.Fatal(err)
	}
	o.bootedTree.dir = "elsewhere"
	if _, skew := o.runningJailPackView(cname, "podman", cfg, fresh, nil, "true"); skew == nil {
		t.Error("a tree the fast path did not read was answered from its load")
	}
}
