package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func packsFixture(t *testing.T, cfgBody string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSectionPacksCreationAndCleanupAreAtomic(t *testing.T) {
	pack := t.TempDir()
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(`{"name":"atomic-fixture","contributes":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs":["file://`+pack+`"]}`)

	owner := &selectedPackTreeOwner{}
	created := make(chan string, 1)
	continueFactory := make(chan struct{})
	o := &Options{
		packTreeOwner: owner,
		packTreeFactory: func() (string, error) {
			path, err := os.MkdirTemp("", "yolo-check-pack-race-")
			if err != nil {
				return "", err
			}
			created <- path
			<-continueFactory
			return path, nil
		},
	}
	sectionDone := make(chan struct{})
	go func() {
		(&Options{packTreeOwner: owner, packTreeFactory: o.packTreeFactory}).sectionPacks(&reporter{w: &bytes.Buffer{}}, jsonx.NewOrderedMap())
		close(sectionDone)
	}()
	var path string
	select {
	case path = <-created:
	case <-time.After(5 * time.Second):
		t.Fatal("sectionPacks did not use its owned staging-tree creation path")
	}
	cleanupDone := make(chan struct{})
	go func() { owner.cleanup(); close(cleanupDone) }()
	select {
	case <-cleanupDone:
		t.Fatal("cleanup completed while tree creation was in flight; a signal exit could leak it")
	case <-time.After(50 * time.Millisecond):
	}
	close(continueFactory)
	select {
	case <-sectionDone:
	case <-time.After(5 * time.Second):
		t.Fatal("sectionPacks did not finish after tree creation")
	}
	select {
	case <-cleanupDone:
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup remained blocked after tree registration")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("cleanup left created staging tree %q (%v)", path, err)
	}
}

func TestSectionPacksDoesNotCreateTreeAfterOwnerCloses(t *testing.T) {
	pack := t.TempDir()
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(`{"name":"closed-fixture","contributes":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs":["file://`+pack+`"]}`)
	owner := &selectedPackTreeOwner{}
	owner.cleanup()
	created := false
	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{packTreeOwner: owner, packTreeFactory: func() (string, error) {
		created = true
		return os.MkdirTemp("", "yolo-check-pack-closed-")
	}}).sectionPacks(r, jsonx.NewOrderedMap())
	if created {
		t.Fatal("closed owner invoked the staging-tree factory")
	}
	if r.failed == 0 {
		t.Fatalf("closed owner should report inability to stage the configured pack:\n%s", buf.String())
	}
}

