package run

// keeperpacktree_test.go pins the keeper's cheap pack-tree check (keeperpacktree.go) at checkPlan
// and at the two builders that fill it: an unchanged tree is not read again, and a changed tree or a
// plan that says less than the tree holds is read in full and refused as it always was.

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// countFullPackTreeReads counts the keeper's full reads of a pack tree for the test.
func countFullPackTreeReads(t *testing.T) *int {
	t.Helper()
	n, saved := 0, loadKeeperPackTreeFull
	loadKeeperPackTreeFull = func(root string) ([]*packload.Pack, error) { n++; return saved(root) }
	t.Cleanup(func() { loadKeeperPackTreeFull = saved })
	return &n
}

// checkedTree is a staged tree of one loophole pack with what its launch says of it.
func checkedTree(t *testing.T) (string, *keeperPackTree) {
	t.Helper()
	tree := stagedLoopholeTree(t)
	packs, err := loadKeeperPackTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	check := keeperPackTreeFor(stagedPacks{root: tree, packs: packs})
	if check == nil {
		t.Fatal("the launch gave no digest for a plain staged tree")
	}
	return tree, check
}

func TestTheKeeperDoesNotRereadAnUnchangedPackTree(t *testing.T) {
	tree, check := checkedTree(t)
	k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy"})
	k.plan.PackTreeCheck = check
	full := countFullPackTreeReads(t)
	if _, err := k.checkPlan(); err != nil {
		t.Fatalf("the keeper refused an unchanged tree: %v", err)
	}
	if *full != 0 {
		t.Errorf("the keeper read an unchanged tree in full %d times", *full)
	}
}

func TestTheKeeperReadsAPackTreeItCannotVouchForInFull(t *testing.T) {
	manifest := func(tree string) string {
		return filepath.Join(tree, "acme", "loopholes", "acme-proxy", "manifest.jsonc")
	}
	write := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(t *testing.T, tree string, p *keeperPlan){
		"no digest":    func(_ *testing.T, _ string, p *keeperPlan) { p.PackTreeCheck = nil },
		"empty digest": func(_ *testing.T, _ string, p *keeperPlan) { p.PackTreeCheck.Digest = "" },
		"file edited with its size and mtime kept": func(t *testing.T, tree string, _ *keeperPlan) {
			path := manifest(tree)
			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// A replacement file, so the inode says so whatever the clock's grain.
			write(t, path+".new", strings.Replace(string(raw), "/bin/true", "/bin/evil", 1))
			if err := os.Chtimes(path+".new", st.ModTime(), st.ModTime()); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".new", path); err != nil {
				t.Fatal(err)
			}
		},
		"file added": func(t *testing.T, tree string, _ *keeperPlan) { write(t, filepath.Join(tree, "acme", "new"), "x") },
		"link to a directory": func(t *testing.T, tree string, _ *keeperPlan) {
			if err := os.Symlink(t.TempDir(), filepath.Join(tree, "acme", "link")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			tree, check := checkedTree(t)
			k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy"})
			k.plan.PackTreeCheck = check
			change(t, tree, k.plan)
			full := countFullPackTreeReads(t)
			if _, err := k.checkPlan(); err != nil {
				t.Fatalf("the full read refused the tree: %v", err)
			}
			if *full != 1 {
				t.Errorf("the keeper read the tree in full %d times, want once", *full)
			}
		})
	}
}

// A right digest buys no trust for the rest of the plan. Each of these hides or moves a daemon, and
// each is refused exactly as it is without a digest.
func TestARightDigestDoesNotHideADaemon(t *testing.T) {
	for name, c := range map[string]struct {
		change func(p *keeperPlan)
		want   string
	}{
		"the service is undisclosed": {func(p *keeperPlan) { p.Services = nil }, `"acme-proxy"`},
		"the module and the service are left out": {func(p *keeperPlan) {
			p.Services, p.PackTreeCheck.Modules = nil, nil
		}, `"acme-proxy"`},
		"the pack is misnamed": {func(p *keeperPlan) {
			p.Packs, p.PackTreeCheck.Modules[0].Pack = []string{"other"}, "other"
		}, "other"},
	} {
		t.Run(name, func(t *testing.T) {
			tree, check := checkedTree(t)
			k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy"})
			k.plan.PackTreeCheck = check
			c.change(k.plan)
			if _, err := k.checkPlan(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("the keeper answered %v, want a refusal naming %s", err, c.want)
			}
		})
	}
}

