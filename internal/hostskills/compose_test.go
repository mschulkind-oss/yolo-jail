package hostskills

// compose_test.go pins the DESTINATION-WIDE half of §6a-2: yolo composes a skills dir wholesale,
// so the questions are about the directory rather than about one pack's entries.
//
// The tests are organized around the four passes a composed destination goes through (adopt →
// migrate → render → retire), plus the one property that must never break: nothing the user wrote
// is absent from BOTH the destination and the local pack.
//
// Every home is a t.TempDir(). A test here must never touch a real $HOME — and this file's subject
// MOVES DIRECTORIES, so that is load-bearing beyond the usual.

import (
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// composeFixture builds a destination out of N layers, each a pack name plus a temp skills source,
// and returns the destination plus the sources in layer order. The layer ORDER is the composition
// order, which is what "later wins" means.
func composeFixture(t *testing.T, tier Tier, packs ...string) (Destination, []string) {
	t.Helper()
	home := t.TempDir()
	d := Destination{Dir: filepath.Join(home, ".codex", "skills")}
	var sources []string
	for _, name := range packs {
		src := filepath.Join(t.TempDir(), name, "skills")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, src)
		d.Layers = append(d.Layers, Layer{Pack: name, Tier: tier, Sources: []string{src}})
	}
	return d, sources
}

// composeReq builds a ComposeRequest with temp dirs for everything writable, including a local pack
// the migration can move into.
//
// Configured is left NIL and each test that needs it calls stillConfigured, because nil means "every
// composer has been dropped" and therefore "this package retires nothing" — the fail-closed reading.
// A helper that quietly filled it in would make every retire test pass without anything asserting
// that the R1 boundary is even consulted.
func composeReq(t *testing.T) ComposeRequest {
	t.Helper()
	return ComposeRequest{
		Composed:        &Manifest{Entries: map[string]string{}},
		Legacy:          &Manifest{Entries: map[string]string{}},
		ArchiveRoot:     ArchiveRoot(filepath.Join(t.TempDir(), "archive")),
		Stamp:           "20260804-000000",
		LocalPackSkills: filepath.Join(t.TempDir(), "local", "skills"),
		PackSetComplete: true,
	}
}

// stillConfigured marks a destination's own layers as packs the user still has, which is the ordinary
// state and the one every retire test but TestPruneLeavesADroppedPacksContentToTheConfirmedRetire
// needs. Derived from the layers rather than taking names, so a fixture and its configured set cannot
// drift apart.
func stillConfigured(req *ComposeRequest, dests ...Destination) {
	req.Configured = map[string]bool{}
	for _, d := range dests {
		for _, l := range d.Layers {
			req.Configured[l.Pack] = true
		}
	}
}

// body reads a delivered skill's body, for asserting WHICH layer won a name.
func body(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name, "SKILL.md"))
	if err != nil {
		t.Fatalf("no skill at %s/%s: %v", dir, name, err)
	}
	return string(data)
}

// S1: TWO PACKS, ONE SKILL NAME, NO NAMESPACE → FATAL, and NOTHING is written.
//
// This test replaces TestFlatLaterLayerWinsTheName, which pinned the opposite: §6a-5 established
// that the LAST layer won such a collision, so the local pack (appended last precisely because it
// outranks everything) took the name. The maintainer's 2026-08-05 ruling reverses that deliberately,
// and the reason is worth keeping here rather than only in the plan: an intentional override and an
// accidental clash are the SAME declaration, so yolo cannot tell them apart — and the losing side of
// the old rule got no output line at all. Measured before the change: a pack's skill vanished
// silently. §6a-5's fix (a later pack MAY overwrite yolo's own record) is untouched; what changed is
// that two packs contending for one NAME no longer reaches it.
//
// Flat tier specifically. At namespaced tier each pack has its own subtree, so this pair does not
// contend — which is exactly the remedy the message offers.
func TestFlatCollisionIsFatalAndWritesNothing(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "sflat", "local")
	writeSkill(t, sources[0], "mine", "SHARED BODY")
	writeSkill(t, sources[1], "mine", "LOCAL BODY")

	res, err := RenderHostSkills([]Destination{d}, composeReq(t), false)
	if err == nil {
		t.Fatalf("two packs claiming the skill %q at an unnamespaced destination must be FATAL; "+
			"got results %+v", "mine", res)
	}
	if len(res) != 0 {
		t.Errorf("a refused composition must return no results — a caller printing them would "+
			"report writes that did not happen: %+v", res)
	}
	// NOTHING in the home: the refusal is before any destination is touched, so a multi-destination
	// apply cannot leave the home half-composed.
	if _, serr := os.Stat(d.Dir); !os.IsNotExist(serr) {
		t.Errorf("the destination was created despite the refusal (stat err=%v)", serr)
	}
	// THE MESSAGE IS THE FEATURE. It has to name both packs, both source paths, and both remedies —
	// a fatal the user cannot act on is worse than the silence it replaces.
	msg := err.Error()
	for _, want := range []string{
		"sflat", "local", // both packs
		sources[0], sources[1], // both source paths
		"bare = false",          // remedy 1: give one entry a namespace
		"rename your own skill", // remedy 2
		d.Dir, `"mine"`,         // where, and which name
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the collision error does not mention %q — it is the only thing the user has "+
				"to act on:\n%s", want, msg)
		}
	}
}

// The refusal holds in OBSERVE too. A dry run exists to say what the write would do, and what this
// write would do is refuse: previewing a composition that cannot happen is the dry run disagreeing
// with the write, which every other posture pair in this package is built to prevent.
func TestFlatCollisionIsFatalInObserveToo(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "sflat", "local")
	writeSkill(t, sources[0], "mine", "SHARED BODY")
	writeSkill(t, sources[1], "mine", "LOCAL BODY")

	if _, err := RenderHostSkills([]Destination{d}, composeReq(t), true); err == nil {
		t.Error("observe previewed a composition the write would refuse")
	}
}

// ONE PACK claiming a name twice is NOT a collision: a pack whose two sources ship one name resolves
// that within its own tree (collectSkills, later source wins), which is its to order. Without this,
// the check would refuse every pack that lists two skills dirs.
func TestOnePacksOwnDuplicateIsNotACollision(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	second := filepath.Join(t.TempDir(), "extra")
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, sources[0], "mine", "FIRST SOURCE")
	writeSkill(t, second, "mine", "SECOND SOURCE")
	d.Layers[0].Sources = append(d.Layers[0].Sources, second)

	if cols := Collisions([]Destination{d}); len(cols) != 0 {
		t.Fatalf("one pack's own two sources must not collide with each other: %+v", cols)
	}
	if _, err := RenderHostSkills([]Destination{d}, composeReq(t), false); err != nil {
		t.Fatal(err)
	}
	if got := body(t, d.Dir, "mine"); !strings.Contains(got, "SECOND SOURCE") {
		t.Errorf("within one pack the later source still wins:\n%s", got)
	}
}

