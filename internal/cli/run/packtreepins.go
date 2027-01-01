package run

// packtreepins.go is the launch's half of a PACK-TREE PROGRAM (docs/design/pack-buildable-programs.md,
// a `program` delivered `via: "pack"`): each one this launch's packs carry, keyed on the tree
// digest of its source directory in the launch's OWN staged pack tree, which nothing edits after
// staging (§6.1). The digest stands where a fork's pinned commit stands (packload.ForkPin.Commit),
// so the fork route's trigger, build slot and delivery (forkbuild.go) carry the program unchanged:
// a store entry for this digest is a hit and prints nothing, and anything else is built once.
//
// The program's declared PREBUILT artifact for the jail's platform is used where the pack ships no
// source directory, or where the user opted that program into it (`programs.overrides.<bin>:
// {"prebuilt": true}`, BG-D18) — never substituted for a present source on yolo's own (OQ-BG2, §7,
// packload.PackTreeResolve): its sha256 is the pin, the build slot fetches and verifies it, and the
// launch discloses it with that sha256 on every fresh launch and attach (prebuiltline.go).
//
// The user's DEV OVERRIDE (`programs.overrides.<bin>: {"path": …}`, programoverrides.go) replaces the
// staged `from` with their checkout, digested where it sits on disk at this launch: built when it
// changed, reused when it did not, and named on every fresh launch and attach (OQ-BG3, BG-D19).

import (
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// packTreePins are this launch's pack-tree programs with the digest each is built at, the prebuilt
// artifact each takes in its place, or why it has neither. Like noteForkPins, nothing is decided
// inside a capture or build jail (CapturesDir ""), whose own launch never builds.
//
// A staged source directory is not read here: staging recorded its digest beside the tree
// (packTreeSourceDigests). A checkout is read whole on every fresh launch.
func (o *Options) packTreePins(packs []*packload.Pack, rt string) []packload.ForkPin {
	if o.CapturesDir() == "" {
		return nil
	}
	progs := packload.PackTreePrograms(packs)
	if len(progs) == 0 {
		return nil
	}
	var out []packload.ForkPin
	platform := jailPlatform(rt)
	// THE USER'S OPT-IN, read from the user file alone: the one way a present source gives way to
	// the prebuilt (BG-D18).
	optIn := config.ProgramPrebuiltOptIns(nil)
	// AND THE USER'S CHECKOUTS (programs.overrides.<bin>.path), from the same file. Never under the
	// seal, whose launch builds what the packs declare and nothing the user develops.
	var overrides map[string]config.ProgramOverride
	if !o.Sealed {
		overrides = config.ProgramOverrides(nil)
	}
	digestOf := o.packTreeSourceDigests(packs)
	for _, f := range progs {
		// EVERY BACKEND BUILDS A PACK'S TREE: a container backend in its sealed build jail, and
		// macos-user in the darwin sealed act (FP-D24's path), in either mode. A launch never meets the
		// one machine whose darwin act can never run, an account-mode Mac with no sandbox account: the
		// backend's preflight refuses that launch, naming the setup, before any build is pinned
		// (Run's macosUserPreflight). A build that cannot run is refused, never answered with the
		// prebuilt (OQ-BG2).
		out = append(out, resolvePackTreeProgramWith(f, platform, optIn[f.Bin], overrides, digestOf))
	}
	return out
}

// packTreeSourceDigests is packload.Fork.Digest for the packs this launch staged, answered from the
// record staging left beside the tree: it digests every pack-tree program's source directory in the
// same read as the pack's content, or takes both from the pack's snapshot
// (packTreeDigestEntry.SourceDigests).
//
// A checkout, or a directory the record does not answer for, is digested where it sits.
func (o *Options) packTreeSourceDigests(packs []*packload.Pack) func(packload.Fork) (string, error) {
	recorded := readPackTreeDigests(o.packTree)
	sources := map[string]map[string]string{}
	for _, p := range packs {
		if p != nil && strings.HasPrefix(p.Root, o.packTree+string(filepath.Separator)) {
			sources[p.Root] = recorded[packDiffKey(p)].SourceDigests
		}
	}
	return func(f packload.Fork) (string, error) {
		if f.Checkout == "" {
			if d := sources[f.Root][f.PackTreeSourcePath()]; d != "" {
				return d, nil
			}
		}
		return f.Digest()
	}
}

// addPackTreePins joins this launch's pack-tree pins to the fork pins the slot reads: keyed on their
// staged tree's (or the user's checkout's) digest, they ride the
// forks' trigger and slot from here, and say nothing above the dispatch — a hit is silent, and a
// build says its own lines (BG-D10). Called on the FRESH-LAUNCH path alone, just before the slot,
// on both arms: the digest can read a source directory whole, which an attach and a dry run never
// do (§10). Idempotent, for a path that reaches the slot again.
func (o *Options) addPackTreePins(packs []*packload.Pack, rt string) {
	kept := o.forkPinned[:0:0]
	for _, p := range o.forkPinned {
		if !p.Fork.IsPackTree() {
			kept = append(kept, p)
		}
	}
	o.forkPinned = append(kept, o.packTreePins(packs, rt)...)
}
