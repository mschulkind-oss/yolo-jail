package run

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// filesMounts extracts the -v pairs a `files` contribution produced. It matches on the
// destination shape rather than the source, because the source is a t.TempDir() path the
// caller cannot predict.
func filesMounts(argv []string, destRel string) []string {
	var out []string
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-v" && strings.HasSuffix(argv[i+1], ":/home/agent/"+destRel+":ro") {
			out = append(out, argv[i+1])
		}
	}
	return out
}

// filesPack writes a pack tree with one `files` contribution and loads it the way a run
// does. contents maps a path under the `from` dir to its bytes; an EMPTY map makes the
// `from` path a single FILE instead of a directory (the Apple Container case).
func filesPack(t *testing.T, name, from, into string, contents map[string]string) *packload.Pack {
	t.Helper()
	root := evalTempDir(t)
	if len(contents) == 0 {
		// MkdirAll first: a `files` `from` may name a file NESTED in the pack
		// ("files/models.json" on the host this was measured from), not only one at the root.
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, from)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, from), []byte("single-file tree\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		for rel, body := range contents {
			full := filepath.Join(root, from, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	manifest := `{"name":"` + name + `","contributes":[` +
		`{"kind":"files","from":"` + from + `","into":"` + into + `"}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, name)
	if len(problems) != 0 {
		t.Fatalf("loading the %s fixture pack: %v", name, problems)
	}
	return p
}

func workspaceFilesPack(t *testing.T, name, from, into, state string) *packload.Pack {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, from)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, from), []byte("extension body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"` + name + `","contributes":[` +
		`{"kind":"files","from":"` + from + `","into":"` + into + `"},` +
		`{"kind":"state","at":"` + state + `","scope":"workspace"}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, name)
	if len(problems) != 0 {
		t.Fatalf("loading the %s fixture pack: %v", name, problems)
	}
	return p
}

func TestDroppedPackFileMountpointIsRetiredFromWorkspaceOverlay(t *testing.T) {
	wsState := filepath.Join(t.TempDir(), ".yolo", "home")
	if err := os.MkdirAll(wsState, 0o755); err != nil {
		t.Fatal(err)
	}
	p := workspaceFilesPack(t, "pi-extension", "extension.ts",
		".pi/agent/extensions/thinking-preview.ts", ".pi")
	target := filepath.Join(wsState, "pi", "agent", "extensions", "thinking-preview.ts")

	preparePackFiles([]*packload.Pack{p}, nil, wsState, "podman")
	if !fileIsEmptyRegular(target) {
		t.Fatalf("workspace mountpoint was not provisioned as an empty file: %s", target)
	}
	manifest := filepath.Join(filepath.Dir(wsState), packFilesMountpointManifestName)
	if !isFile(manifest) {
		t.Fatalf("workspace mountpoint ownership was not recorded: %s", manifest)
	}

	preparePackFiles(nil, nil, wsState, "podman")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("dropped contribution left its mountpoint behind: %v", err)
	}
	retired := loadPackFilesMountpointManifest(manifest)
	if retired.Version != packFilesMountpointManifestVersion || len(retired.Entries) != 0 {
		t.Fatalf("post-retirement manifest = %+v, want only the completed migration marker", retired)
	}
}

func TestDroppedPackFileMountpointPreservesUserReplacement(t *testing.T) {
	wsState := filepath.Join(t.TempDir(), ".yolo", "home")
	if err := os.MkdirAll(wsState, 0o755); err != nil {
		t.Fatal(err)
	}
	p := workspaceFilesPack(t, "pi-extension", "extension.ts",
		".pi/agent/extensions/thinking-preview.ts", ".pi")
	target := filepath.Join(wsState, "pi", "agent", "extensions", "thinking-preview.ts")
	preparePackFiles([]*packload.Pack{p}, nil, wsState, "podman")
	if err := os.WriteFile(target, []byte("user replacement\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	preparePackFiles(nil, nil, wsState, "podman")
	body, err := os.ReadFile(target)
	if err != nil || string(body) != "user replacement\n" {
		t.Fatalf("retirement changed a user replacement: body=%q err=%v", body, err)
	}
}

func TestOldRuntimeCreatedEmptyFileIsAdoptedAndLaterRetired(t *testing.T) {
	wsState := filepath.Join(t.TempDir(), ".yolo", "home")
	target := filepath.Join(wsState, "pi", "agent", "extensions", "yolo-openai-auth.js")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p := workspaceFilesPack(t, "pi", "extension.js",
		".pi/agent/extensions/yolo-openai-auth.js", ".pi")

	preparePackFiles([]*packload.Pack{p}, nil, wsState, "podman")
	preparePackFiles(nil, nil, wsState, "podman")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("pre-manifest runtime scaffold was not adopted and retired: %v", err)
	}
}

func TestPreLedgerDroppedSiblingIsArchivedOnce(t *testing.T) {
	wsState := filepath.Join(t.TempDir(), ".yolo", "home")
	managed := filepath.Join(wsState, "pi", "agent", "extensions", "yolo-openai-auth.js")
	orphan := filepath.Join(wsState, "pi", "agent", "extensions", "thinking-preview.ts")
	if err := os.MkdirAll(filepath.Dir(managed), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{managed, orphan} {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// This is the ledger written by 8a4029f3: it records the still-active target but
	// predates the one-time sibling migration, so it has no version field.
	manifest := filepath.Join(filepath.Dir(wsState), packFilesMountpointManifestName)
	if err := os.WriteFile(manifest, []byte(`{"entries":{"pi/agent/extensions/yolo-openai-auth.js":{"kind":"file"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := workspaceFilesPack(t, "pi", "extension.js",
		".pi/agent/extensions/yolo-openai-auth.js", ".pi")

	archived := preparePackFiles([]*packload.Pack{p}, nil, wsState, "podman")
	if len(archived) != 1 {
		t.Fatalf("archived = %v, want the one legacy orphan", archived)
	}
	if _, err := os.Lstat(orphan); !os.IsNotExist(err) {
		t.Fatalf("legacy orphan still occupies the live extension path: %v", err)
	}
	if body, err := os.ReadFile(archived[0]); err != nil || len(body) != 0 {
		t.Fatalf("archived orphan is not recoverable: body=%q err=%v", body, err)
	}
	if !fileIsEmptyRegular(managed) {
		t.Fatal("the currently claimed mountpoint was archived with its stale sibling")
	}

	// The version marker makes this a migration, not a standing policy that removes any
	// empty file a user later creates beside an extension yolo manages.
	userEmpty := filepath.Join(filepath.Dir(managed), "user-empty.ts")
	if err := os.WriteFile(userEmpty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if again := preparePackFiles([]*packload.Pack{p}, nil, wsState, "podman"); len(again) != 0 {
		t.Fatalf("legacy migration ran twice and archived new user content: %v", again)
	}
	if !fileIsEmptyRegular(userEmpty) {
		t.Fatal("a post-migration user-created empty file was removed")
	}
}

func TestAppleContainerSnapshotIsRetiredOnlyWhileUnchanged(t *testing.T) {
	wsState := filepath.Join(t.TempDir(), ".yolo", "home")
	if err := os.MkdirAll(wsState, 0o755); err != nil {
		t.Fatal(err)
	}
	p := workspaceFilesPack(t, "pi-extension", "extension.ts",
		".pi/agent/extensions/thinking-preview.ts", ".pi")
	targetRel := filepath.Join(".pi", "agent", "extensions", "thinking-preview.ts")
	target := filepath.Join(wsState, targetRel)

	preparePackFiles([]*packload.Pack{p}, nil, wsState, "container")
	acMaterialize(filepath.Join(p.Root, "extension.ts"), targetRel, wsState)
	preparePackFiles(nil, nil, wsState, "container")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("unchanged Apple Container snapshot was not retired: %v", err)
	}
}

// TestAssemblePackFilesMount is the regression for plan finding N1: `files` shipped
// INERT. It passed `pack lint`, printed a footprint claim ("read-only tree"), was refused
// by name at the host — and was silently dropped in a jail, because assemble.go switched
// on KindSkills and KindBriefing and never on KindFiles. This asserts the bind the
// footprint and the host refusal string both already promised.
func TestAssemblePackFilesMount(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)

	pack := filesPack(t, "fkdir", "files", ".claude/fkdir", map[string]string{
		"file-suggestion.sh": "#!/bin/sh\nfd .\n",
	})
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.packs = append(in.packs, pack)

	got := filesMounts(o.assembleRunCmd(in), ".claude/fkdir")
	want := []string{filepath.Join(pack.Root, "files") + ":/home/agent/.claude/fkdir:ro"}
	if !slices.Equal(got, want) {
		t.Errorf("`files` mounts = %v, want %v", got, want)
	}
}

// AN ADDRESSED files TREE LANDS AT <slot>/<pack>, and the SLOT itself makes no mount. That is the
// shape pi-pack-extensions.md §3 settled: the destination carries no content, so the slot root is
// never a bind mount and no tree nests inside another mount.
func TestPackFilesTargetsResolvesAddressedSlot(t *testing.T) {
	slotRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(slotRoot, "pack.json"),
		[]byte(`{"name":"pi","contributes":[{"kind":"files","agent":"pi","into":".pi/agent/extensions"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pi, probs := packload.LoadDir(slotRoot, "pi")
	if len(probs) != 0 {
		t.Fatalf("loading the slot fixture: %v", probs)
	}

	contentRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(contentRoot, "pi-extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contentRoot, "pi-extensions", "compact-tools.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contentRoot, "pack.json"),
		[]byte(`{"name":"matt","contributes":[{"kind":"files","agents":["pi"],"from":"pi-extensions"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	content, probs := packload.LoadDir(contentRoot, "matt")
	if len(probs) != 0 {
		t.Fatalf("loading the content fixture: %v", probs)
	}

	var got []string
	for _, tg := range packFilesTargets([]*packload.Pack{pi, content}, nil) {
		got = append(got, tg.Dest)
	}
	want := []string{filepath.Join(".pi/agent/extensions", "matt")}
	if !slices.Equal(got, want) {
		t.Errorf("files destinations = %v, want %v — the slot makes no mount, and the addressed tree lands at <slot>/<pack>", got, want)
	}
}

// TestAssemblePackFilesNoneMatchesGolden pins the no-`files` case against the frozen
// argv: delivering the kind must be a pure no-op for every pack that does not declare it
// (none of the six shipped packs does).
func TestAssemblePackFilesNoneMatchesGolden(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)

	got := o.assembleRunCmd(relocationInput(t, "podman", "/ws/.yolo/home", nil))
	if !slices.Equal(got, podmanLinuxGolden(home)) {
		t.Errorf("argv drifted from the golden with no `files` contribution:\ngot:  %v\nwant: %v",
			got, podmanLinuxGolden(home))
	}
}

// TestAssemblePackFilesAbsentSourceWarns: an `only`/`exclude` filter (or a wrong `from`)
// can leave nothing staged at the declared path. Mounting a missing source kills the
// whole container with a bare "statfs …: no such file or directory", so the launch skips
// it — but LOUDLY. A silent skip here would just reinstate the bug this phase fixes.
func TestAssemblePackFilesAbsentSourceWarns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)
	var buf strings.Builder
	o.Stderr = &buf

	// A pack whose `from` names a path its tree does not carry.
	root := t.TempDir()
	manifest := `{"name":"ghost","contributes":[{"kind":"files","from":"files","into":".ghost"}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, "ghost")
	if len(problems) != 0 {
		t.Fatalf("loading the ghost pack: %v", problems)
	}
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.packs = append(in.packs, p)

	got := o.assembleRunCmd(in)
	if mounts := filesMounts(got, ".ghost"); mounts != nil {
		t.Errorf("an absent `files` source must not be mounted (podman would abort the "+
			"container on a missing bind source), got %v", mounts)
	}
	warning := buf.String()
	for _, want := range []string{"ghost", ".ghost", "not in the pack", "yolo pack lint"} {
		if !strings.Contains(warning, want) {
			t.Errorf("skip warning missing %q; got:\n%s", want, warning)
		}
	}
}

// TestAssemblePackFilesSingleFileMaterializesOnAppleContainer is the AC half of the
// same-class bug the rest of this work fixes: Apple Container cannot bind-mount a single
// FILE (apple/container#1089), which is why yolo-user-env.sh and every briefing route
// through acMaterialize. A `files` contribution naming one file has to take the same
// road, or it silently vanishes on that backend.
func TestAssemblePackFilesSingleFileMaterializesOnAppleContainer(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions(ws, home)
	o.IsMacOS, o.IsLinux = true, false

	wsState := filepath.Join(ws, ".yolo", "home")
	if err := os.MkdirAll(wsState, 0o755); err != nil {
		t.Fatal(err)
	}
	// nil contents → `from` is a single file, not a dir.
	pack := filesPack(t, "onefile", "file-suggestion.sh", ".claude/file-suggestion.sh", nil)
	in := relocationInput(t, "container", wsState, nil)
	in.packs = append(in.packs, pack)

	got := o.assembleRunCmd(in)

	// Materialized under ws_state (which AC mounts wholesale at /home/agent).
	materialized := filepath.Join(wsState, ".claude", "file-suggestion.sh")
	if b, err := os.ReadFile(materialized); err != nil || string(b) != "single-file tree\n" {
		t.Errorf("single-file `files` not materialized into ws_state: err=%v content=%q",
			err, string(b))
	}
	// And NOT single-file-mounted — that is the AC bug being avoided.
	if mounts := filesMounts(got, ".claude/file-suggestion.sh"); mounts != nil {
		t.Errorf("AC path must NOT single-file-mount a `files` contribution: %v", mounts)
	}
}

// TestAssemblePackFilesSingleFileMountsOnPodman is the other side of the AC split: podman
// binds a single file fine, so it must still get a real mount rather than a copy (a copy
// would silently stop tracking edits to the pack's tree).
func TestAssemblePackFilesSingleFileMountsOnPodman(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)

	pack := filesPack(t, "onefile", "file-suggestion.sh", ".claude/file-suggestion.sh", nil)
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.packs = append(in.packs, pack)

	got := filesMounts(o.assembleRunCmd(in), ".claude/file-suggestion.sh")
	want := []string{filepath.Join(pack.Root, "file-suggestion.sh") +
		":/home/agent/.claude/file-suggestion.sh:ro"}
	if !slices.Equal(got, want) {
		t.Errorf("single-file `files` mount = %v, want %v", got, want)
	}
}

// TestPackFilesCollisionNamesBothPacks is plan item 6.2: the assembler emits one bind per
// contribution with NO dedup by destination, so two packs sharing an `into` reach podman
// as "duplicate mount destination" — a boot failure naming neither pack. `files` is
// CombineExclusive, so a second claimant is already a footprint violation; it must be a
// pre-flight error, with BOTH pack names in it.
// Distinct files inside a directory merge cleanly across packs.
func TestPackFilesDirectoryMergePasses(t *testing.T) {
	a := filesPack(t, "alpha", "files", ".shared/tree", map[string]string{"a.txt": "a\n"})
	b := filesPack(t, "beta", "files", ".shared/tree", map[string]string{"b.txt": "b\n"})

	conflicts := packDestConflicts([]*packload.Pack{a, b}, packdecl.KindFiles)
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts for clean directory merge: %v", conflicts)
	}
}

// True file collisions across packs delivering different content for the same file must be refused.
func TestPackFilesCollisionNamesBothPacks(t *testing.T) {
	a := filesPack(t, "alpha", "files", ".shared/tree", map[string]string{"data.txt": "a\n"})
	b := filesPack(t, "beta", "files", ".shared/tree", map[string]string{"data.txt": "b\n"})

	conflicts := packDestConflicts([]*packload.Pack{a, b}, packdecl.KindFiles)
	if len(conflicts) != 1 {
		t.Fatalf("want exactly one conflict for conflicting file, got %d: %v",
			len(conflicts), conflicts)
	}
	msg := conflicts[0]
	for _, want := range []string{"alpha", "beta", ".shared/tree", "data.txt"} {
		if !strings.Contains(msg, want) {
			t.Errorf("conflict message missing %q; got:\n%s", want, msg)
		}
	}
}

// Identical file contents across packs sharing a path deduplicate without conflict.
func TestPackFilesIdenticalContentDeduplicates(t *testing.T) {
	a := filesPack(t, "alpha", "files", ".shared/tree", map[string]string{"same.txt": "identical\n"})
	b := filesPack(t, "beta", "files", ".shared/tree", map[string]string{"same.txt": "identical\n"})

	conflicts := packDestConflicts([]*packload.Pack{a, b}, packdecl.KindFiles)
	if len(conflicts) != 0 {
		t.Fatalf("identical files must deduplicate without conflict; got: %v", conflicts)
	}
}

// A single pack delivering different content for the same path across multiple contributions
// must be reported naming that pack without inventing a second pack.
func TestPackFilesCollisionWithinOnePack(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "one"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "one", "tool.sh"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "two"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "two", "tool.sh"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"selfish","contributes":[` +
		`{"kind":"files","from":"one","into":".dup"},` +
		`{"kind":"files","from":"two","into":".dup"}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, "selfish")
	if len(problems) != 0 {
		t.Fatalf("loading the selfish pack: %v", problems)
	}

	conflicts := packDestConflicts([]*packload.Pack{p}, packdecl.KindFiles)
	if len(conflicts) != 1 {
		t.Fatalf("want one conflict, got %d: %v", len(conflicts), conflicts)
	}
	if !strings.Contains(conflicts[0], "selfish") || strings.Contains(conflicts[0], "packs ") {
		t.Errorf("a one-pack self-collision must name that pack without implying a second; got:\n%s",
			conflicts[0])
	}
	for _, want := range []string{"selfish", ".dup", "tool.sh"} {
		if !strings.Contains(conflicts[0], want) {
			t.Errorf("conflict message missing %q; got:\n%s", want, conflicts[0])
		}
	}
}

// Distinct `into` paths must NOT collide — the check has to stay narrow enough that two
// packs each owning their own tree is the ordinary case.
func TestPackFilesDistinctDestsDoNotCollide(t *testing.T) {
	a := filesPack(t, "alpha", "files", ".alpha/tree", map[string]string{"a.txt": "a\n"})
	b := filesPack(t, "beta", "files", ".beta/tree", map[string]string{"b.txt": "b\n"})

	if conflicts := packDestConflicts([]*packload.Pack{a, b}, packdecl.KindFiles); len(conflicts) != 0 {
		t.Errorf("distinct `into` paths must not collide, got: %v", conflicts)
	}
}

// Merging a directory and nested files across packs must merge into a single mount with all files.
func TestPackFilesDirectoryAndFileMerge(t *testing.T) {
	parent := filesPack(t, "claude-fzf", "bin", ".claude/bin", map[string]string{"file-suggestion.sh": "x\n"})
	child := filesPack(t, "matt", "files", ".claude/bin/statusline.sh", nil)

	conflicts := packDestConflicts([]*packload.Pack{parent, child}, packdecl.KindFiles)
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts for directory and nested file merge: %v", conflicts)
	}

	// Verify skeleton and assembly
	dirs, files := packFilesSkeletonEntries([]*packload.Pack{parent, child}, nil)
	if !slices.Contains(dirs, ".claude/bin") {
		t.Errorf("dirs %v missing .claude/bin", dirs)
	}
	if slices.Contains(files, ".claude/bin/statusline.sh") {
		t.Errorf("files %v should not contain nested statusline.sh", files)
	}

	// Assembly produces exactly one mount for .claude/bin
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.agentsPath = t.TempDir()
	in.packs = append(in.packs, parent, child)
	mounts := filesMounts(o.assembleRunCmd(in), ".claude/bin")
	if len(mounts) != 1 {
		t.Fatalf("want 1 mount for .claude/bin, got %d: %v", len(mounts), mounts)
	}
	nestedMounts := filesMounts(o.assembleRunCmd(in), ".claude/bin/statusline.sh")
	if len(nestedMounts) != 0 {
		t.Fatalf("expected 0 mounts for nested statusline.sh, got %v", nestedMounts)
	}
	// Check content of staged dir
	stagedDir := filepath.Join(in.agentsPath, "files-.claude~1bin")
	if !isFile(filepath.Join(stagedDir, "file-suggestion.sh")) {
		t.Errorf("staged dir missing file-suggestion.sh")
	}
	if !isFile(filepath.Join(stagedDir, "statusline.sh")) {
		t.Errorf("staged dir missing statusline.sh")
	}
}

// Nesting inside a regular file destination must fail.
func TestPackFilesNestingInsideFileFails(t *testing.T) {
	parent := filesPack(t, "parent", "files/tool.sh", ".claude/bin/tool.sh", nil)
	child := filesPack(t, "child", "files/sub.sh", ".claude/bin/tool.sh/nested.sh", nil)

	conflicts := packDestConflicts([]*packload.Pack{parent, child}, packdecl.KindFiles)
	if len(conflicts) != 1 {
		t.Fatalf("want 1 conflict for nesting inside file, got %d: %v", len(conflicts), conflicts)
	}
	for _, want := range []string{"parent", "child", ".claude/bin/tool.sh", ".claude/bin/tool.sh/nested.sh", "another file inside that path"} {
		if !strings.Contains(conflicts[0], want) {
			t.Errorf("conflict message missing %q; got:\n%s", want, conflicts[0])
		}
	}
}

// A single pack declaring both a directory and a path inside it merges cleanly.
func TestPackFilesNestedDestinationsWithinOnePack(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "tool.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"greedy","contributes":[` +
		`{"kind":"files","from":"bin","into":".tools"},` +
		`{"kind":"files","from":"bin/tool.sh","into":".tools/nested.sh"}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, "greedy")
	if len(problems) != 0 {
		t.Fatalf("loading greedy pack: %v", problems)
	}

	conflicts := packDestConflicts([]*packload.Pack{p}, packdecl.KindFiles)
	if len(conflicts) != 0 {
		t.Fatalf("nested under directory should merge cleanly; got: %v", conflicts)
	}

	// But nesting under a single file must fail
	root2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root2, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root2, "bin", "tool.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest2 := `{"name":"greedy2","contributes":[` +
		`{"kind":"files","from":"bin/tool.sh","into":".tools/tool.sh"},` +
		`{"kind":"files","from":"bin/tool.sh","into":".tools/tool.sh/nested.sh"}]}`
	if err := os.WriteFile(filepath.Join(root2, "pack.json"), []byte(manifest2), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, problems := packload.LoadDir(root2, "greedy2")
	if len(problems) != 0 {
		t.Fatalf("loading greedy2 pack: %v", problems)
	}
	conflicts2 := packDestConflicts([]*packload.Pack{p2}, packdecl.KindFiles)
	if len(conflicts2) != 1 {
		t.Fatalf("want 1 conflict for nesting inside file, got %d: %v", len(conflicts2), conflicts2)
	}
	if !strings.Contains(conflicts2[0], "greedy2") || !strings.Contains(conflicts2[0], "another file inside that path") {
		t.Errorf("conflict message missing expected content; got:\n%s", conflicts2[0])
	}
}

// Two sibling files inside the same directory must NOT collide.
func TestPackFilesSiblingFilesDoNotCollide(t *testing.T) {
	a := filesPack(t, "fzf", "bin/fzf.sh", ".claude/bin/fzf.sh", nil)
	b := filesPack(t, "statusline", "statusline.sh", ".claude/bin/statusline.sh", nil)

	if conflicts := packDestConflicts([]*packload.Pack{a, b}, packdecl.KindFiles); len(conflicts) != 0 {
		t.Errorf("sibling files inside the same directory must not collide; got: %v", conflicts)
	}
}

// The check is keyed on a KIND so it can be reused, and it must NOT be silently applied to
// skills: two `skills` contributions sharing an `into` is the same podman failure but a
// DIFFERENT bug (skills are a designed merge, so the fix is mount dedup, not a collision
// error). Deliberately out of scope — plan OQ-C. This pins the scope so a later reader
// does not "helpfully" widen the caller and turn a legal merge into a launch failure.
func TestPackDestConflictsIsNotWiredForSkills(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude", "copilot"]`)

	o := &Options{Workspace: t.TempDir()}
	_, loaded, _, err := o.stagePacks("yolo-test-files-scope")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}
	// Both packs declare a `skills` contribution (at different `into` paths today). Assert
	// the KIND-keyed helper still finds nothing for files — i.e. no shipped pack trips the
	// new pre-flight — while making it explicit that skills is not routed through it.
	if conflicts := packDestConflicts(loaded, packdecl.KindFiles); len(conflicts) != 0 {
		t.Errorf("no shipped pack declares `files`, so the pre-flight must be silent; got: %v",
			conflicts)
	}
}

// TestStagePacksRefusesFilesCollision verifies that two packs delivering different content
// for the same file in a shared tree fail pre-flight.
func TestStagePacksRefusesFilesCollision(t *testing.T) {
	home := packHome(t)

	var dirs []string
	for _, name := range []string{"alpha", "beta"} {
		root := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Join(root, "files"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "files", "common.txt"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name":"` + name + `","contributes":[` +
			`{"kind":"files","from":"files","into":".shared/tree"}]}`
		if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, root)
	}
	writeUserPacks(t, home,
		`["file://`+dirs[0]+`", "file://`+dirs[1]+`"]`)

	o := &Options{Workspace: t.TempDir()}
	_, _, _, err := o.stagePacks("yolo-test-files-collide")
	if err == nil {
		t.Fatal("two packs delivering different content for the same file must fail launch pre-flight")
	}
	for _, want := range []string{"alpha", "beta", ".shared/tree", "common.txt"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("stagePacks error missing %q; got: %v", want, err)
		}
	}
}

// Nested files inside a regular file destination must fail launch pre-flight before podman is invoked.
func TestStagePacksRefusesNestedFilesCollision(t *testing.T) {
	home := packHome(t)

	parentDir := filepath.Join(t.TempDir(), "parent")
	if err := os.MkdirAll(filepath.Join(parentDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, "bin", "tool.sh"), []byte("parent"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, "pack.json"), []byte(`{"name":"parent","contributes":[{"kind":"files","from":"bin/tool.sh","into":".claude/bin/tool.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	childDir := filepath.Join(t.TempDir(), "child")
	if err := os.MkdirAll(filepath.Join(childDir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "files", "nested.sh"), []byte("child"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "pack.json"), []byte(`{"name":"child","contributes":[{"kind":"files","from":"files/nested.sh","into":".claude/bin/tool.sh/nested.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	writeUserPacks(t, home, `["file://`+parentDir+`", "file://`+childDir+`"]`)

	o := &Options{Workspace: t.TempDir()}
	_, _, _, err := o.stagePacks("yolo-test-nested-files-collide")
	if err == nil {
		t.Fatal("nesting inside a file must fail launch pre-flight before podman is invoked")
	}
	for _, want := range []string{"parent", "child", ".claude/bin/tool.sh", ".claude/bin/tool.sh/nested.sh", "another file inside that path"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("stagePacks error missing %q; got: %v", want, err)
		}
	}
}

// Directory and nested files across packs merge cleanly at launch pre-flight.
func TestStagePacksPassesMergedDirectoryFiles(t *testing.T) {
	home := packHome(t)

	fzfDir := filepath.Join(t.TempDir(), "fzf")
	if err := os.MkdirAll(filepath.Join(fzfDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fzfDir, "bin", "fzf.sh"), []byte("fzf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fzfDir, "pack.json"), []byte(`{"name":"fzf","contributes":[{"kind":"files","from":"bin","into":".claude/bin"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	statusDir := filepath.Join(t.TempDir(), "statusline")
	if err := os.MkdirAll(filepath.Join(statusDir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(statusDir, "files", "statusline.sh"), []byte("status"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(statusDir, "pack.json"), []byte(`{"name":"statusline","contributes":[{"kind":"files","from":"files/statusline.sh","into":".claude/bin/statusline.sh"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	writeUserPacks(t, home, `["file://`+fzfDir+`", "file://`+statusDir+`"]`)

	o := &Options{Workspace: t.TempDir()}
	_, _, _, err := o.stagePacks("yolo-test-nested-files-merge")
	if err != nil {
		t.Fatalf("merging directory and nested files must succeed at launch pre-flight; got: %v", err)
	}
}

// TestTheSkeletonCreatesSkillsAndBriefingMountpoints tests that mountpoints for skills and
// briefings outside every writable dir are pre-created in the podman home skeleton, preventing
// crun EROFS inside the :ro home root — and that they are no longer created in the machine
// store (<state>/home), which every podman jail used to mount, so one workspace's pack
// mountpoints showed up in every jail. It was
// TestPrepareWsStateCreatesSkillsAndBriefingMountpointsInGlobalHome until the writes moved.
func TestTheSkeletonCreatesSkillsAndBriefingMountpoints(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	// Pack contributing skills and briefing to a dir no selected pack declares writable.
	root := t.TempDir()
	manifest := `{"name":"custom-contributor","contributes":[
		{"kind":"skills","from":"skills","into":".pi/agent/skills"},
		{"kind":"briefing","into":".pi/agent/AGENTS.md"}
	]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, "custom-contributor")
	if len(problems) != 0 {
		t.Fatalf("loading pack: %v", problems)
	}
	packs := []*packload.Pack{p}

	o := &Options{Workspace: ws}
	_ = o.prepareWsState(nil, packs, "podman")
	sk, err := buildHomeSkeleton(paths.HomeSkeletonRoot("yolo-test-contributor"), packs, nil, nil, nil)
	if err != nil {
		t.Fatalf("buildHomeSkeleton: %v", err)
	}

	skillsPath := filepath.Join(sk.dir, ".pi", "agent", "skills")
	if fi, err := os.Stat(skillsPath); err != nil || !fi.IsDir() {
		t.Errorf("skills mountpoint %s was not created as dir: %v", skillsPath, err)
	}
	briefingPath := filepath.Join(sk.dir, ".pi", "agent", "AGENTS.md")
	if fi, err := os.Stat(briefingPath); err != nil || fi.IsDir() {
		t.Errorf("briefing mountpoint %s was not created as file: %v", briefingPath, err)
	}
	for _, rel := range []string{filepath.Join(".pi", "agent", "skills"), filepath.Join(".pi", "agent", "AGENTS.md")} {
		if _, err := os.Lstat(filepath.Join(paths.GlobalHome(), rel)); err == nil {
			t.Errorf("%s was created in the machine store (<state>/home); it belongs in the "+
				"launching jail's skeleton only", rel)
		}
	}
}

// TestTheSkeletonCreatesFilesMountpointsOfTheSourcesType covers packFilesSkeletonEntries
// through the builder: a `files` target outside every writable dir gets a mountpoint of
// its SOURCE's leaf type (a dir bind over a file aborts container creation), a target
// under a writable dir gets none here (preparePackFiles puts it in the workspace overlay),
// and an absent source gets none at all.
func TestTheSkeletonCreatesFilesMountpointsOfTheSourcesType(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "one.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"files-shapes","contributes":[
		{"kind":"state","at":".shapes-state","scope":"workspace"},
		{"kind":"files","from":"tree","into":".shapes/tree"},
		{"kind":"files","from":"one.json","into":".shapes/one.json"},
		{"kind":"files","from":"one.json","into":".shapes-state/inside.json"},
		{"kind":"files","from":"missing","into":".shapes/missing"}
	]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, "files-shapes")
	if len(problems) != 0 {
		t.Fatalf("loading pack: %v", problems)
	}

	sk, err := buildHomeSkeleton(paths.HomeSkeletonRoot("yolo-test-files-shapes"), []*packload.Pack{p}, nil, nil, nil)
	if err != nil {
		t.Fatalf("buildHomeSkeleton: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(sk.dir, ".shapes", "tree")); err != nil || !fi.IsDir() {
		t.Errorf("a directory source's mountpoint is not a directory: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(sk.dir, ".shapes", "one.json")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("a file source's mountpoint is not a regular file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(sk.dir, ".shapes-state", "inside.json")); err == nil {
		t.Error("a target under the pack's writable dir got a skeleton mountpoint; that dir's " +
			"own bind shadows it, and preparePackFiles provisions it in the workspace overlay")
	}
	if _, err := os.Lstat(filepath.Join(sk.dir, ".shapes", "missing")); err == nil {
		t.Error("an absent source got a mountpoint; nothing is mounted there")
	}
}

// TestPackFilesWarnsDifferentlyWhenTheStagedTreeVanished pins the message SPLIT at its real
// call site.
//
// The two causes print identically before this: "check the pack's `from`, and any
// only/exclude filters" is right for a pack that names a path it does not carry, and sends
// the reader to audit a correct manifest when what actually happened is that yolo's own
// staged tree was deleted mid-launch. On the host that produced this, the four warnings
// were the ONLY readable diagnosis of a reap whose next line was podman's bare `statfs`.
func TestPackFilesWarnsDifferentlyWhenTheStagedTreeVanished(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)
	var buf strings.Builder
	o.Stderr = &buf

	pack := filesPack(t, "matt", "files/models.json", ".pi/agent/models.json", nil)
	// The reap: the whole staged tree goes, not just this contribution's source.
	if err := os.RemoveAll(pack.Root); err != nil {
		t.Fatal(err)
	}
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.packs = append(in.packs, pack)

	if mounts := filesMounts(o.assembleRunCmd(in), ".pi/agent/models.json"); mounts != nil {
		t.Errorf("a vanished source must not be mounted, got %v", mounts)
	}
	warning := buf.String()
	// It says the TREE is gone, and names the tree.
	for _, want := range []string{"matt", "disappeared during this launch", pack.Root, "Launch again"} {
		if !strings.Contains(warning, want) {
			t.Errorf("vanished-tree warning missing %q; got:\n%s", want, warning)
		}
	}
	// And it does NOT send the reader to audit a manifest that was never wrong.
	for _, unwanted := range []string{"only/exclude", "pack lint"} {
		if strings.Contains(warning, unwanted) {
			t.Errorf("vanished-tree warning must not blame the pack's config (%q); got:\n%s",
				unwanted, warning)
		}
	}
}

// The other polarity: a staged tree that IS there, with a `from` that is not. This is the
// user's config error, and the message keeps the advice — plus the `from` verbatim, so the
// reader does not have to subtract a staging root out of an absolute path, and a pointer to
// the command that answers the same question without a launch.
func TestPackFilesWarnsAboutTheFromWhenTheTreeIsStaged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)
	var buf strings.Builder
	o.Stderr = &buf

	// The tree exists and carries content; only the declared `from` is absent.
	pack := filesPack(t, "matt-fzf", "bin", ".claude/bin", nil)
	if err := os.Remove(filepath.Join(pack.Root, "bin")); err != nil {
		t.Fatal(err)
	}
	in := relocationInput(t, "podman", "/ws/.yolo/home", nil)
	in.packs = append(in.packs, pack)

	_ = o.assembleRunCmd(in)
	warning := buf.String()
	for _, want := range []string{"matt-fzf", ".claude/bin", `"bin"`, "not in the pack", "pack lint"} {
		if !strings.Contains(warning, want) {
			t.Errorf("absent-`from` warning missing %q; got:\n%s", want, warning)
		}
	}
	if strings.Contains(warning, "GONE") {
		t.Errorf("a staged tree that is present must not be reported as vanished; got:\n%s", warning)
	}
}
