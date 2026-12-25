package run

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// companionPack writes a staged-shape pack named name with the given pack.toml and files (paths
// relative to the pack root), then loads it the way the launch path does.
func companionPack(t *testing.T, name, toml string, files map[string]string) *packload.Pack {
	t.Helper()
	root := filepath.Join(evalTempDir(t), name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "pack.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(root, name)
	if len(probs) != 0 {
		t.Fatalf("loading fixture pack %s: %v", name, probs)
	}
	return p
}

const companionToml = "name = \"tillr\"\n\n[[files]]\nfrom = \"files/share\"\ninto = \".local/share/tillr\"\n"

func companionFiles(revision string) map[string]string {
	return map[string]string{"files/share/support-revision": revision, "files/share/schema.json": "{}"}
}

// TestClassifyCompanionFilesUnchanged pins c5: identical companion trees, including a pack that is
// loaded from a separate copy, classify unchanged with nothing reported.
func TestClassifyCompanionFilesUnchanged(t *testing.T) {
	booted := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	scratch := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	got := ClassifyCompanionFiles([]*packload.Pack{booted}, []*packload.Pack{scratch}, nil, nil)
	if got.Class != CompanionFilesUnchanged || len(got.ChangedDests) != 0 || len(got.Reasons) != 0 {
		t.Fatalf("identical packs = %+v, want unchanged", got)
	}
}

// TestClassifyCompanionFilesExistingTargetsChanged pins c5: a byte change inside an existing target
// classifies existing-targets-changed and names the exact changed destination.
func TestClassifyCompanionFilesExistingTargetsChanged(t *testing.T) {
	booted := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	scratch := companionPack(t, "tillr", companionToml, companionFiles("r2"))
	got := ClassifyCompanionFiles([]*packload.Pack{booted}, []*packload.Pack{scratch}, nil, nil)
	if got.Class != CompanionFilesExistingTargetsChanged {
		t.Fatalf("class = %s (%+v), want existing-targets-changed", got.Class, got)
	}
	if want := []string{".local/share/tillr"}; !slices.Equal(got.ChangedDests, want) {
		t.Errorf("ChangedDests = %v, want %v", got.ChangedDests, want)
	}
}

// TestClassifyCompanionFilesTopologyChanged pins c5: added and removed destinations, a root mode
// change, a new non-files surface, and a pack that appears or disappears are topology-changed.
func TestClassifyCompanionFilesTopologyChanged(t *testing.T) {
	base := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	added := companionPack(t, "tillr", companionToml+"\n[[files]]\nfrom = \"files/extra\"\ninto = \".local/share/tillr-extra\"\n",
		map[string]string{"files/share/support-revision": "r1", "files/share/schema.json": "{}", "files/extra/x": "y"})
	if got := ClassifyCompanionFiles([]*packload.Pack{base}, []*packload.Pack{added}, nil, nil); got.Class != CompanionFilesTopologyChanged {
		t.Errorf("added destination = %+v, want topology-changed", got)
	}
	if got := ClassifyCompanionFiles([]*packload.Pack{added}, []*packload.Pack{base}, nil, nil); got.Class != CompanionFilesTopologyChanged {
		t.Errorf("removed destination = %+v, want topology-changed", got)
	}

	gone := companionPack(t, "other", "name = \"other\"\n", nil)
	if got := ClassifyCompanionFiles([]*packload.Pack{base}, []*packload.Pack{gone}, nil, nil); got.Class != CompanionFilesTopologyChanged {
		t.Errorf("pack removed = %+v, want topology-changed", got)
	}

	modeScratch := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	// The destination's root directory mode is its shape, so a root mode change is topology.
	if err := os.Chmod(filepath.Join(modeScratch.Root, "files", "share"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ClassifyCompanionFiles([]*packload.Pack{base}, []*packload.Pack{modeScratch}, nil, nil); got.Class != CompanionFilesTopologyChanged {
		t.Errorf("mode change = %+v, want topology-changed", got)
	}
}

// TestClassifyCompanionFilesSharedAndNonFilesSurfaces pins c5: a change under the machine-shared
// .cache target is topology-changed, and so is a changed non-files, non-program contribution.
func TestClassifyCompanionFilesSharedAndNonFilesSurfaces(t *testing.T) {
	const cacheToml = "name = \"cachey\"\n\n[[files]]\nfrom = \"files/c\"\ninto = \".cache/cachey\"\n"
	b := companionPack(t, "cachey", cacheToml, map[string]string{"files/c/a": "1"})
	s := companionPack(t, "cachey", cacheToml, map[string]string{"files/c/a": "2"})
	got := ClassifyCompanionFiles([]*packload.Pack{b}, []*packload.Pack{s}, nil, nil)
	if got.Class != CompanionFilesTopologyChanged || !anyContains(got.Reasons, "shared-mount") {
		t.Errorf("shared .cache change = %+v, want topology-changed for a shared-mount target", got)
	}

	const withHint = "name = \"tillr\"\n\n[[files]]\nfrom = \"files/share\"\ninto = \".local/share/tillr\"\n\n[[program]]\nbin = \"tillr\"\nvia = \"npm\"\npackage = \"tillr\"\n"
	hintNet := companionPack(t, "tillr", withHint, companionFiles("r1"))
	hintNetB := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	// A program is a binary-swap surface: adding one is not a companion topology change.
	if got := ClassifyCompanionFiles([]*packload.Pack{hintNetB}, []*packload.Pack{hintNet}, nil, nil); got.Class != CompanionFilesUnchanged {
		t.Errorf("a program-only change = %+v, want unchanged", got)
	}
}

// TestClassifyCompanionFilesDoesNotWrite pins c5: classification reads the trees and never writes
// into them, so the booted tree stays byte-for-byte unchanged.
func TestClassifyCompanionFilesDoesNotWrite(t *testing.T) {
	booted := companionPack(t, "tillr", companionToml, companionFiles("r1"))
	scratch := companionPack(t, "tillr", companionToml, companionFiles("r2"))
	before, err := os.ReadFile(filepath.Join(booted.Root, "files", "share", "support-revision"))
	if err != nil {
		t.Fatal(err)
	}
	_ = ClassifyCompanionFiles([]*packload.Pack{booted}, []*packload.Pack{scratch}, nil, nil)
	after, err := os.ReadFile(filepath.Join(booted.Root, "files", "share", "support-revision"))
	if err != nil || string(before) != string(after) {
		t.Fatalf("classifier changed the booted tree: %q -> %q (%v)", before, after, err)
	}
}

func anyContains(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestClassifyCompanionFilesMergedContent(t *testing.T) {
	for _, nested := range []bool{false, true} {
		a := companionPack(t, "a", "name=\"a\"\n[[files]]\nfrom=\"files/a\"\ninto=\".merged\"\n", map[string]string{"files/a/one": "1"})
		dest := ".merged"
		if nested {
			dest += "/nested"
		}
		toml := "name=\"b\"\n[[files]]\nfrom=\"files/b\"\ninto=\"" + dest + "\"\n"
		b := companionPack(t, "b", toml, map[string]string{"files/b/two": "2"})
		same := companionPack(t, "b", toml, map[string]string{"files/b/two": "2"})
		changed := companionPack(t, "b", toml, map[string]string{"files/b/two": "3"})
		if got := ClassifyCompanionFiles([]*packload.Pack{a, b}, []*packload.Pack{a, same}, nil, nil); got.Class != CompanionFilesUnchanged {
			t.Fatalf("identical merged nested=%v: %+v", nested, got)
		}
		if got := ClassifyCompanionFiles([]*packload.Pack{a, b}, []*packload.Pack{a, changed}, nil, nil); got.Class != CompanionFilesTopologyChanged {
			t.Fatalf("changed merged nested=%v: %+v", nested, got)
		}
	}
}

func TestClassifyCompanionFilesBuiltDeclarations(t *testing.T) {
	const base = "name=\"built\"\n[[files]]\nsource=\"npm:example@1.0.0\"\ninto=\".pi/agent/yolo-ext/example\"\n"
	b := companionPack(t, "built", base, nil)
	same := companionPack(t, "built", base, nil)
	changed := companionPack(t, "built", strings.ReplaceAll(base, "1.0.0", "2.0.0"), nil)
	empty := companionPack(t, "built", "name=\"built\"\n", nil)
	for _, tc := range []struct {
		a, b *packload.Pack
		want CompanionFilesClass
	}{{b, same, CompanionFilesUnchanged}, {b, changed, CompanionFilesTopologyChanged}, {b, empty, CompanionFilesTopologyChanged}, {empty, b, CompanionFilesTopologyChanged}} {
		if got := ClassifyCompanionFiles([]*packload.Pack{tc.a}, []*packload.Pack{tc.b}, nil, nil); got.Class != tc.want {
			t.Fatalf("built diff %+v want %s", got, tc.want)
		}
	}
}

func TestClassifyCompanionFilesMergedRedistribution(t *testing.T) {
	// Removing a redundant contributor does not change the merged mount's content.
	const decl = "name=\"b\"\n[[files]]\nfrom=\"files/data\"\ninto=\".merged\"\n"
	a := companionPack(t, "a", strings.ReplaceAll(decl, `name="b"`, `name="a"`), map[string]string{"files/data/same": "1"})
	b := companionPack(t, "b", decl, map[string]string{"files/data/same": "1"})
	gone := companionPack(t, "b", "name=\"b\"\n", nil)
	// The real merge drops empty directories and symlinks to directories or
	// missing sources; these do not change the effective mounted file map.
	root := filepath.Join(b.Root, "files/data")
	if e := os.MkdirAll(filepath.Join(root, "empty"), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("empty", filepath.Join(root, "dir-alias")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("missing", filepath.Join(root, "broken")); e != nil {
		t.Fatal(e)
	}
	if got := ClassifyCompanionFiles([]*packload.Pack{a, b}, []*packload.Pack{a, gone}, nil, nil); got.Class != CompanionFilesUnchanged {
		t.Fatalf("identical merged content reclassified: %+v", got)
	}
}

func TestClassifyCompanionFilesPatchSeriesAndShared(t *testing.T) {
	const decl = "name=\"built\"\n[[files]]\nsource=\"git+https://github.com/example/ext?ref=main\"\npatches=\"patches/ext\"\ninto=\".pi/agent/yolo-ext/ext\"\n"
	b := companionPack(t, "built", decl, map[string]string{"patches/ext/001.patch": "one"})
	same := companionPack(t, "built", decl, map[string]string{"patches/ext/001.patch": "one"})
	changed := companionPack(t, "built", decl, map[string]string{"patches/ext/001.patch": "two"})
	if got := ClassifyCompanionFiles([]*packload.Pack{b}, []*packload.Pack{same}, nil, nil); got.Class != CompanionFilesUnchanged {
		t.Fatalf("unchanged patch series: %+v", got)
	}
	if got := ClassifyCompanionFiles([]*packload.Pack{b}, []*packload.Pack{changed}, nil, nil); got.Class != CompanionFilesTopologyChanged {
		t.Fatalf("changed patch series: %+v", got)
	}
	const shared = "name=\"shared\"\n[[state]]\nat=\".shared\"\nscope=\"machine\"\nbecause=\"shared fixture\"\n[[files]]\nfrom=\"data\"\ninto=\".shared/data\"\n"
	b = companionPack(t, "shared", shared, map[string]string{"data": "1"})
	changed = companionPack(t, "shared", shared, map[string]string{"data": "2"})
	if got := ClassifyCompanionFiles([]*packload.Pack{b}, []*packload.Pack{changed}, nil, nil); got.Class != CompanionFilesTopologyChanged {
		t.Fatalf("shared target changed: %+v", got)
	}
}

func TestClassifyCompanionFilesRootAliasBytes(t *testing.T) {
	const decl = "name=\"boot\"\n[[files]]\nfrom=\"alias\"\ninto=\".support\"\n"
	b := companionPack(t, "boot", decl, map[string]string{"real": "one"})
	s := companionPack(t, "boot", decl, map[string]string{"real": "two"})
	for _, p := range []*packload.Pack{b, s} {
		if e := os.Symlink("real", filepath.Join(p.Root, "alias")); e != nil {
			t.Fatal(e)
		}
	}
	if got := ClassifyCompanionFiles([]*packload.Pack{b}, []*packload.Pack{s}, nil, nil); got.Class != CompanionFilesExistingTargetsChanged || !reflect.DeepEqual(got.ChangedDests, []string{".support"}) {
		t.Fatalf("resolved source bytes missed: %+v", got)
	}
}

func TestClassifyCompanionFilesTopologyKindsAndNonFiles(t *testing.T) {
	const decl = "name=\"boot\"\n[[files]]\nfrom=\"data\"\ninto=\".support\"\n"
	file := companionPack(t, "boot", decl, map[string]string{"data": "one"})
	dir := companionPack(t, "boot", decl, map[string]string{"data/revision": "one"})
	state := companionPack(t, "boot", decl+"[[state]]\nat=\".state\"\nscope=\"workspace\"\n", map[string]string{"data": "one"})
	for _, next := range []*packload.Pack{dir, state} {
		if got := ClassifyCompanionFiles([]*packload.Pack{file}, []*packload.Pack{next}, nil, nil); got.Class != CompanionFilesTopologyChanged {
			t.Fatalf("kind/non-files change: %+v", got)
		}
	}
	const two = "name=\"boot\"\n[[files]]\nfrom=\"a\"\ninto=\".z-support\"\n[[files]]\nfrom=\"b\"\ninto=\".a-support\"\n"
	before := companionPack(t, "boot", two, map[string]string{"a": "one", "b": "one"})
	after := companionPack(t, "boot", two, map[string]string{"a": "two", "b": "two"})
	if got := ClassifyCompanionFiles([]*packload.Pack{before}, []*packload.Pack{after}, nil, nil); got.Class != CompanionFilesExistingTargetsChanged || !reflect.DeepEqual(got.ChangedDests, []string{".a-support", ".z-support"}) {
		t.Fatalf("exact sorted changed destinations: %+v", got)
	}
}
