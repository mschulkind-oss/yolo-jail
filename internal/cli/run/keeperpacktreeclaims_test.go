package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// A digest that matches says the tree is the one the launch read; it says nothing of what the plan
// claims about that tree's modules or supersessions. Each case below keeps the digest right and
// makes the plan say something the tree's declarations do not, and the keeper must not answer from
// the plan: it reads the tree in full, which decides.

// A module the plan names that its pack does not declare is not verified, and the keeper reads the
// tree in full.
func TestAnUndeclaredModuleIsNotVerifiedByDigest(t *testing.T) {
	tree, check := checkedTree(t)
	ghost := filepath.Join(tree, "acme", "loopholes", "ghost")
	if err := os.MkdirAll(ghost, 0o755); err != nil {
		t.Fatal(err)
	}
	check.Modules = append(check.Modules, keeperPackModule{Pack: "acme", Dir: "acme/loopholes/ghost"})
	// The digest was taken before the module dir existed; recompute so only the plan's claim is wrong.
	digest, _, err := packTreeDigest(tree)
	if err != nil {
		t.Fatal(err)
	}
	check.Digest = digest
	if _, ok := check.verified(tree, []string{"acme"}); ok {
		t.Fatal("a module the pack does not declare was verified by digest")
	}
	k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy"})
	k.plan.PackTreeCheck = check
	full := countFullPackTreeReads(t)
	if _, err := k.checkPlan(); err != nil {
		t.Fatalf("the full read refused a tree the plan only misdescribes: %v", err)
	}
	if *full != 1 {
		t.Errorf("the keeper read the tree in full %d times, want once", *full)
	}
}

// A module the pack declares that the plan leaves out is not verified by digest.
func TestAnOmittedModuleIsNotVerifiedByDigest(t *testing.T) {
	tree, check := checkedTree(t)
	check.Modules = nil
	if _, ok := check.verified(tree, []string{"acme"}); ok {
		t.Fatal("a tree whose declared module the plan omits was verified by digest")
	}
}

// A pack that declares a supersession is never answered by digest: the plan does not carry the
// supersession, and the full read sets it.
func TestASupersessionIsNeverVerifiedByDigest(t *testing.T) {
	tree := stagedLoopholeTree(t)
	pack := filepath.Join(tree, "acme", "pack.json")
	if err := os.WriteFile(pack, []byte(`{"contributes":[{"kind":"loophole","from":"loopholes/acme-proxy"}],`+
		`"supersedes":[{"capability":"egress","because":"the test"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(filepath.Join(tree, "acme"), "acme")
	if len(probs) > 0 {
		t.Fatalf("the superseding pack does not load: %v", probs)
	}
	if err := packload.WritePackTreeRecord(tree, []*packload.Pack{p}); err != nil {
		t.Fatal(err)
	}
	if got := keeperPackTreeFor(stagedPacks{root: tree, packs: []*packload.Pack{p}}); got != nil {
		t.Fatalf("a superseding tree gave the plan a digest: %+v", got)
	}
	digest, _, err := packTreeDigest(tree)
	if err != nil {
		t.Fatal(err)
	}
	forged := &keeperPackTree{Digest: digest, Modules: []keeperPackModule{{Pack: "acme", Dir: "acme/loopholes/acme-proxy"}}}
	if _, ok := forged.verified(tree, []string{"acme"}); ok {
		t.Fatal("a superseding tree was verified by a forged digest")
	}
}