// A NAMESPACED PACK does not contend for a bare skill name — which is what makes the message's
// first remedy real rather than advice. Both survive, each under its own name. A layer's Tier
// never namespaces its own skills (docs/reference/pack-system.md PN-D9): the namespace does.
func TestNamespacingResolvesTheCollision(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "sflat", "local")
	d.Layers[1].Namespace = "local" // the local pack is given a namespace
	writeSkill(t, sources[0], "mine", "SHARED BODY")
	writeSkill(t, sources[1], "mine", "LOCAL BODY")

	if cols := Collisions([]Destination{d}); len(cols) != 0 {
		t.Fatalf("a namespaced pack claims `<namespace>-<skill>`, not the bare name: %+v", cols)
	}
	if _, err := RenderHostSkills([]Destination{d}, composeReq(t), false); err != nil {
		t.Fatal(err)
	}
	if got := body(t, d.Dir, "mine"); !strings.Contains(got, "SHARED BODY") {
		t.Errorf("the bare pack keeps the bare name:\n%s", got)
	}
	if got := body(t, d.Dir, "local-mine"); !strings.Contains(got, "LOCAL BODY") {
		t.Errorf("the namespaced pack's copy must land at local-mine:\n%s", got)
	}
}

// A bare skill name against a namespaced pack's DELIVERED name is still a collision: both want
// the same top-level entry. Easy to miss, because only one of the two names is spelled out.
func TestFlatSkillVersusNamespacedSubtreeCollides(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "sflat", "collide")
	d.Layers[1].Namespace = "collide"
	writeSkill(t, sources[0], "collide-whatever", "SHARED BODY") // spelled like the other's
	writeSkill(t, sources[1], "whatever", "LOCAL BODY")

	cols := Collisions([]Destination{d})
	if len(cols) != 1 || cols[0].Name != "collide-whatever" {
		t.Fatalf("a bare skill name against a namespaced pack's delivered name must collide: %+v", cols)
	}
	if _, err := RenderHostSkills([]Destination{d}, composeReq(t), false); err == nil {
		t.Error("the render composed over a top-level name two packs both claim")
	}
}

// A pack that carries NO SKILLS claims nothing, at either tier — the case that would otherwise make
// every stock config fatal. All six shipped agent packs declare a `skills` contribution purely to
// NAME the destination other packs merge into, so a namespaced one (claude, copilot) would "claim"
// a subtree Deliver never writes, and a user pack called `claude` would collide with a directory
// that does not exist.
func TestAPackWithNoSkillsClaimsNothing(t *testing.T) {
	for _, tier := range []Tier{TierFlat, TierNamespaced} {
		t.Run(tier.String(), func(t *testing.T) {
			d, sources := composeFixture(t, tier, "agentpack", "agentpack2")
			_ = sources // both layers deliberately empty: they only NAME the destination
			if cols := Collisions([]Destination{d}); len(cols) != 0 {
				t.Errorf("two content-free agent packs collided: %+v", cols)
			}
		})
	}
}

// An UNRESOLVED layer's destination is not checked at all. Its content could not be read, so the
// claim set is unknown — and a collision computed from the layers that DID resolve would be an
// accusation about packs that did nothing wrong, on an apply the render leaves alone anyway.
func TestUnresolvedLayerSuppressesTheCollisionCheck(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "good", "broken")
	writeSkill(t, sources[0], "mine", "GOOD BODY")
	writeSkill(t, sources[1], "mine", "BROKEN BODY")
	d.Layers[1].Unresolved = true
	d.Layers[1].Problem = "pack broken declares `skills` from \"nope\""

	if cols := Collisions([]Destination{d}); len(cols) != 0 {
		t.Errorf("a destination with an unresolved layer must not be accused of collisions: %+v",
			cols)
	}
}

// A NAME THAT CHANGES HANDS between applies is an update, not a retire-then-write. The per-pack
// retire got this wrong in both directions once several packs merged into one dir: pack A retired
// the name and pack B was refused it.
func TestFlatNameChangingHandsIsAnUpdate(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "a", "b")
	writeSkill(t, sources[0], "shared", "FROM A")
	req := composeReq(t)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	// Pack A stops shipping it, pack B starts.
	if err := os.RemoveAll(filepath.Join(sources[0], "shared")); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, sources[1], "shared", "FROM B")

	res, err := RenderHostSkills([]Destination{d}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, d.Dir, "shared"); !strings.Contains(got, "FROM B") {
		t.Errorf("the new owner's content must land:\n%s", got)
	}
	for _, r := range res {
		if r.Action == ActionArchived {
			t.Errorf("a name moving from one pack to another must not be archived and immediately "+
				"rewritten: %+v", r)
		}
	}
}

// THE RETIRE, at the destination level: a skill NO layer composes any more is archived, never
// deleted. This used to be deliverFlat's per-pack pass; it is a destination-wide pass now because
// only the destination knows the union.
func TestComposeRetiresWhatNoLayerShips(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "goes", "bye")
	writeSkill(t, sources[0], "stays", "here")
	req := composeReq(t)
	stillConfigured(&req, d)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(sources[0], "goes")); err != nil {
		t.Fatal(err)
	}

	res, err := RenderHostSkills([]Destination{d}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	r := find(t, res, "goes")
	if r.Action != ActionArchived {
		t.Fatalf("action = %q, want %q (%q)", r.Action, ActionArchived, r.Detail)
	}
	// RECOVERABLE at the reported path: an archive the user cannot find is a deletion from their
	// point of view.
	at := r.Detail[strings.LastIndex(r.Detail, "→ ")+len("→ "):]
	if _, serr := os.Stat(filepath.Join(at, "SKILL.md")); serr != nil {
		t.Errorf("archived content must be recoverable at the reported path %q: %v", at, serr)
	}
	if _, serr := os.Stat(filepath.Join(d.Dir, "goes")); !os.IsNotExist(serr) {
		t.Errorf("the retired skill should no longer be loadable: %v", serr)
	}
	if _, serr := os.Stat(filepath.Join(d.Dir, "stays", "SKILL.md")); serr != nil {
		t.Errorf("the still-composed skill must survive: %v", serr)
	}
}

// A retiring entry that has become a DANGLING LINK is cleared, not archived: renaming a broken link
// into the archive would report "moved to <path>" as though the content were recoverable there.
func TestComposeRetireClearsADanglingEntry(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "goes", "bye")
	writeSkill(t, sources[0], "stays", "here")
	req := composeReq(t)
	stillConfigured(&req, d)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	// The pack stops shipping it, AND the delivered copy has been replaced by a stale link (the
	// user re-ran their dotfile manager over the top).
	if err := os.RemoveAll(filepath.Join(sources[0], "goes")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(d.Dir, "goes")); err != nil {
		t.Fatal(err)
	}
	target := dangle(t, d.Dir, "goes")

	res, err := RenderHostSkills([]Destination{d}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	r := find(t, res, "goes")
	if r.Action != ActionCleared {
		t.Errorf("a dangling entry being retired must be CLEARED, not archived — there is no "+
			"content to recover: action = %q (%q)", r.Action, r.Detail)
	}
	if !strings.Contains(r.Detail, target) {
		t.Errorf("the report must name the stale target: %q", r.Detail)
	}
	if _, serr := os.Lstat(filepath.Join(d.Dir, "goes")); !os.IsNotExist(serr) {
		t.Errorf("the stale link should be gone: %v", serr)
	}
	if _, recorded := req.Composed.Owner(filepath.Join(d.Dir, "goes")); recorded {
		t.Error("the ownership record must forget a cleared entry")
	}
}

