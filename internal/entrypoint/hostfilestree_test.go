package entrypoint

// hostfilestree_test.go pins the host `files` render, whose whole risk is that the kind is
// declared CombineExclusive — "the pack owns this path" — and a naive reading of that in a
// real home means overwriting whatever the user has there.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// filesPack builds a pack declaring one `files` contribution, with the given tree written
// under its root. mode applies to every file, so a test can ship an executable.
func filesPack(t *testing.T, name, from, into string, tree map[string]string, mode os.FileMode) *packload.Pack {
	t.Helper()
	root := t.TempDir()
	for rel, content := range tree {
		full := filepath.Join(root, from, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(full, mode); err != nil {
			t.Fatal(err)
		}
	}
	return &packload.Pack{
		Name: name, Root: root,
		Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{{
			Kind: packdecl.KindFiles, From: from, Into: into,
		}}},
	}
}

func filesReq(t *testing.T) HostFilesRequest {
	t.Helper()
	return HostFilesRequest{
		Manifest:    &hostskills.Manifest{Entries: map[string]string{}},
		ArchiveRoot: hostskills.ArchiveRoot(filepath.Join(t.TempDir(), "archive")),
		Stamp:       "20260802-000000",
	}
}

// The headline: a tree lands, recursively, read-only.
func TestHostFilesTreeRenders(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "matt-core", "tree", ".claude/mine", map[string]string{
		"top.txt":        "top",
		"nested/deep.md": "deep",
	}, 0o644)
	results, err := RenderHostFiles(p, home, filesReq(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("want one result per file, got %+v", results)
	}
	for rel, want := range map[string]string{"top.txt": "top", "nested/deep.md": "deep"} {
		path := filepath.Join(home, ".claude", "mine", filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if string(data) != want {
			t.Errorf("%s = %q, want %q", rel, data, want)
		}
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o444 {
			t.Errorf("%s mode = %o, want 444 (the :ro mount's closest filesystem analogue)",
				rel, fi.Mode().Perm())
		}
	}
}

// F7: a repeated apply against an UNCHANGED destination must archive nothing and say
// `unchanged`. The kind used to ask only whether the path was occupied, so it archived a copy
// of a byte-identical file on every single apply — one timestamped dir per run, forever.
//
// The cost was never disk. `archived to <path>` is the load-bearing safety signal at this
// notch, so firing it when nothing changed trains the reader to skip the one line that should
// stop them. Both negative controls are asserted below, because the easy over-broad fix
// (never archive) silences the real case too.
func TestHostFilesUnchangedDestinationArchivesNothing(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "fp", "bin", ".claude/bin", map[string]string{"t.sh": "v1"}, 0o644)
	req := filesReq(t)
	dest := filepath.Join(home, ".claude", "bin", "t.sh")

	// Apply 1 renders and records ownership, which is what makes apply 2 the case under test.
	if _, err := RenderHostFiles(p, home, req, false); err != nil {
		t.Fatal(err)
	}
	req.Manifest.Record(dest, "fp")

	archiveCount := func() int {
		entries, err := os.ReadDir(string(req.ArchiveRoot))
		if err != nil {
			return 0
		}
		return len(entries)
	}
	before := archiveCount()

	results, err := RenderHostFiles(p, home, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Action != "unchanged" {
		t.Fatalf("an identical destination must report `unchanged`, got %+v", results)
	}
	if got := archiveCount(); got != before {
		t.Errorf("archived %d new entries for an unchanged file; want 0", got-before)
	}

	// NEGATIVE CONTROL 1 — a user edit to a yolo-written file must still be archived, or the
	// fix has traded noise for data loss.
	if err := os.Chmod(dest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("the user edited this"), 0o644); err != nil {
		t.Fatal(err)
	}
	results, err = RenderHostFiles(p, home, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(results[0].Action, "archived to") {
		t.Errorf("a user edit must be archived before being replaced, got %q", results[0].Action)
	}

	// NEGATIVE CONTROL 2 — a changed PACK source must render, not report unchanged.
	p2 := filesPack(t, "fp", "bin", ".claude/bin", map[string]string{"t.sh": "v2"}, 0o644)
	results, err = RenderHostFiles(p2, home, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Action == "unchanged" {
		t.Error("a changed pack source must render, not report unchanged")
	}
	if data, _ := os.ReadFile(dest); string(data) != "v2" {
		t.Errorf("destination = %q, want the pack's new content", data)
	}
}

// F7's UNCONVERGING TWIN, at this call site: the render materializes a symlinked source
// (os.ReadFile follows) and writes the mode as read-only-plus-exec-bit, so a predicate that
// read the source's link TARGET, or its exact permission bits, could never match its own
// output. Both shapes archived a copy of what they had just written, on every apply forever.
//
// This is the same `hostskills.Changed` the skills kinds use — the two kinds share the digest
// deliberately (F7), so the test that they share the FIX belongs here rather than only there.
func TestHostFilesSymlinkedAndExecOnlySourcesConverge(t *testing.T) {
	for _, shape := range []string{"symlink", "exec-0700"} {
		t.Run(shape, func(t *testing.T) {
			home := t.TempDir()
			p := filesPack(t, "fp", "bin", ".claude/bin", map[string]string{"t.sh": "v1"}, 0o700)
			if shape == "symlink" {
				// The dotfile-manager deployment: the pack's file is a link into a repo
				// somewhere else, and only its TARGET has the bytes.
				elsewhere := filepath.Join(t.TempDir(), "t.sh")
				if err := os.WriteFile(elsewhere, []byte("v1"), 0o700); err != nil {
					t.Fatal(err)
				}
				staged := filepath.Join(p.Root, "bin", "t.sh")
				if err := os.Remove(staged); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(elsewhere, staged); err != nil {
					t.Fatal(err)
				}
			}
			req := filesReq(t)
			dest := filepath.Join(home, ".claude", "bin", "t.sh")

			if _, err := RenderHostFiles(p, home, req, false); err != nil {
				t.Fatal(err)
			}
			req.Manifest.Record(dest, "fp")
			if data, err := os.ReadFile(dest); err != nil || string(data) != "v1" {
				t.Fatalf("the render must materialize the source: %q (%v)", data, err)
			}

			results, err := RenderHostFiles(p, home, req, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(results) != 1 || results[0].Action != "unchanged" || results[0].WouldChange {
				t.Errorf("a re-render of the same source must converge, got %+v", results)
			}
		})
	}
}

// THE ownership test. `files` being sole-owned decides which PACK may claim a path; it is
// not a licence over a file the user put there. An occupied path yolo cannot prove it wrote
// is refused BY NAME and left byte-for-byte alone.
func TestHostFilesRefusesUserOwnedPath(t *testing.T) {
	home := t.TempDir()
	dest := filepath.Join(home, ".claude", "mine", "top.txt")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := filesPack(t, "matt-core", "tree", ".claude/mine",
		map[string]string{"top.txt": "FROM PACK"}, 0o644)

	results, err := RenderHostFiles(p, home, filesReq(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !strings.HasPrefix(results[0].Action, "refused") {
		t.Fatalf("want a refusal for the user's file, got %+v", results)
	}
	data, _ := os.ReadFile(dest)
	if string(data) != "MINE" {
		t.Errorf("the user's file was overwritten: %q", data)
	}
}

// Per-FILE, not per-tree: a tree where the user owns ONE path must still deliver the others.
// A whole-tree verdict would either refuse everything over one file or clobber that one.
func TestHostFilesRefusalIsPerFile(t *testing.T) {
	home := t.TempDir()
	mine := filepath.Join(home, ".claude", "mine", "b.txt")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := filesPack(t, "matt-core", "tree", ".claude/mine", map[string]string{
		"a.txt": "pack a", "b.txt": "pack b", "c.txt": "pack c",
	}, 0o644)

	results, err := RenderHostFiles(p, home, filesReq(t), false)
	if err != nil {
		t.Fatal(err)
	}
	var refused, rendered int
	for _, r := range results {
		if strings.HasPrefix(r.Action, "refused") {
			refused++
		} else {
			rendered++
		}
	}
	if refused != 1 || rendered != 2 {
		t.Errorf("want 1 refused + 2 rendered, got %d/%d: %+v", refused, rendered, results)
	}
	if data, _ := os.ReadFile(mine); string(data) != "MINE" {
		t.Errorf("the user's file was overwritten: %q", data)
	}
	for _, rel := range []string{"a.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(home, ".claude", "mine", rel)); err != nil {
			t.Errorf("%s should still have been delivered: %v", rel, err)
		}
	}
}

// The fzf case: an executable in the pack arrives executable, at 0o555. The consumer's
// allow_exec opt-in was already enforced when the tree was staged, so honoring the bit here
// needs no second gate — and refusing it would make the script undeliverable again.
func TestHostFilesCarriesExecBitFromPack(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "claude-fzf", "files", ".claude",
		map[string]string{"file-suggestion.sh": "#!/bin/sh\nfd | fzf\n"}, 0o755)

	if _, err := RenderHostFiles(p, home, filesReq(t), false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(home, ".claude", "file-suggestion.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o555 {
		t.Errorf("mode = %o, want 555 — an executable the pack ships must arrive runnable, "+
			"or the agent configured to run it gets EACCES", fi.Mode().Perm())
	}
}

// Idempotence: a second assert produces identical content and does not trip its own
// read-only mode (a 0o444 file cannot be reopened for writing by a non-root user, which is
// exactly the bug the host_files readonly path had to solve).
func TestHostFilesIsIdempotent(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "matt-core", "tree", ".claude/mine",
		map[string]string{"a.txt": "content"}, 0o644)
	req := filesReq(t)

	if _, err := RenderHostFiles(p, home, req, false); err != nil {
		t.Fatal(err)
	}
	results, err := RenderHostFiles(p, home, req, false)
	if err != nil {
		t.Fatalf("second assert must not fail on its own read-only mode: %v", err)
	}
	for _, r := range results {
		if strings.HasPrefix(r.Action, "refused") {
			t.Errorf("second assert refused its OWN output: %+v", r)
		}
	}
	data, _ := os.ReadFile(filepath.Join(home, ".claude", "mine", "a.txt"))
	if string(data) != "content" {
		t.Errorf("content drifted across applies: %q", data)
	}
}

// A single-FILE source means `into` names the file itself — the same meaning the jail gives
// it, so one pack.json cannot deliver to two different paths depending on the notch.
func TestHostFilesSingleFileIntoNamesTheFile(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "matt-core", "one.txt", ".claude/renamed.txt",
		map[string]string{}, 0o644)
	// filesPack writes nothing for an empty tree, so create the single-file source directly.
	if err := os.WriteFile(filepath.Join(p.Root, "one.txt"), []byte("solo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderHostFiles(p, home, filesReq(t), false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "renamed.txt"))
	if err != nil {
		t.Fatalf("`into` must name the destination FILE for a single-file source: %v", err)
	}
	if string(data) != "solo" {
		t.Errorf("content = %q, want %q", data, "solo")
	}
}

// Observe writes nothing while still reporting what it would do.
func TestHostFilesObserveWritesNothing(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "matt-core", "tree", ".claude/mine",
		map[string]string{"a.txt": "x"}, 0o644)
	results, err := RenderHostFiles(p, home, filesReq(t), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Action != "would render" {
		t.Fatalf("observe should report a would-render, got %+v", results)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "mine")); !os.IsNotExist(err) {
		t.Error("observe wrote to the home")
	}
}

// A missing source is a pack-authoring problem (a typo'd `from`, an only/exclude filter that
// removed the tree), reported by name rather than failing the whole apply — and never a
// silent skip, which is the failure mode this body of work exists to remove.
func TestHostFilesMissingSourceIsReported(t *testing.T) {
	home := t.TempDir()
	p := filesPack(t, "matt-core", "tree", ".claude/mine", map[string]string{}, 0o644)
	// No tree was written (empty map), so the source path does not exist.
	results, err := RenderHostFiles(p, home, filesReq(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !strings.Contains(results[0].Action, "source is missing") {
		t.Fatalf("a missing source must be reported by name, got %+v", results)
	}
}

// Regression test: RenderHostFiles / renderOneHostFile must read each source and destination
// file from disk at most once across provenance classification, unchanged check, digest
// backfill, and write steps.
func TestRenderHostFilesAvoidsRedundantDiskReads(t *testing.T) {
	origSrc := readHostFileSource
	origDest := readHostFileDest
	var srcReads, destReads int
	readHostFileSource = func(path string) ([]byte, os.FileInfo, error) {
		srcReads++
		return origSrc(path)
	}
	readHostFileDest = func(path string) ([]byte, error) {
		destReads++
		return origDest(path)
	}
	t.Cleanup(func() {
		readHostFileSource = origSrc
		readHostFileDest = origDest
	})

	olderBytes := []byte("# marker: 1\nold\n")
	v2Bytes := []byte("# marker: 2\ncurrent\n")
	v3Bytes := []byte("# marker: 3\nupdated\n")

	makeProvPack := func(t *testing.T, content []byte, marker int) *packload.Pack {
		t.Helper()
		p := filesPack(t, "prov-pack", "tree", ".claude/prov", map[string]string{
			"hook.sh": string(content),
		}, 0o755)
		provJSON := `{"upstream":"upstream-tool","marker_key":"# marker:","files":{"tree/hook.sh":{"marker":` +
			string(rune('0'+marker)) + `,"pristine_older":{"` + bytesDigest(olderBytes) + `":"v1"}}}}`
		if err := os.WriteFile(filepath.Join(p.Root, "prov.json"), []byte(provJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		p.Decl.Contributes[0].Provenance = "prov.json"
		return p
	}

	t.Run("owned with provenance unchanged and digest backfill reads each side once", func(t *testing.T) {
		home := t.TempDir()
		p := makeProvPack(t, v2Bytes, 2)
		req := filesReq(t)
		dest := filepath.Join(home, ".claude", "prov", "hook.sh")
		if _, err := RenderHostFiles(p, home, req, false); err != nil {
			t.Fatal(err)
		}
		delete(req.Manifest.Digests, dest)

		srcReads, destReads = 0, 0
		results, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || results[0].Action != "unchanged" {
			t.Fatalf("got %+v, want unchanged", results)
		}
		if _, has := req.Manifest.Digest(dest); !has {
			t.Error("expected unchanged pass to backfill digest")
		}
		if srcReads != 1 || destReads != 1 {
			t.Errorf("reads = (src %d, dest %d), want (1, 1)", srcReads, destReads)
		}
	})

	t.Run("owned with provenance changed reads each side once", func(t *testing.T) {
		home := t.TempDir()
		p := makeProvPack(t, v2Bytes, 2)
		req := filesReq(t)
		dest := filepath.Join(home, ".claude", "prov", "hook.sh")
		if _, err := RenderHostFiles(p, home, req, false); err != nil {
			t.Fatal(err)
		}
		// Upgrade the pack to v3 while dest still holds v2.
		p2 := makeProvPack(t, v3Bytes, 3)

		srcReads, destReads = 0, 0
		results, err := RenderHostFiles(p2, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || !results[0].WouldChange {
			t.Fatalf("got %+v, want changed render", results)
		}
		got, err := os.ReadFile(dest)
		if err != nil || string(got) != string(v3Bytes) {
			t.Fatalf("dest content = %q (err=%v), want %q", got, err, v3Bytes)
		}
		if srcReads != 1 || destReads != 1 {
			t.Errorf("reads = (src %d, dest %d), want (1, 1)", srcReads, destReads)
		}
	})

	t.Run("unowned pristine older with provenance reads each side once", func(t *testing.T) {
		home := t.TempDir()
		p := makeProvPack(t, v2Bytes, 2)
		req := filesReq(t)
		dest := filepath.Join(home, ".claude", "prov", "hook.sh")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, olderBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		srcReads, destReads = 0, 0
		results, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || !strings.HasPrefix(results[0].Action, "replaced") {
			t.Fatalf("got %+v, want replaced", results)
		}
		if srcReads != 1 || destReads != 1 {
			t.Errorf("reads = (src %d, dest %d), want (1, 1)", srcReads, destReads)
		}
	})

	t.Run("owned without provenance changed reads each side once", func(t *testing.T) {
		home := t.TempDir()
		p := filesPack(t, "plain-pack", "tree", ".claude/plain", map[string]string{
			"a.txt": "v1",
		}, 0o644)
		req := filesReq(t)
		if _, err := RenderHostFiles(p, home, req, false); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Root, "tree", "a.txt"), []byte("v2"), 0o644); err != nil {
			t.Fatal(err)
		}

		srcReads, destReads = 0, 0
		results, err := RenderHostFiles(p, home, req, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || !results[0].WouldChange {
			t.Fatalf("got %+v, want changed render", results)
		}
		if srcReads != 1 || destReads != 1 {
			t.Errorf("reads = (src %d, dest %d), want (1, 1)", srcReads, destReads)
		}
	})

	t.Run("absent destination in observe reads neither side", func(t *testing.T) {
		home := t.TempDir()
		p := filesPack(t, "obs-pack", "tree", ".claude/obs", map[string]string{
			"a.txt": "v1",
		}, 0o644)
		srcReads, destReads = 0, 0
		results, err := RenderHostFiles(p, home, filesReq(t), true)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || results[0].Action != "would render" {
			t.Fatalf("got %+v, want would render", results)
		}
		if srcReads != 0 || destReads != 0 {
			t.Errorf("reads = (src %d, dest %d), want (0, 0)", srcReads, destReads)
		}
	})
}