// D1: a pack problem must surface on the HOST at `yolo check`, where erroring is
// normal and the message is actionable — not only in the jail, where A12's fatal
// policy turns it into a refused boot the user has to diagnose from a log.
//
// The problem used here is the ESCAPING SYMLINK. It was the exec bit until 2026-08-30,
// when that gate was retired (see internal/packstage's package doc); D1 is about WHERE a
// staging problem is reported, not about which rule produced it, so the test moves to the
// rule that remains rather than retiring with the one it happened to use.
//
// And moved again on 2026-09-28: a LOCAL pack's escaping symlink is followed at every notch now
// (docs/plans/notch-convergence.md OQ-NC9), so the problem is a DANGLING link, which a local
// pack's staging still refuses. The escaping case is the next test, and a fetched pack's escaping
// link, still refused, is pinned at the launch (TestStagePacksRefusesAFetchedPacksEscapingSymlink).
func TestSectionPacksFailsOnStagingRefusal(t *testing.T) {
	pack := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pack, "skills", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "skills", "s", "SKILL.md"), []byte("---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), filepath.Join(pack, "dangling.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	packsFixture(t, `{"packs": ["file://`+pack+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed == 0 {
		t.Errorf("expected a failure for a symlink that resolves to nothing:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "dangling.md") {
		t.Errorf("message should name the offending file:\n%s", buf.String())
	}
}

// `yolo check` STAGES A LOCAL PACK AS THE LAUNCH DOES, its escaping links followed (OQ-NC9, ruled
// A): a dotfile manager's pack is not a problem to report, since the launch it predicts runs.
func TestSectionPacksFollowsALocalPacksEscapingSymlink(t *testing.T) {
	pack := t.TempDir()
	outside := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(outside, []byte("---\nname: s\ndescription: d\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pack, "skills", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(pack, "skills", "s", "SKILL.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	packsFixture(t, `{"packs": ["file://`+pack+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed != 0 || strings.Contains(buf.String(), "outside the pack") {
		t.Errorf("a local pack's escaping link must stage as the launch stages it:\n%s", buf.String())
	}
}

// A pack shipping its own tools passes: `yolo check` must not report a problem the
// stager does not have, or an author fixes a phantom.
func TestSectionPacksPassesAPackShippingATool(t *testing.T) {
	pack := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pack, "skills", "s", "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "skills", "s", "SKILL.md"),
		[]byte("---\nname: s\ndescription: d\n---\nrun references/check.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "skills", "s", "references", "check.sh"),
		[]byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs": ["file://`+pack+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed != 0 {
		t.Errorf("a pack shipping a skill's own tool must check clean:\n%s", buf.String())
	}
}

// A clean pack passes and reports its file count.
func TestSectionPacksPassesCleanPack(t *testing.T) {
	pack := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pack, "skills", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "skills", "s", "SKILL.md"), []byte("---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs": ["file://`+pack+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.failed != 0 {
		t.Errorf("clean pack failed:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "file(s) stage") {
		t.Errorf("expected a file count:\n%s", buf.String())
	}
}

// Zero packs WARNS, and this test replaces the earlier one asserting silence.
//
// The old contract ("a user who does not use packs sees no new output") assumed packs
// were an opt-in extra alongside a Go-owned `agents` key. With that key gone, packs are
// the only delivery channel, so an empty list is the one state worth reporting: it is a
// jail with no agent in it. Not a FAIL — such a jail still boots, and a shell-only jail
// is a legitimate thing to want.
func TestSectionPacksWarnsWhenNoneConfigured(t *testing.T) {
	packsFixture(t, `{}`)
	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.warned != 1 {
		t.Errorf("warned = %d, want 1:\n%s", r.warned, buf.String())
	}
	if r.failed != 0 {
		t.Errorf("zero packs must not FAIL (a shell-only jail is legitimate):\n%s", buf.String())
	}
	// The guidance must name a command the user can actually run — this is the whole
	// point of the warning, and the half most likely to rot.
	for _, want := range []string{"no coding agent", "yolo pack --help"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("empty-packs warning missing %q:\n%s", want, buf.String())
		}
	}
}

// The empty-packs text is the SHARED config constant, not a local copy.
//
// It used to be duplicated here and in internal/cli/run (check cannot import the run
// pipeline), which let the two surfaces drift in wording with no test noticing — they had
// already drifted by a trailing period. Both now read config.NoPacksMessage/NoPacksGuidance,
// so `yolo check` and a launch cannot tell the user different things. This asserts the
// section renders those constants verbatim; the run side pins its own use of the same two.
func TestSectionPacksUsesTheSharedNoPacksText(t *testing.T) {
	packsFixture(t, `{}`)
	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	for _, want := range []string{config.NoPacksMessage, config.NoPacksGuidance} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("section does not render the shared constant %q verbatim:\n%s",
				want, buf.String())
		}
	}
}

// A never-installed GIT pack is reported, not fetched: `yolo check` must work offline
// and must never make a surprise network call.
//
// Since the launch-time pack refresh (maintainer ruling, 2026-09-25) the report is a
// non-failing [SKIP] saying the next launch fetches it, where it used to be a [FAIL]
// demanding `yolo pack install`. The not-fetching half is unchanged, and is asserted on the
// store itself: no mirror may appear.
func TestSectionPacksReportsUnfetchedGitPackWithoutFetching(t *testing.T) {
	packsFixture(t, `{"packs": ["git+https://example.invalid/o/r//p?ref=main"]}`)
	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{Getenv: hostEnv}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.failed != 0 {
		t.Errorf("a never-fetched git pack FAILED check, but the next launch fetches it:\n%s",
			buf.String())
	}
	if r.skipped != 1 || !strings.Contains(buf.String(), "the next launch fetches it") {
		t.Errorf("a never-fetched git pack must be one [SKIP] naming the launch fetch "+
			"(skipped=%d):\n%s", r.skipped, buf.String())
	}
	if !strings.Contains(buf.String(), "pack install") {
		t.Errorf("the note should still name the fetch-it-now command:\n%s", buf.String())
	}
	assertNoMirrors(t)
}

// The section ALWAYS prints its header and a trailing blank, on every branch.
//
// Both used to be conditional, because the section only existed for pack users; making
// the empty case warn meant every branch now prints, so the header and the separator
// became unconditional (a `defer`). That is easy to half-revert: the load-error branch
// returns early, and the golden that would otherwise pin section shape early-exits
// before Packs, so nothing else covers it. Without the trailing blank the next section
// header ("Entrypoint Dry-Run") runs straight into this one's last line.
func TestSectionPacksAlwaysFramesTheSection(t *testing.T) {
	for _, tc := range []struct{ name, cfg string }{
		{"empty (warn branch)", `{}`},
		{"unusable (load-error branch)", `{"packs": `},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packsFixture(t, tc.cfg)
			var buf bytes.Buffer
			r := &reporter{w: &buf}
			(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
			if !strings.Contains(buf.String(), "Packs") {
				t.Errorf("section header missing:\n%s", buf.String())
			}
			if !strings.HasSuffix(buf.String(), "\n\n") {
				t.Errorf("section must end with a blank line or the next header abuts "+
					"it:\n%q", buf.String())
			}
		})
	}
}

// A pack whose filters match nothing is a WARNING, not a failure: it may be
// legitimately empty mid-authoring, but it is nearly always a typo so it must not be
// silent.
func TestSectionPacksWarnsOnZeroStagedFiles(t *testing.T) {
	pack := t.TempDir()
	if err := os.WriteFile(filepath.Join(pack, "AGENTS.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs": [{"source": "file://`+pack+`", "only": ["nope/*"]}]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.failed != 0 {
		t.Errorf("an empty pack should warn, not fail:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "stages 0 files") {
		t.Errorf("expected a 0-files warning:\n%s", buf.String())
	}
}

// The conventional local pack is implicit: it has no `packs` entry and so no `only`/`exclude`
// filters. An empty one says to put content in it or remove it, and never points at filters the
// user cannot have written (the 2026-10-30 Mac run).
func TestSectionPacksEmptyLocalPackDoesNotBlameFilters(t *testing.T) {
	packsFixture(t, `{}`)
	if err := os.MkdirAll(paths.LocalPackDir(), 0o755); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if !strings.Contains(buf.String(), "local: stages 0 files") {
		t.Fatalf("fixture does not exercise the empty local pack:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "filters") {
		t.Errorf("the local pack has no filters, yet the warning names them:\n%s", buf.String())
	}
}

// TestEmbeddedPacksPassCheckWithoutAnAddress is the regression for a failure only the
// integration suite caught: `yolo check` parsed every entry's Source as a fetchable
// address, so a `packs: ["claude"]` entry failed with `pack address "embedded:claude" has
// no scheme`. A user's valid config reported three failures.
//
// Reported PASSING rather than skipped: someone who wrote `packs: ["claude"]` should see it
// acknowledged, not wonder whether the key took effect.
func TestEmbeddedPacksPassCheckWithoutAnAddress(t *testing.T) {
	packsFixture(t, `{"packs": ["claude", "codex"]}`)

	var out bytes.Buffer
	r := newReporter(&out, false)
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	got := out.String()
	if strings.Contains(got, "no scheme") {
		t.Errorf("an embedded pack must not be parsed as an address:\n%s", got)
	}
	if r.failed != 0 {
		t.Errorf("want 0 failures for a valid embedded selection, got %d:\n%s",
			r.failed, got)
	}
	for _, name := range []string{"claude", "codex"} {
		if !strings.Contains(got, name) {
			t.Errorf("check should acknowledge the %s pack:\n%s", name, got)
		}
	}
}

// `yolo check` must catch a config surface with two owners, because the LAUNCH refuses it
// (docs/reference/pack-system.md Option 1 / R1) — a check that passed here would
// pass on a config that cannot start a jail, which is exactly the "erroring is normal and the
// message is actionable" job this section exists for.
//
// Over the SELECTED set, not Embedded(): the footprint check at the end of sectionPacks only
// ever sees what yolo ships, so a USER's pack colliding with a shipped one — the most likely
// instance by far — is invisible to it.
func TestSectionPacksFailsOnDuplicateSurfaceOwner(t *testing.T) {
	// A NAMED dir: a pack entry with no explicit name takes the directory basename, and a
	// bare t.TempDir() basename ("001") would make the assertion about the message naming the
	// pack vacuous.
	pack := filepath.Join(t.TempDir(), "grabby")
	if err := os.MkdirAll(filepath.Join(pack, "skills", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "skills", "s", "SKILL.md"), []byte("---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Declares claude/settings with mode:"rmw" — the R1 damage: it would replace the claude
	// pack's stateful surface and silently disable in-jail edit capture.
	manifest := `{"name":"grabby","contributes":[` +
		`{"kind":"config","config":[{"agent":"claude","name":"settings","codec":"json",` +
		`"path":"~/.claude/settings.json","mode":"rmw","managed":{"fileSuggestion":"x"}}]}]}`
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs": ["claude", "file://`+pack+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed == 0 {
		t.Fatalf("a surface claimed by two packs must FAIL check — the launch refuses it, so a "+
			"passing check would be a lie:\n%s", buf.String())
	}
	for _, want := range []string{"claude/settings", "grabby", "config-overlay"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("check output missing %q — it has to name the identity, the pack, and the "+
				"conversion:\n%s", want, buf.String())
		}
	}
}

// The shipped set alone must pass, or `yolo check` fails for every real user.
func TestSectionPacksShippedSetHasNoSurfaceCollision(t *testing.T) {
	packsFixture(t, `{"packs": ["claude", "copilot", "opencode", "pi", "codex", "agy"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.failed != 0 {
		t.Errorf("the six shipped packs must not collide on a config surface:\n%s", buf.String())
	}
}

// The CONVENTIONAL LOCAL PACK (~/.config/yolo-jail/local, roadmap.md §6a-2) is
// content, never an agent — so `yolo check` must still warn that the jail has no coding agent,
// while also reporting the local pack it did include. Both halves matter: the notice is still
// true, and a pack yolo included without a config line must never be invisible.
func TestSectionPacksWarnsWithOnlyTheLocalPack(t *testing.T) {
	packsFixture(t, `{}`)
	local := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "local", "skills", "mine")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "SKILL.md"),
		[]byte("---\nname: mine\ndescription: d\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.warned == 0 || !strings.Contains(buf.String(), config.NoPacksMessage) {
		t.Errorf("a lone local pack silenced the no-agent notice — it delivers skills and prose, "+
			"not something to run them:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), config.LocalPackName) {
		t.Errorf("the local pack yolo included is not reported at all — a pack with no config "+
			"line is the one that most needs naming:\n%s", buf.String())
	}
}

// A pack whose SOURCE is invisible from here but whose STAGED copy is present is
// working, and check must say so.
//
// The reported symptom: `yolo check` run inside a jail printed
//
//	[FAIL] matt-core: local pack /home/matt/.dotfiles/packs/matt-core is not a directory
//
// for three packs that were functioning normally, staged at /ctx/packs. Every pack
// address in a jail's config names a host path, so this fired for every local pack
// every time — telling the user their working setup was broken while the delivered
// copies sat one directory away.
func TestSectionPacksReportsTheStagedTreeWhenTheSourceIsNotVisible(t *testing.T) {
	// A source path that does not exist, exactly as a host path looks from in-jail.
	missing := filepath.Join(t.TempDir(), "not-here")
	packsFixture(t, `{"packs": ["file://`+missing+`"]}`)

	// The staged tree the launcher would have mounted, named as YOLO_PACK_ROOT.
	root := t.TempDir()
	name := filepath.Base(missing)
	if err := os.MkdirAll(filepath.Join(root, name, "skills", "s"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name, "skills", "s", "SKILL.md"), []byte("---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{Getenv: func(k string) string {
		if k == "YOLO_PACK_ROOT" {
			return root
		}
		return ""
	}}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed != 0 {
		t.Errorf("a staged pack must not be reported as broken:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "staged at") {
		t.Errorf("the pass should say where it was delivered:\n%s", buf.String())
	}
	// The note must still name the unreachable source, or a user debugging a
	// genuinely-missing pack loses the one path that tells them what to fix.
	if !strings.Contains(buf.String(), missing) {
		t.Errorf("the note should still name the host-side source:\n%s", buf.String())
	}
}

// CHECK AND LAUNCH MUST AGREE ABOUT A PACK THAT DOES NOT LOAD
// (docs/reference/pack-system.md#briefing-governance, roadmap row 9).
//
// Every packload.LoadDir problem is fatal at every launch site (run's stagePacks returns on
// the first one). `yolo check` used to keep a pack only when LoadDir returned no problems
// and drop one that had problems WITHOUT PRINTING THEM, so the pack passed check and the
// launch refused it. The fixture is the shape that exposed it: `briefing/AGENTS.md`, a
// repository's own instruction file inside the briefing directory — refused by LoadDir
// itself (OQ-PB2) and by nothing config validation reads, so check's Packs section is the
// only place it can surface before a launch.
//
// Both of check's LoadDir sites are covered, because they are two call sites: the staged
// throwaway tree (a source visible from here) and the delivered tree under YOLO_PACK_ROOT
// (a host-side source seen from inside a jail).
func TestSectionPacksFailsOnALoadProblemTheLaunchRefuses(t *testing.T) {
	writeReservedBriefingPack := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "briefing"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "briefing", "AGENTS.md"),
			[]byte("Repository instructions.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assertRefused := func(t *testing.T, r *reporter, out string) {
		t.Helper()
		if r.failed == 0 {
			t.Fatalf("a pack the launch refuses (briefing/AGENTS.md) passed `yolo check`:\n%s", out)
		}
		for _, want := range []string{"briefing/AGENTS.md", "git mv"} {
			if !strings.Contains(out, want) {
				t.Errorf("the failure must carry LoadDir's own message (%q) so check and the "+
					"launch teach the same fix:\n%s", want, out)
			}
		}
	}

	t.Run("staged here", func(t *testing.T) {
		pack := t.TempDir()
		writeReservedBriefingPack(t, pack)
		packsFixture(t, `{"packs": ["file://`+pack+`"]}`)

		var buf bytes.Buffer
		r := &reporter{w: &buf}
		(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
		assertRefused(t, r, buf.String())
	})

	t.Run("delivered under YOLO_PACK_ROOT", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "not-here")
		packsFixture(t, `{"packs": ["file://`+missing+`"]}`)
		root := t.TempDir()
		writeReservedBriefingPack(t, filepath.Join(root, filepath.Base(missing)))

		var buf bytes.Buffer
		r := &reporter{w: &buf}
		(&Options{Getenv: func(k string) string {
			if k == "YOLO_PACK_ROOT" {
				return root
			}
			return ""
		}}).sectionPacks(r, jsonx.NewOrderedMap())
		assertRefused(t, r, buf.String())
	})
}

// The anti-vacuity control: with NO staged copy, the failure must survive. This is
// what stops the fix above from becoming "never report a missing pack".
func TestSectionPacksStillFailsWhenNothingWasStagedEither(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "not-here")
	packsFixture(t, `{"packs": ["file://`+missing+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{Getenv: func(k string) string {
		if k == "YOLO_PACK_ROOT" {
			return t.TempDir() // exists, but holds no pack of that name
		}
		return ""
	}}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed == 0 {
		t.Errorf("a pack that is neither resolvable nor staged is broken:\n%s", buf.String())
	}
}

// `yolo check` must catch an agent NAME with two owning packs, for the reason the surface
// check above exists: the LAUNCH refuses it (the seventh pre-flight,
// internal/cli/run/packs.go), so a passing check would pass on a config that cannot start a
// jail. docs/reference/agent-briefings.md#oq-ba6, #oq-ba7.
//
// The fixture is the design's own §4.2 example: the shipped `claude` pack, plus a user pack
// declaring `agent: "claude"` on its own briefing destination. Neither declaration is
// individually invalid — only the SET is, which is why nothing below the config layer can see
// it and why this check has to run over the SELECTED packs.
func TestSectionPacksFailsOnDuplicateAgentNameOwner(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "claude-fork")
	if err := os.MkdirAll(pack, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"claude-fork","contributes":[` +
		`{"kind":"briefing","into":".claude-fork/AGENTS.md","agent":"claude"}]}`
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "AGENTS.md"), []byte("Fork prose.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packsFixture(t, `{"packs": ["claude", "file://`+pack+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed == 0 {
		t.Fatalf("an agent name claimed by two packs must FAIL check — the launch refuses it, "+
			"so a passing check would be a lie:\n%s", buf.String())
	}
	for _, want := range []string{"agent name claude", "claude-fork", "more than one owning pack"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("check output missing %q — it has to name the name, the packs, and the "+
				"rule:\n%s", want, buf.String())
		}
	}
}

// The shipped set alone must pass this one too: every agent pack claims its own name through
// both `program` and its briefing's `agent`, so an over-claiming pass would fail here.
func TestSectionPacksShippedSetHasNoAgentNameCollision(t *testing.T) {
	packsFixture(t, `{"packs": ["claude", "copilot", "opencode", "pi", "codex", "agy"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
	if r.failed != 0 {
		t.Errorf("the six shipped packs each own their own name and must not collide:\n%s",
			buf.String())
	}
}

// A pi folder holding none of the names the shipped pi pack's slot expects is a WARNING at
// `yolo check`, over the selected set (docs/reference/pack-system.md PR-D4): the launch still
// delivers and lists it, so check must not fail, and must not be silent either.
func TestSectionPacksWarnsAboutAPiFolderPiCannotLoad(t *testing.T) {
	for _, tc := range []struct {
		entry string
		warns bool
	}{{"exts", true}, {"extensions", false}} {
		pack := filepath.Join(t.TempDir(), "matt")
		if err := os.MkdirAll(filepath.Join(pack, "files", "pi", tc.entry), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pack, "files", "pi", tc.entry, "a.ts"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name":"matt","contributes":[{"kind":"files","agents":["pi"],"from":"files/pi"}]}`
		if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		packsFixture(t, `{"packs": ["pi", "file://`+pack+`"]}`)

		var buf bytes.Buffer
		r := &reporter{w: &buf}
		(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())
		warned := strings.Contains(buf.String(), "unlikely to load")
		if warned != tc.warns || r.failed != 0 {
			t.Errorf("folder holding %q: warned=%v failed=%d, want warned=%v and no failure:\n%s",
				tc.entry, warned, r.failed, tc.warns, buf.String())
		}
	}
}

// Files collision across configured packs must fail `yolo check` (the pre-flight that
// refuses the launch).
func TestSectionPacksFailsOnFilesCollision(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent-pack")
	if err := os.MkdirAll(filepath.Join(parent, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "bin", "status.sh"), []byte("tool-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "pack.json"), []byte(`{"name":"parent-pack","contributes":[{"kind":"files","from":"bin","into":".claude/bin"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	child := filepath.Join(t.TempDir(), "child-pack")
	if err := os.MkdirAll(filepath.Join(child, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "files", "status.sh"), []byte("status-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "pack.json"), []byte(`{"name":"child-pack","contributes":[{"kind":"files","from":"files/status.sh","into":".claude/bin/status.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	packsFixture(t, `{"packs": ["file://`+parent+`", "file://`+child+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed == 0 {
		t.Fatalf("expected yolo check to fail on files collision, but passed:\n%s", buf.String())
	}
	for _, want := range []string{"parent-pack", "child-pack", ".claude/bin", "status.sh"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("failure output missing %q; got:\n%s", want, buf.String())
		}
	}
}

// Directory and nested file contributions in the same directory merge cleanly and pass `yolo check`.
func TestSectionPacksPassesOnDirectoryMerge(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent-pack")
	if err := os.MkdirAll(filepath.Join(parent, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "bin", "tool.sh"), []byte("tool"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "pack.json"), []byte(`{"name":"parent-pack","contributes":[{"kind":"files","from":"bin","into":".claude/bin"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	child := filepath.Join(t.TempDir(), "child-pack")
	if err := os.MkdirAll(filepath.Join(child, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "files", "status.sh"), []byte("status"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "pack.json"), []byte(`{"name":"child-pack","contributes":[{"kind":"files","from":"files/status.sh","into":".claude/bin/status.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	packsFixture(t, `{"packs": ["file://`+parent+`", "file://`+child+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed != 0 {
		t.Fatalf("expected yolo check to pass on directory merge, but failed:\n%s", buf.String())
	}
}

// Sibling files in the same directory must pass `yolo check`.
func TestSectionPacksPassesOnSiblingFiles(t *testing.T) {
	a := t.TempDir()
	if err := os.MkdirAll(filepath.Join(a, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a, "bin", "a.sh"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a, "pack.json"), []byte(`{"name":"pack-a","contributes":[{"kind":"files","from":"bin/a.sh","into":".claude/bin/a.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	b := t.TempDir()
	if err := os.MkdirAll(filepath.Join(b, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "bin", "b.sh"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "pack.json"), []byte(`{"name":"pack-b","contributes":[{"kind":"files","from":"bin/b.sh","into":".claude/bin/b.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	packsFixture(t, `{"packs": ["file://`+a+`", "file://`+b+`"]}`)

	var buf bytes.Buffer
	r := &reporter{w: &buf}
	(&Options{}).sectionPacks(r, jsonx.NewOrderedMap())

	if r.failed != 0 {
		t.Errorf("sibling files must not fail yolo check; got:\n%s", buf.String())
	}
}