// The flat half of the observe-tense gate (dangling_test.go's TestObserveArchiveUsesTheFutureTense
// keeps the namespaced half): a dry run that says `archived` reads as though it moved the user's
// skill out of their home, which is precisely the fear a dry run exists to allay.
func TestComposeObserveRetireUsesTheFutureTense(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "goes", "bye")
	writeSkill(t, sources[0], "stays", "here")
	req := composeReq(t)
	stillConfigured(&req, d)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(sources[0], "goes")); err != nil {
		t.Fatal(err)
	}

	res, err := RenderHostSkills([]Destination{d}, req, true)
	if err != nil {
		t.Fatal(err)
	}
	if r := find(t, res, "goes"); r.Action != ActionWouldArchive {
		t.Errorf("observe retire action = %q, want %q", r.Action, ActionWouldArchive)
	}
	if _, err := os.Stat(filepath.Join(d.Dir, "goes", "SKILL.md")); err != nil {
		t.Errorf("observe archived the entry: %v", err)
	}
	if _, recorded := req.Composed.Owner(filepath.Join(d.Dir, "goes")); !recorded {
		t.Error("observe forgot the record for a path it did not move — the next real apply would " +
			"then read the user's home as holding a skill nobody owns")
	}
}

// AN INCOMPLETE PACK SET stops the RENDER's own retire, not only the prune's — which is sharper than
// the briefing analogue and is the offline-apply data loss. A content pack whose remote is
// unreachable contributes no layer while the AGENT pack naming the destination still does, so the
// directory IS composed and a retire keyed only on "no layer ships this name" archives the
// unreachable pack's skills on every offline apply while reporting success.
//
// Found by mutation: disabling this guard left the package suite entirely green (one CLI test caught
// it), so the render-level half of PackSetComplete had no coverage at all here.
func TestComposeRenderRetiresNothingWhenThePackSetIsIncomplete(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "agentpack", "contentpack")
	writeSkill(t, sources[1], "fromremote", "REMOTE BODY")
	req := composeReq(t)
	stillConfigured(&req, d)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(d.Dir, "fromremote")
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("the first apply should have delivered it: %v", err)
	}

	// The content pack's remote is unreachable this run: it resolves to nothing, so it contributes
	// no layer — while the agent pack that names the destination still does.
	offline := Destination{Dir: d.Dir, Layers: d.Layers[:1]}
	req.PackSetComplete = false

	res, err := RenderHostSkills([]Destination{offline}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Action == ActionArchived || r.Action == ActionCleared {
			t.Errorf("an offline apply must not retire a merely-unreachable pack's skills: %+v", r)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "SKILL.md")); err != nil {
		t.Errorf("the unreachable pack's skill must survive an offline apply — archiving it costs "+
			"the user a trip to the state dir: %v", err)
	}
	if _, recorded := req.Composed.Owner(dest); !recorded {
		t.Error("the record must still name it, or the next apply reads it as the user's own")
	}
}

// An UNRESOLVED layer leaves the WHOLE destination alone. This is where wholesale composition costs
// more than the per-pack delivery did and has to be more careful: there, a pack whose `from` was
// missing merely delivered nothing of its own; here, composing from the remaining layers would
// archive every OTHER pack's skills because one pack's path was misspelled.
func TestComposeLeavesTheDestinationAloneWhenALayerIsUnresolved(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "good", "broken")
	writeSkill(t, sources[0], "kept", "GOOD")
	req := composeReq(t)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, d.Dir)

	// The second layer's declared source is now unreadable.
	d.Layers[1].Sources = nil
	d.Layers[1].Problem = "pack broken declares `skills` from \"nope\", which is not in its content"
	d.Layers[1].Unresolved = true

	res, err := RenderHostSkills([]Destination{d}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if after := treeSnapshot(t, d.Dir); before != after {
		t.Errorf("an unresolved layer must leave the destination untouched:\nbefore:\n%s\nafter:\n%s",
			before, after)
	}
	var refused bool
	for _, r := range res {
		if r.Action == ActionRefused && strings.Contains(r.Detail, "nope") {
			refused = true
		}
		if r.Action == ActionArchived {
			t.Errorf("an unresolved layer must not cause a retire: %+v", r)
		}
	}
	if !refused {
		t.Errorf("the unresolvable source must be refused BY NAME, never silently: %+v", res)
	}
}

// A destination whose layers all ship NOTHING gets no directory at all. The six shipped agent packs
// declare a `skills` contribution purely to NAME the destination other packs merge into, so
// creating it eagerly would put an empty ~/.codex/skills in every home that selects one.
func TestComposeLeavesNoTraceWhenNoLayerShipsSkills(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "namesonly")
	res, err := RenderHostSkills([]Destination{d}, composeReq(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 0 {
		t.Errorf("a destination no pack ships into should report nothing, got %+v", res)
	}
	if _, serr := os.Stat(d.Dir); !os.IsNotExist(serr) {
		t.Errorf("%s was created for packs that ship no skills", d.Dir)
	}
}

// OBSERVE WRITES NOTHING and resolves every name the same way the write does.
//
// The two layers ship DISTINCT names, and that changed with S1: this fixture used to have both ship
// `mine`, so the second half of the claim was "a collision two layers both reach reports the same
// winner in both postures". A flat collision is now fatal in both postures instead
// (TestFlatCollisionIsFatalInObserveToo covers the agreement for that case), so pinning it here
// would only re-assert the refusal and would stop exercising the composition this test is about.
func TestComposeObserveWritesNothingAndAgreesWithTheWrite(t *testing.T) {
	for _, tier := range []Tier{TierFlat, TierNamespaced} {
		t.Run(tier.String(), func(t *testing.T) {
			d, sources := composeFixture(t, tier, "sflat", "local")
			writeSkill(t, sources[0], "shared", "SHARED BODY")
			writeSkill(t, sources[1], "personal", "LOCAL BODY")
			req := composeReq(t)

			observed, err := RenderHostSkills([]Destination{d}, req, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, serr := os.Stat(d.Dir); !os.IsNotExist(serr) {
				t.Errorf("observe created %s — it must write nothing", d.Dir)
			}
			if len(req.Composed.Entries) != 0 {
				t.Errorf("observe recorded ownership it never took: %v", req.Composed.Entries)
			}
			// Every action a dry run reports must be future-tense, or it reads as though the run
			// mutated the home.
			for _, r := range observed {
				switch r.Action {
				case ActionWrote, ActionArchived, ActionCleared, ActionMoved, ActionUnioned:
					t.Errorf("observe reported a PAST-tense action %q for %q", r.Action, r.Name)
				}
			}
			// The write agrees: same names, same order, same count.
			written, err := RenderHostSkills([]Destination{d}, req, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(observed) != len(written) {
				t.Fatalf("observe reported %d lines and the write %d — a dry run that disagrees "+
					"with the real one is worse than no dry run:\nobserve: %+v\nwrite: %+v",
					len(observed), len(written), observed, written)
			}
			for i := range observed {
				if observed[i].Name != written[i].Name || observed[i].Path != written[i].Path {
					t.Errorf("line %d: observe %q@%q, write %q@%q", i,
						observed[i].Name, observed[i].Path, written[i].Name, written[i].Path)
				}
			}
		})
	}
}

// ADOPTION: an entry yolo cannot prove it composed is the user's, and is named. This is the input to
// the CLI's one-way-door confirmation, and it is the only reason the render ever gets to overwrite
// a directory the user has been keeping skills in.
func TestAdoptionsFindTheUsersOwnSkills(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "packskill", "FROM PACK")
	req := composeReq(t)
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, d.Dir, "mine", "HAND WRITTEN")

	adoptions, _ := Adoptions([]Destination{d}, req)
	if len(adoptions) != 1 || adoptions[0].Name != "mine" {
		t.Fatalf("want exactly the user's own skill, got %+v", adoptions)
	}
}

// yolo's OWN output is never an adoption, from either record. The LEGACY half matters most: without
// it the first apply after an upgrade would offer to migrate every skill a previous yolo delivered
// into the user's local pack, which is the loudest possible way to get the migration wrong.
func TestAdoptionsExcludeYolosOwnOutput(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "packskill", "FROM PACK")
	req := composeReq(t)
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, d.Dir, "composed", "yolo composed this")
	writeSkill(t, d.Dir, "legacy", "an older yolo delivered this")
	// Recorded under a pack name that is NOT the layer being composed, deliberately: the adoption
	// scan must read "is this yolo's?" rather than "is this THIS pack's?", or the local pack's own
	// previously-composed entries would come back as adoptions every apply.
	req.Composed.Record(filepath.Join(d.Dir, "composed"), "someotherpack")
	req.Legacy.Record(filepath.Join(d.Dir, "legacy"), "one")

	if adoptions, _ := Adoptions([]Destination{d}, req); len(adoptions) != 0 {
		t.Errorf("yolo's own output must never be offered for migration, got %+v", adoptions)
	}
}