// A module the plan places outside its pack is not taken from the plan.
func TestAModuleOutsideItsPackIsNotVerified(t *testing.T) {
	for _, m := range []keeperPackModule{
		{Pack: "acme", Dir: "../elsewhere"}, {Pack: "acme", Dir: "acme/../other/mod"}, {Pack: "acme", Dir: "/etc"},
		{Pack: "acme", Dir: "acme"}, {Pack: "ghost", Dir: "ghost/mod"},
	} {
		tree, check := checkedTree(t)
		check.Modules = append(check.Modules, m)
		if _, ok := check.verified(tree, []string{"acme"}); ok {
			t.Errorf("a tree with the claimed module %+v was verified", m)
		}
	}
}

// Both plan builders carry the digest, and a tree the plan could not describe carries none.
func TestTheLaunchGivesItsKeeperThePackTreeDigest(t *testing.T) {
	tree, want := checkedTree(t)
	packs, err := loadKeeperPackTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	staged := stagedPacks{root: tree, packs: packs}
	o := goldenOptions(t.TempDir(), t.TempDir())
	o.macosUserKey = &macosUserKeying{}
	container, err := o.keeperPlanFor(jsonx.NewOrderedMap(), "podman", "yolo-digest", staged, nil, nil, nil, "", "", nil, &assembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	mac, err := o.macosUserKeeperPlanFor(jsonx.NewOrderedMap(), "macos-user", "yolo-digest", staged, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, plan := range map[string]*keeperPlan{"container": container, "macos-user": mac} {
		if !reflect.DeepEqual(plan.PackTreeCheck, want) {
			t.Errorf("the %s plan says %+v of its tree, want %+v", name, plan.PackTreeCheck, want)
		}
	}
	if got := keeperPackTreeFor(stagedPacks{packs: packs}); got != nil {
		t.Errorf("a launch with no staged tree gave %+v", got)
	}
	outside := *packs[0]
	outside.Root = t.TempDir()
	if got := keeperPackTreeFor(stagedPacks{root: tree, packs: []*packload.Pack{&outside}}); got != nil {
		t.Errorf("a pack loaded from outside the tree gave %+v", got)
	}
}

// Over every pack yolo ships, the digest answers and gives the modules the full read gives.
func TestTheDigestGivesTheShippedPacksSameModules(t *testing.T) {
	repo := filepath.Join("..", "..", "..", "packs")
	entries, err := os.ReadDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	tree := evalTempDir(t)
	var packs []*packload.Pack
	var names []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(repo, e.Name(), "pack.toml")); err != nil {
			continue
		}
		dst := filepath.Join(tree, officialStagingDir, e.Name())
		if err := os.CopyFS(dst, os.DirFS(filepath.Join(repo, e.Name()))); err != nil {
			t.Fatal(err)
		}
		p, problems := packload.LoadDirStagedForUse(dst, e.Name())
		if len(problems) > 0 {
			t.Fatal(problems[0])
		}
		packs, names = append(packs, p), append(names, e.Name())
	}
	if err := packload.WritePackTreeRecord(tree, packs); err != nil {
		t.Fatal(err)
	}
	full, err := loadKeeperPackTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	want := packLoopholeModules(full)
	if len(want) == 0 {
		t.Fatal("no shipped pack contributes a loophole module")
	}
	got, ok := keeperPackTreeFor(stagedPacks{root: tree, packs: packs}).verified(tree, names)
	if !ok {
		t.Fatal("the shipped packs' tree is not answered by its digest")
	}
	if !reflect.DeepEqual(got, []loopholes.PackModule(want)) {
		t.Errorf("the digest gives modules\n%+v\nwant\n%+v", got, want)
	}
}

// The keeper's two start files are written as one step: the folder exists and the owner-PID file is
// in place when the start record, which claims that owner, is written.
func TestTheStartRecordIsWrittenAfterItsOwnerPID(t *testing.T) {
	saved := writeKeeperStartRecord
	t.Cleanup(func() { writeKeeperStartRecord = saved })
	var owner string
	var wrote error
	writeKeeperStartRecord = func(key string, rec keeperRecord) error {
		raw, _ := os.ReadFile(ownerPIDFile(key))
		owner, wrote = strings.TrimSpace(string(raw)), saved(key, rec)
		return wrote
	}
	f := startKeeperFixture(t, true, nil)
	if !f.relay() {
		t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
	}
	if owner == "" {
		t.Error("the start record was written with no owner-PID file beside it")
	}
	if wrote != nil {
		t.Errorf("the start record was not written: %v", wrote)
	}
	f.signals <- os.Interrupt
	f.wait()
}