// A HAND-AUTHORED PLUGIN is not a skill and is not adopted — it is reported and left exactly as it
// is. Moving it into the local pack's skills/ would re-deliver it under a different namespace and
// break the component paths its own manifest declares.
func TestAdoptionsSpareAUserAuthoredPlugin(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "packskill", "FROM PACK")
	req := composeReq(t)
	mine := filepath.Join(d.Dir, "myplugin")
	if err := os.MkdirAll(filepath.Join(mine, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, ".claude-plugin", "plugin.json"),
		[]byte(`{"name":"myplugin","skills":["./"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	adoptions, plugins := Adoptions([]Destination{d}, req)
	if len(adoptions) != 0 {
		t.Errorf("a plugin the user authored must not be migrated as a skill, got %+v", adoptions)
	}
	if len(plugins) != 1 || plugins[0].Action != ActionSkippedUser {
		t.Fatalf("a user-authored plugin must be REPORTED, never silent: %+v", plugins)
	}
	// And the render leaves it alone.
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mine, ".claude-plugin", "plugin.json")); err != nil {
		t.Errorf("the user's plugin must survive the composition: %v", err)
	}
}

// THE MIGRATION, headline case: the user's skill MOVES into the local pack. Behavior-preserving
// rather than merely non-destructive — the point of the ruling.
func TestMigrationMovesTheUsersSkillIntoTheLocalPack(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	req := composeReq(t)
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, d.Dir, "mine", "HAND WRITTEN")
	adoptions, _ := Adoptions([]Destination{d}, req)

	res, err := MigrateHostSkills(adoptions, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Action != ActionMoved {
		t.Fatalf("want one MOVE, got %+v", res)
	}
	data, err := os.ReadFile(filepath.Join(req.LocalPackSkills, "mine", "SKILL.md"))
	if err != nil || !strings.Contains(string(data), "HAND WRITTEN") {
		t.Fatalf("the skill did not reach the local pack: %v %q", err, data)
	}
	if _, err := os.Stat(filepath.Join(d.Dir, "mine")); !os.IsNotExist(err) {
		t.Error("a MOVE must leave nothing behind at the destination — a copy would drift per agent " +
			"again, which is the risk the ruling names")
	}
}

// IDENTICAL CONTENT UNDER ONE NAME IS NOT A COLLISION. Measured before designing (§6a-2): every
// name shared across this jail's four agent skills dirs was byte-identical, so the union resolves
// the common case silently and correctly by comparing CONTENT rather than names.
func TestMigrationUnionsIdenticalDuplicatesSilently(t *testing.T) {
	req := composeReq(t)
	home := t.TempDir()
	a := Destination{Dir: filepath.Join(home, ".codex", "skills")}
	b := Destination{Dir: filepath.Join(home, ".pi", "agent", "skills")}
	for _, d := range []Destination{a, b} {
		if err := os.MkdirAll(d.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeSkill(t, d.Dir, "mine", "IDENTICAL")
	}
	adoptions, _ := Adoptions([]Destination{a, b}, req)
	if len(adoptions) != 2 {
		t.Fatalf("both copies must be seen: %+v", adoptions)
	}

	res, err := MigrateHostSkills(adoptions, req, false)
	if err != nil {
		t.Fatal(err)
	}
	var moved, unioned int
	for _, r := range res {
		switch r.Action {
		case ActionMoved:
			moved++
		case ActionUnioned:
			unioned++
		case ActionRenamed:
			t.Errorf("byte-identical copies are not a conflict and must NOT be suffixed: %+v", r)
		}
	}
	if moved != 1 || unioned != 1 {
		t.Errorf("want one move and one union, got %d/%d: %+v", moved, unioned, res)
	}
	// ONE copy in the local pack, under the bare name.
	entries, err := os.ReadDir(req.LocalPackSkills)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "mine" {
		t.Errorf("the union must leave exactly one `mine`, got %v", dirNames(entries))
	}
	// And both destinations are empty of it.
	for _, d := range []Destination{a, b} {
		if _, serr := os.Stat(filepath.Join(d.Dir, "mine")); !os.IsNotExist(serr) {
			t.Errorf("%s still holds a copy: %v", d.Dir, serr)
		}
	}
}

// DIFFERING CONTENT UNDER ONE NAME IS A REAL CONFLICT: both survive, under distinct names, and the
// suffix names the destination the loser came from. Losing one of two hand-written skills silently
// is the failure this whole ruling exists to prevent.
func TestMigrationKeepsBothOnDifferingContent(t *testing.T) {
	req := composeReq(t)
	home := t.TempDir()
	a := Destination{Dir: filepath.Join(home, ".claude", "skills")}
	b := Destination{Dir: filepath.Join(home, ".codex", "skills")}
	if err := os.MkdirAll(a.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, a.Dir, "mine", "CLAUDE VERSION")
	writeSkill(t, b.Dir, "mine", "CODEX VERSION")
	adoptions, _ := Adoptions([]Destination{a, b}, req)

	res, err := MigrateHostSkills(adoptions, req, false)
	if err != nil {
		t.Fatal(err)
	}
	var renamed *Result
	for i := range res {
		if res[i].Action == ActionRenamed {
			renamed = &res[i]
		}
	}
	if renamed == nil {
		t.Fatalf("differing content under one name must be suffixed, not silently resolved: %+v", res)
	}
	// The report names BOTH sources, which is the whole mitigation: the user has to be able to tell
	// which of their agents held which version.
	for _, want := range []string{"mine", "codex"} {
		if !strings.Contains(renamed.Detail, want) {
			t.Errorf("the conflict report must name %q so the user can tell the two apart: %q",
				want, renamed.Detail)
		}
	}
	// BOTH bodies survive in the local pack.
	found := map[string]bool{}
	entries, err := os.ReadDir(req.LocalPackSkills)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, rerr := os.ReadFile(filepath.Join(req.LocalPackSkills, e.Name(), "SKILL.md"))
		if rerr != nil {
			t.Fatal(rerr)
		}
		switch {
		case strings.Contains(string(data), "CLAUDE VERSION"):
			found["claude"] = true
		case strings.Contains(string(data), "CODEX VERSION"):
			found["codex"] = true
		}
	}
	if !found["claude"] || !found["codex"] {
		t.Errorf("BOTH hand-written skills must survive, got %v in %v", dirNames(entries), found)
	}
}

// THE PROPERTY THAT MUST NEVER BREAK: after a migration and a render, nothing the user wrote is
// absent from BOTH the destination and the local pack. Asserted over the mixed fixture — an
// identical duplicate, a differing pair, and a pack's own skill — because that is the shape a real
// home has.
func TestNothingTheUserWroteIsEverAbsentFromBoth(t *testing.T) {
	req := composeReq(t)
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "pack", "skills")
	writeSkill(t, src, "packskill", "FROM PACK")
	dests := []Destination{
		{Dir: filepath.Join(home, ".claude", "skills"),
			Layers: []Layer{{Pack: "p", Tier: TierFlat, Sources: []string{src}}}},
		{Dir: filepath.Join(home, ".codex", "skills"),
			Layers: []Layer{{Pack: "p", Tier: TierFlat, Sources: []string{src}}}},
		{Dir: filepath.Join(home, ".pi", "agent", "skills"),
			Layers: []Layer{{Pack: "p", Tier: TierFlat, Sources: []string{src}}}},
	}
	// Everything the user wrote, and where.
	userBodies := map[string]string{
		"claude/mine":    "CLAUDE VERSION OF MINE",
		"codex/mine":     "CODEX VERSION OF MINE",
		"pi/mine":        "CLAUDE VERSION OF MINE", // identical to claude's — the union case
		"claude/soleown": "ONLY IN CLAUDE",
	}
	for key, content := range userBodies {
		agent, name, _ := strings.Cut(key, "/")
		var dir string
		for _, d := range dests {
			if strings.Contains(d.Dir, "."+agent) {
				dir = d.Dir
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeSkill(t, dir, name, content)
	}

	adoptions, _ := Adoptions(dests, req)
	if _, err := MigrateHostSkills(adoptions, req, false); err != nil {
		t.Fatal(err)
	}
	// The migration created the local pack, which the composition then includes as a LAYER — the
	// re-resolve a real apply does (§6a-6 defect 2). Appended last, so a personal skill outranks a
	// shared pack's.
	for i := range dests {
		dests[i].Layers = append(dests[i].Layers,
			Layer{Pack: "local", Tier: TierFlat, Sources: []string{req.LocalPackSkills}})
	}
	if _, err := RenderHostSkills(dests, req, false); err != nil {
		t.Fatal(err)
	}

	// Every body the user wrote is readable SOMEWHERE — in the local pack, or still at a
	// destination. Nothing is allowed to be absent from both.
	live := readableBodies(t, req.LocalPackSkills)
	for _, d := range dests {
		for k, v := range readableBodies(t, d.Dir) {
			live[k] = v
		}
	}
	for key, content := range userBodies {
		if !live[content] {
			t.Errorf("%q (the body of %s) is absent from BOTH the destination and the local pack — "+
				"that is the one property this whole change may never break. Live bodies: %v",
				content, key, sortedKeysOf(live))
		}
	}
	// And each one reaches EVERY agent, which is the win the ruling is actually after.
	for _, d := range dests {
		got := readableBodies(t, d.Dir)
		for key, content := range userBodies {
			if !got[content] {
				t.Errorf("%s does not carry %s — one local pack composed into every destination is "+
					"the whole point (bodies present: %v)", d.Dir, key, sortedKeysOf(got))
			}
		}
	}
}

// OBSERVE never moves anything, and resolves the union the SAME way the write does. The second half
// is the trap: a dry run that consulted the filesystem would see every target absent (nothing
// having moved yet) and promise the bare name for two entries the write splits.
func TestMigrationObserveWritesNothingAndAgreesWithTheWrite(t *testing.T) {
	build := func(t *testing.T) (ComposeRequest, []Destination) {
		t.Helper()
		req := composeReq(t)
		home := t.TempDir()
		a := Destination{Dir: filepath.Join(home, ".claude", "skills")}
		b := Destination{Dir: filepath.Join(home, ".codex", "skills")}
		for _, d := range []Destination{a, b} {
			if err := os.MkdirAll(d.Dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		writeSkill(t, a.Dir, "mine", "CLAUDE VERSION")
		writeSkill(t, b.Dir, "mine", "CODEX VERSION")
		return req, []Destination{a, b}
	}

	req, dests := build(t)
	adoptions, _ := Adoptions(dests, req)
	before := linkSnapshot(t, filepath.Dir(dests[0].Dir))
	observed, err := MigrateHostSkills(adoptions, req, true)
	if err != nil {
		t.Fatal(err)
	}
	if after := linkSnapshot(t, filepath.Dir(dests[0].Dir)); before != after {
		t.Errorf("observe moved something:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, serr := os.Stat(req.LocalPackSkills); !os.IsNotExist(serr) {
		t.Errorf("observe created the local pack: %v", serr)
	}
	if len(observed) != 2 {
		t.Fatalf("observe must report both adoptions: %+v", observed)
	}
	if observed[0].Action != ActionWouldMove || observed[1].Action != ActionWouldRename {
		t.Errorf("observe must resolve the conflict the way the write will — one move and one "+
			"rename, got %q and %q", observed[0].Action, observed[1].Action)
	}

	// The write, on an identical fresh fixture, agrees action-for-action.
	wreq, wdests := build(t)
	wadoptions, _ := Adoptions(wdests, wreq)
	written, err := MigrateHostSkills(wadoptions, wreq, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := range written {
		if got, want := written[i].Name, observed[i].Name; got != want {
			t.Errorf("line %d: write says %q, observe said %q", i, got, want)
		}
	}
}

// With NO LOCAL PACK LOCATION the migration falls back to the ARCHIVE — losing nothing, preserving
// nothing. Named as the fallback so the difference is visible: an archived skill is recoverable, a
// moved one is still being composed into every destination.
func TestMigrationFallsBackToTheArchiveWithNoLocalPack(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	req := composeReq(t)
	req.LocalPackSkills = ""
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, d.Dir, "mine", "HAND WRITTEN")
	adoptions, _ := Adoptions([]Destination{d}, req)

	res, err := MigrateHostSkills(adoptions, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Action != ActionArchived {
		t.Fatalf("want one archive, got %+v", res)
	}
	if !strings.Contains(res[0].Detail, "no local pack") {
		t.Errorf("the fallback must say WHY it is the fallback: %q", res[0].Detail)
	}
	// Recoverable, which is the whole reason archiving remains an acceptable fallback.
	at := res[0].Detail[strings.LastIndex(res[0].Detail, "→ ")+len("→ "):]
	if _, serr := os.Stat(filepath.Join(at, "SKILL.md")); serr != nil {
		t.Errorf("the archived skill must be recoverable at %q: %v", at, serr)
	}
}

// THE ORPHAN. A destination NO active pack contributes to any more has its composed content
// archived, so dropping the last contributing pack does not leave content nobody regenerates.
func TestPruneRetiresAnOrphanedDestination(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "one")
	writeSkill(t, sources[0], "packskill", "FROM PACK")
	req := composeReq(t)
	stillConfigured(&req, d)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(d.Dir, "packskill")
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("the render should have delivered it: %v", err)
	}

	// The destination is gone from the config while its composer is still there: retireComposed
	// against an EMPTY want set is what the prune reduces to for a destination the render no longer
	// visits. (A DROPPED pack's content is ruling R1's, not this pass's — see
	// TestPruneLeavesADroppedPacksContentToTheConfirmedRetire.)
	res := retireComposed(d.Dir, nil, req, false)
	if len(res) != 1 || res[0].Action != ActionArchived {
		t.Fatalf("an orphaned destination's content must be archived: %+v", res)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("the orphaned skill should be gone from the home")
	}
}

// A DROPPED PACK's content is left for ruling R1's CONFIRMED retire, not archived here. The two
// passes reach the same paths, so without the boundary this one gets there first and R1's [y/N] never
// fires — the gate intact, the code simply no longer arriving at it. Found by running the lifecycle.
func TestPruneLeavesADroppedPacksContentToTheConfirmedRetire(t *testing.T) {
	d, sources := composeFixture(t, TierFlat, "gone")
	writeSkill(t, sources[0], "packskill", "FROM THE DROPPED PACK")
	req := composeReq(t)
	if _, err := RenderHostSkills([]Destination{d}, req, false); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(d.Dir, "packskill")

	// The pack has left `packs`, so it is not in the active set.
	res := retireComposed(d.Dir, nil, req, false)
	if len(res) != 0 {
		t.Errorf("a dropped pack's content must be left to the confirmed retire, got %+v", res)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Errorf("the content must still be there for the confirmed pass to ask about: %v", err)
	}
	if _, recorded := req.Composed.Owner(dest); !recorded {
		t.Error("the record must still name it — it is the evidence the confirmed retire runs on, " +
			"and dropping it for a path still in the home is the one state yolo cannot recover from")
	}
}

// A NIL ACTIVE SET is REFUSED, not read as "nothing is active": that reading would retire every
// composed destination on a caller bug, which is the one outcome this file exists to prevent.
func TestPruneRefusesAnUnknownActiveSet(t *testing.T) {
	if _, err := PruneHostSkills(nil, nil, t.TempDir(), composeReq(t), false); err == nil {
		t.Error("a nil active set must be refused, not treated as 'no pack is active'")
	}
}

// AN INCOMPLETE PACK SET retires NOTHING (§6a-6 defect 3, found in the sibling kind). A fetched pack
// whose remote is unreachable resolves to nothing, so a destination it was the sole contributor to
// looks orphaned the first time the user is offline — and archiving on that guess costs a trip to
// the state dir.
func TestPruneRetiresNothingWhenThePackSetIsIncomplete(t *testing.T) {
	req := composeReq(t)
	req.PackSetComplete = false
	res, err := PruneHostSkills(nil, map[string]bool{}, t.TempDir(), req, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 0 {
		t.Errorf("an incomplete pack set must retire nothing, got %+v", res)
	}
}

// THE CONTENT DIGEST is what makes the union correct, and it must key on more than file bytes: a
// symlink's TARGET and a file's exec bit are part of a skill's identity. Two dotfile-managed copies
// pointing at different sources are different skills; following the links would make them compare
// equal to whatever they happen to point at today.
func TestTreeDigestDistinguishesLinksAndModes(t *testing.T) {
	root := t.TempDir()
	// Written by hand rather than through writeSkill, which embeds the skill's NAME in its
	// frontmatter — so two writeSkill calls never produce identical bytes and the equal-digest half
	// of this test would pass for the wrong reason.
	identical := func(name string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("same body\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	base, same := identical("a"), identical("b")
	da, err := treeDigest(base)
	if err != nil {
		t.Fatal(err)
	}
	db, err := treeDigest(same)
	if err != nil {
		t.Fatal(err)
	}
	if da != db {
		t.Errorf("identical trees must digest equal, or the union never fires: %q vs %q", da, db)
	}
	// The exec bit changes the identity.
	if err := os.Chmod(filepath.Join(same, "SKILL.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if d, derr := treeDigest(same); derr != nil || d == da {
		t.Errorf("a mode change must change the digest (err=%v)", derr)
	}
	// So does a symlink target.
	l1 := writeSkill(t, root, "l1", "x")
	l2 := writeSkill(t, root, "l2", "x")
	if err := os.Symlink("/one/place", filepath.Join(l1, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/another/place", filepath.Join(l2, "link")); err != nil {
		t.Fatal(err)
	}
	d1, _ := treeDigest(l1)
	d2, _ := treeDigest(l2)
	if d1 == d2 {
		t.Error("two skills whose links point at DIFFERENT sources are different skills — the " +
			"digest must not follow the link")
	}
}

// The suffix names the DESTINATION, derived from the path rather than from the contributing packs:
// the pack list is in config order, so its first entry is whichever pack the user happened to list
// first, which would label a `.codex/skills` conflict after an unrelated pack.
func TestDestinationLabelNamesTheAgent(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/u/.claude/skills":          "claude",
		"/home/u/.pi/agent/skills":        "pi",
		"/home/u/.config/opencode/skills": "opencode",
		// agy's destination, and the INNER segment is right: `antigravity-cli` is the tool, while
		// `.gemini` is the vendor dir it shares with anything else Google ships. Scanning inward from
		// the skills dir is what gets the more specific answer.
		"/home/u/.gemini/antigravity-cli/skills": "antigravity-cli",
		// No agent segment at all: the nearest real one, which is at least a name the user
		// recognizes from the path.
		"/home/u/skills": "u",
	} {
		if got := destinationLabel(dir); got != want {
			t.Errorf("destinationLabel(%q) = %q, want %q", dir, got, want)
		}
	}
}

// dirNames renders a ReadDir result for an error message.
func dirNames(entries []os.DirEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// readableBodies is the set of SKILL.md bodies readable anywhere under root, which is how "is the
// user's content still reachable?" is asked without knowing what name it ended up under.
func readableBodies(t *testing.T, root string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	_ = filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi == nil || fi.IsDir() || filepath.Base(p) != "SKILL.md" {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		for _, line := range strings.Split(string(data), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				out[line] = true
			}
		}
		return nil
	})
	return out
}

func sortedKeysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestAdoptionsFenceOffAReservedChild is the measured data loss, reproduced.
//
// The shape matters: `synced` clears every OTHER skip in Adoptions — it is not dot-prefixed, it IS
// a directory, it sits in no ownership record, and it carries no manifest AT ITS OWN LEVEL, because
// a sync root's manifests are two levels down, one per identity bucket. So the fixture builds
// exactly that: an identity bucket holding a real plugin, under a reserved parent. Without the
// fence this is adopted, moved into the local pack, and composed back byte-identically — which
// looks like success until the next upstream sync.
func TestAdoptionsFenceOffAReservedChild(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	d.Reserved = []string{"synced"}
	req := composeReq(t)
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A sync root with its manifest two levels down — the shape that defeats the plugin check.
	bucket := filepath.Join(d.Dir, "synced", "1111-2222_3333-4444")
	if err := os.MkdirAll(filepath.Join(bucket, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucket, ".claude-plugin", "plugin.json"),
		[]byte(`{"name":"from-claude-ai"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, d.Dir, "mine", "HAND WRITTEN")

	adoptions, reported := Adoptions([]Destination{d}, req)

	for _, a := range adoptions {
		if a.Name == "synced" {
			t.Fatalf("ADOPTED the reserved sync root — this is the measured data loss: %+v", a)
		}
	}
	if len(adoptions) != 1 || adoptions[0].Name != "mine" {
		t.Fatalf("the fence must not cost the user's own skills; got %+v", adoptions)
	}
	// The notice: a fence nobody is told about is how a user concludes yolo lost their skills.
	var notice *Result
	for i := range reported {
		if reported[i].Name == "synced" {
			notice = &reported[i]
		}
	}
	if notice == nil {
		t.Fatal("a non-empty reserved child must be REPORTED, not skipped silently")
	}
	if notice.WouldChange {
		t.Error("a reserved child is declined at every posture, so it is never a pending change")
	}
	if notice.Action != ActionReserved {
		t.Errorf("the notice needs its OWN action — ActionSkippedUser prints detail-on-demand, and "+
			"a fence a user only sees under --verbose reads later as yolo losing their skills; got %q",
			notice.Action)
	}
	// ONE PHRASE (ST-N2): what the tree is and that yolo leaves it alone. With no note from the
	// pack, the phrase is generic — core names no vendor.
	if notice.Detail != "another tool's sync root; yolo leaves it alone" {
		t.Errorf("the notice without a pack note: got %q", notice.Detail)
	}

	// With the owning pack's note, the phrase is the pack's words.
	d.ReservedNotes = map[string]string{"synced": "skills Claude Code syncs from your claude.ai account"}
	_, reported = Adoptions([]Destination{d}, req)
	for _, r := range reported {
		if r.Name == "synced" && r.Detail !=
			"skills Claude Code syncs from your claude.ai account; yolo leaves it alone" {
			t.Errorf("the notice with a pack note: got %q", r.Detail)
		}
	}
}

// An EMPTY reserved child is fenced but NOT announced — otherwise every user with the feature
// switched on and nothing synced gets a line about a directory they have never filled.
func TestAdoptionsSayNothingAboutAnEmptyReservedChild(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	d.Reserved = []string{"synced"}
	req := composeReq(t)
	if err := os.MkdirAll(filepath.Join(d.Dir, "synced"), 0o755); err != nil {
		t.Fatal(err)
	}

	adoptions, reported := Adoptions([]Destination{d}, req)
	if len(adoptions) != 0 {
		t.Errorf("an empty reserved child is still fenced; got %+v", adoptions)
	}
	if len(reported) != 0 {
		t.Errorf("an empty reserved child must be silent; got %+v", reported)
	}
}

// TestComposeHostSkillsUnionsReservedAcrossLayers pins the CALL SITE that carries the declaration
// from the pack manifest onto the destination. A fence that the walker supports but nothing
// populates protects nothing, and no test of Adoptions alone would notice.
//
// Union, not last-wins: a fence is a safety property, so one pack declaring a name is enough and a
// later layer must not be able to un-declare it.
func TestComposeHostSkillsUnionsReservedAcrossLayers(t *testing.T) {
	home := t.TempDir()
	dests := ComposeHostSkills(reservedPackFixture(t), home)
	if len(dests) != 1 {
		t.Fatalf("want one destination, got %d", len(dests))
	}
	if !dests[0].IsReserved("synced") {
		t.Fatalf("the pack's declared reserved child did not reach the destination: %+v",
			dests[0].Reserved)
	}
	if len(dests[0].Reserved) != 1 {
		t.Errorf("a name declared by two layers must appear once; got %v", dests[0].Reserved)
	}
}

// reservedPackFixture builds TWO packs that both declare the same reserved child, through the real
// manifest decoder rather than by hand-filling the struct — so the test also proves the field
// survives JSON decoding, which a literal Contribution would not.
func reservedPackFixture(t *testing.T) []*packload.Pack {
	t.Helper()
	var out []*packload.Pack
	for _, name := range []string{"claude", "local"} {
		m, problems := packdecl.Decode([]byte(`{
  "name": "` + name + `",
  "contributes": [
    {"kind": "skills", "agent": "claude", "into": ".claude/skills", "reserved": ["synced"]}
  ]
}`))
		if len(problems) > 0 {
			t.Fatalf("fixture manifest for %q did not decode cleanly: %v", name, problems)
		}
		out = append(out, &packload.Pack{Name: name, Decl: m})
	}
	return out
}

// TestReservedRootWithOnlyAnIdentityBucketIsSilent is the cried-wolf case §4.2 names, and it is
// the measured shape rather than an invented one: a sync bucket is minted from the user's IDENTITY,
// so it exists as soon as the feature is switched on and stays EMPTY until something syncs, with a
// zero-byte `.bucket-<uuid>` marker beside it.
//
// Keyed on existence this fires for every user with the feature on and nothing synced, forever,
// about nothing — the line that teaches a reader to skip yolo's output.
func TestReservedRootWithOnlyAnIdentityBucketIsSilent(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	d.Reserved = []string{"synced"}
	req := composeReq(t)
	root := filepath.Join(d.Dir, "synced")
	if err := os.MkdirAll(filepath.Join(root, "1111-2222_3333-4444"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".bucket-1111-2222_3333-4444"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	adoptions, reported := Adoptions([]Destination{d}, req)
	if len(adoptions) != 0 {
		t.Errorf("still fenced regardless of content; got %+v", adoptions)
	}
	if len(reported) != 0 {
		t.Fatalf("an identity-minted EMPTY bucket plus its marker is not content — this notice "+
			"would fire for everyone, forever, about nothing; got %+v", reported)
	}
}

// A bucket holding a synced PLUGIN is content, even though its only entry is dot-prefixed. Pins the
// asymmetry: dot-skipping applies beside the buckets, never inside one.
func TestReservedRootWithADotOnlyBucketIsContent(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	d.Reserved = []string{"synced"}
	req := composeReq(t)
	bucket := filepath.Join(d.Dir, "synced", "1111-2222_3333-4444")
	if err := os.MkdirAll(filepath.Join(bucket, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, reported := Adoptions([]Destination{d}, req)
	if len(reported) != 1 {
		t.Fatalf("a bucket whose only entry is `.claude-plugin/` IS a synced plugin — going silent "+
			"there hides a tree the user does have; got %+v", reported)
	}
}

// TestReservedInLocalPackFindsAnAlreadyAdoptedSyncRoot is §7's recovery report: the damage the
// fence arrived too late to prevent.
//
// A local-pack skills entry whose NAME is a reserved child can only have got there by a previous
// apply adopting it — so finding the name is finding the defect, invisibly present on any home that
// ran `yolo host apply --assert` before the fence existed.
func TestReservedInLocalPackFindsAnAlreadyAdoptedSyncRoot(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	d.Reserved = []string{"synced"}
	local := t.TempDir()
	// What a previous adoption left: the sync root, moved wholesale into the local pack.
	if err := os.MkdirAll(filepath.Join(local, "synced", "1111_2222", "a-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	// And a skill the user really does own, which must not be reported.
	if err := os.MkdirAll(filepath.Join(local, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}

	found := ReservedInLocalPack([]Destination{d}, local)
	if len(found) != 1 || found[0].Name != "synced" {
		t.Fatalf("want exactly the adopted sync root, got %+v", found)
	}
	if found[0].WouldChange {
		t.Error("the report half moves nothing, so it is never a pending change")
	}
	// It must name where the tree CAME FROM — that is the fact the user cannot reconstruct.
	if !strings.Contains(found[0].Detail, filepath.Join(d.Dir, "synced")) {
		t.Errorf("the finding must name the destination it was taken out of; got %q", found[0].Detail)
	}
	// And it must NOT claim to have fixed anything, since §7 rules nothing moves unasked.
	for _, forbidden := range []string{"restored", "moved back", "put back for you"} {
		if strings.Contains(found[0].Detail, forbidden) {
			t.Errorf("the report half must not imply it acted; found %q in: %s",
				forbidden, found[0].Detail)
		}
	}
}

// No local pack, or a local pack with nothing reserved in it, finds nothing — the common case, and
// it must cost no output.
func TestReservedInLocalPackIsQuietOnACleanHome(t *testing.T) {
	d, _ := composeFixture(t, TierFlat, "one")
	d.Reserved = []string{"synced"}
	local := t.TempDir()
	if err := os.MkdirAll(filepath.Join(local, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ReservedInLocalPack([]Destination{d}, local); len(got) != 0 {
		t.Errorf("a clean local pack must report nothing; got %+v", got)
	}
	if got := ReservedInLocalPack([]Destination{d}, ""); len(got) != 0 {
		t.Errorf("no local pack must report nothing; got %+v", got)
	}
}

func TestGroupCollisionsZeroOneAndManyDestinations(t *testing.T) {
	if got := GroupCollisions(nil); got != nil {
		t.Errorf("GroupCollisions(nil) = %+v, want nil", got)
	}
	if got := GroupCollisions([]Collision{}); got != nil {
		t.Errorf("GroupCollisions(empty) = %+v, want nil", got)
	}

	claims := []Claim{
		{Pack: "acme/a", Author: "prose-style", Source: "skills/prose-style", NamespaceStep: "`yolo config set packs[0].bare false --user`"},
		{Pack: "acme/b", Author: "prose-style", Source: "skills/prose-style", NamespaceStep: "`yolo config set pack_sources.b.bare false --user`"},
	}
	single := GroupCollisions([]Collision{{Dir: "~/.claude/skills", Name: "prose-style", Claims: claims}})
	if len(single) != 1 {
		t.Fatalf("len(single) = %d, want 1", len(single))
	}
	if len(single[0].Dirs) != 1 || single[0].Dirs[0] != "~/.claude/skills" {
		t.Errorf("single[0].Dirs = %v, want [~/.claude/skills]", single[0].Dirs)
	}
	if strings.Contains(single[0].Message(), ", ") && strings.Contains(strings.SplitN(single[0].Message(), ":", 2)[0], ",") {
		t.Errorf("single destination header has comma: %s", single[0].Message())
	}

	manyCols := []Collision{
		{Dir: "~/.pi/agent/skills", Name: "prose-style", Claims: claims},
		{Dir: "~/.claude/skills", Name: "prose-style", Claims: claims},
		{Dir: "~/.codex/skills", Name: "prose-style", Claims: claims},
		{Dir: "~/.claude/skills", Name: "prose-style", Claims: claims},
		{Dir: "~/.copilot/skills", Name: "prose-style", Claims: claims},
	}
	many := GroupCollisions(manyCols)
	if len(many) != 1 {
		t.Fatalf("len(many) = %d, want 1", len(many))
	}
	wantDirs := []string{"~/.claude/skills", "~/.codex/skills", "~/.copilot/skills", "~/.pi/agent/skills"}
	if len(many[0].Dirs) != len(wantDirs) {
		t.Fatalf("many[0].Dirs = %v, want %v", many[0].Dirs, wantDirs)
	}
	for i, w := range wantDirs {
		if many[0].Dirs[i] != w {
			t.Errorf("many[0].Dirs[%d] = %q, want %q", i, many[0].Dirs[i], w)
		}
	}
	err := CollisionError(manyCols)
	if err == nil {
		t.Fatal("CollisionError returned nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "1 skill name is used by more than one pack:") {
		t.Errorf("CollisionError header wrong:\n%s", msg)
	}
	if !strings.Contains(msg, "~/.claude/skills, ~/.codex/skills, ~/.copilot/skills, ~/.pi/agent/skills:") {
		t.Errorf("CollisionError did not list all sorted destinations:\n%s", msg)
	}
}

func TestGroupCollisionsKeepsDifferingClaimsOrStepsSeparate(t *testing.T) {
	claimsA := []Claim{
		{Pack: "acme/a", Author: "review", Source: "skills/review", NamespaceStep: "`yolo config set packs[0].bare false --user`"},
		{Pack: "local", Author: "review", Source: "~/.config/yolo-jail/local/skills/review", Local: true},
	}
	claimsB := []Claim{
		{Pack: "acme/a", Author: "review", Source: "skills/review", Inner: true},
		{Pack: "local", Author: "review", Source: "~/.config/yolo-jail/local/skills/review", Local: true},
	}
	claimsC := []Claim{
		{Pack: "acme/c", Author: "review", Source: "skills/review", NamespaceStep: "`yolo config set packs[1].bare false --user`"},
		{Pack: "local", Author: "review", Source: "~/.config/yolo-jail/local/skills/review", Local: true},
	}
	groups := GroupCollisions([]Collision{
		{Dir: "~/.claude/skills", Name: "review", Claims: claimsA},
		{Dir: "~/.pi/agent/skills", Name: "review", Claims: claimsB},
		{Dir: "~/.codex/skills", Name: "review", Claims: claimsC},
	})
	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3 (differing claims/steps must not merge)", len(groups))
	}
	err := CollisionError([]Collision{
		{Dir: "~/.claude/skills", Name: "review", Claims: claimsA},
		{Dir: "~/.pi/agent/skills", Name: "review", Claims: claimsB},
	})
	if !strings.Contains(err.Error(), "2 skill names are used by more than one pack:") {
		t.Errorf("CollisionError plural header wrong:\n%s", err.Error())
	}
}

func TestPackLayerUsesDisplaySourcePathAndForwardsNamespaceStepAndLocal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	fetchedRoot := filepath.Join(home, ".local", "share", "yolo-jail", "packs", "trees", "0123456789abcdef0123456789abcdef01234567")
	fetched := &packload.Pack{
		Name:          "acme/tools",
		Root:          t.TempDir(),
		SourceRoot:    fetchedRoot,
		NamespaceStep: "`yolo config set pack_sources.acme.bare false --user`",
		Local:         false,
	}
	fl := PackLayer(fetched)
	if fl.NamespaceStep != fetched.NamespaceStep {
		t.Errorf("fetched NamespaceStep = %q, want %q", fl.NamespaceStep, fetched.NamespaceStep)
	}
	if fl.Local {
		t.Errorf("fetched Local = true, want false")
	}
	if got := fl.source(filepath.Join(fetched.Root, "skills", "deploy")); got != "skills/deploy" {
		t.Errorf("fetched source = %q, want %q", got, "skills/deploy")
	}

	localRoot := filepath.Join(home, ".config", "yolo-jail", "local")
	localPack := &packload.Pack{
		Name:       "local",
		Root:       t.TempDir(),
		SourceRoot: localRoot,
		Local:      true,
	}
	ll := PackLayer(localPack)
	if !ll.Local {
		t.Errorf("local Local = false, want true")
	}
	if got := ll.source(filepath.Join(localPack.Root, "skills", "deploy")); got != "~/.config/yolo-jail/local/skills/deploy" {
		t.Errorf("local source = %q, want %q", got, "~/.config/yolo-jail/local/skills/deploy")
	}
}

func TestCollisionStepEmitsConcreteCLIVerbsWithoutRetiredRemedies(t *testing.T) {
	c := Collision{
		Dir:  "~/.claude/skills",
		Name: "deploy",
		Claims: []Claim{
			{Pack: "acme/a", Author: "deploy", Source: "skills/deploy", NamespaceStep: "`yolo config set packs[0].bare false --user`"},
			{Pack: "local", Author: "deploy", Source: "~/.config/yolo-jail/local/skills/deploy", Local: true},
		},
	}
	msg := c.Message()
	for _, want := range []string{
		"`yolo config set packs[0].bare false --user`",
		"`yolo pack remove acme/a`",
		"rename your own skill in local",
		"`yolo check`",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "``") {
		t.Errorf("message contains malformed double backticks:\n%s", msg)
	}
	for _, retired := range []string{"RENAME", "skills_tier", "/acme/a:deploy", "yolo pack remove local"} {
		if strings.Contains(msg, retired) {
			t.Errorf("message contains retired/invalid remedy %q:\n%s", retired, msg)
		}
	}
}
