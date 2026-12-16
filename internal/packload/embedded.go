package packload

// embedded.go answers "what do the EMBEDDED packs declare" without a caller having to
// materialize a tree.
//
// It exists for the lists that must account for every pack yolo SHIPS, whether or not a
// particular jail loads it:
//
//	internal/storage     which machine-store (GlobalHome) shared dirs to create — before
//	                     any config is loaded, so the selection is not known yet
//	internal/config      only to look the SELECTED embedded packs up by name (resolveSelectedPacks);
//	                     no reservation reads the whole set since OQ-BH15
//	internal/entrypoint  which mise tool tokens to retire (core's list today; reads no pack)
//	internal/cli/run     which workspace directories are skills sources: every shipped
//	                     pack's `project_dirs`, selected or not (workspaceSkillDirs; OQ-WS3 of
//	                     docs/reference/agent-briefings.md)
//
// NAME RESERVATION IS NOT ONE OF THEM ANY MORE. Which home roots a host_files entry needs no
// staging under, and which path segments writable_home_dirs may not claim, were read from
// here on the argument that a list gated on the loaded packs would let an entry claim a path
// a pack added tomorrow needs. The maintainer ruled the other way (OQ-BH14,
// docs/reference/jail-home.md#reserving-a-name-is-not-creating-a-directory):
// an unselected pack is treated as if it does not exist, and the shipped set never covered a
// configured pack anyway. Those lists take the SELECTED packs now (config.WritableHomeDirs,
// config.HostFileEntry.StagingFor), and config validation resolves the selection itself,
// configured packs included, from the pack store (internal/config/selectedpacks.go).

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"sort"
	"sync"
)

var (
	embeddedMu       sync.Mutex
	embeddedLoaded   bool
	embeddedPacks    []*Pack
	embeddedProblems []string
	embeddedFS       fs.FS
	embeddedFSGen    uint64
	embeddedExiting  bool

	// embeddedByDefaultMemo is EmbeddedSelectedByDefault's answer for the registered FS;
	// SetEmbeddedFS clears it.
	embeddedByDefaultMemo []string
	embeddedByDefaultRead bool

	// embeddedRoot is the tree the packs were loaded from: <base>/<hash> in the cache, or a
	// per-process TMPDIR dir when embeddedFallback. Only a fallback tree is ever deleted by
	// this process.
	embeddedRoot     string
	embeddedFallback bool
	// embeddedLease is the SHARED flock on embeddedRoot/.lease, held for as long as the
	// packs are — the liveness evidence a reaper asks for. Nil when the filesystem cannot
	// lock, which a reaper reads as "could not ask" and keeps.
	embeddedLease *os.File
)

// SetEmbeddedFS registers the embedded pack filesystem.
//
// Injected rather than imported, and the direction is forced: packload's own test imports
// the `packs` package (to pin the embed list against the tree), so `packs` cannot import
// packload back. internal/packreg holds the wiring and exists for exactly that reason.
//
// Registration creates nothing: no tree is written and no hash is computed until the first
// caller asks for the packs (Embedded), so a process that never reads a pack pays nothing.
// Callers that ask before registration get an empty set, which for a reservation list means
// "reserve only core's paths" — the same conservative result as a failed materialization.
func SetEmbeddedFS(f fs.FS) {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	embeddedFS = f
	embeddedFSGen++
	embeddedHashMemo = nil
	embeddedByDefaultMemo, embeddedByDefaultRead = nil, false
}

// EmbeddedFS returns the registered immutable source filesystem without loading or materializing packs.
func EmbeddedFS() fs.FS {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	return embeddedFS
}

// EmbeddedFSWithGen returns the registered source filesystem and a generation counter that
// increments on every SetEmbeddedFS call.
func EmbeddedFSWithGen() (fs.FS, uint64) {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	return embeddedFS, embeddedFSGen
}

// Embedded returns the embedded packs, materialized on the FIRST CALL and shared by every
// later one.
//
// The returned Packs are HANDLES into a tree on disk: Pack.Root names a directory the caller
// goes on to read (a skills tree, a briefing source, a contribution's `from` path), long after
// this returns and with no owner to hand a cleanup func to. So the tree is not this call's to
// delete, and embeddedcache.go decides where it lives:
//
//   - Normally it is ONE IMMUTABLE, CONTENT-ADDRESSED tree per build under
//     paths.EmbeddedPacksDir() (~/.local/share/yolo-jail/embedded-packs/<hash>), populated
//     atomically by whichever process gets there first and REUSED by every other process of
//     the same build. This process holds a shared lease on it (embeddedlease.go) and never
//     deletes it — `yolo prune` reaps other builds' trees once no process holds them.
//   - When that location is unavailable, it is a per-process FALLBACK tree in TMPDIR, which
//     ReleaseEmbedded deletes and whose lease lets a later process reap it after a crash.
//
// Nothing is materialized at package init any more: until 2026-09-23 internal/config's
// hostFileWritableRoots called this from a package-level initializer, so every process that
// linked internal/config — every test binary, `yolo --version`, every in-jail daemon — wrote
// a ~250 KB temp tree, and each exit path that skipped a defer (exec, a signal arm, a daemon
// with no release at all) leaked one.
//
// A caller that wants a COPY stages one out of this tree (config.ResolvePack does, for the
// launch's jail tree and for a host verb's process pack tree, processtree.go) rather than calling
// MaterializeEmbedded, whose only caller left is the fallback below. What a caller must not do
// is make a second process-lifetime materialization: three call sites did, and each leaked its
// own never-removed directory on every invocation of every command — and the launch's own
// scratch copy gave a broken embedded pack two answers, fatal there and "no such pack" at the
// host.
func Embedded() []*Pack {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	if embeddedExiting {
		return nil
	}
	loadEmbeddedLocked()
	return embeddedPacks
}

// EmbeddedProblems reports what went wrong materializing the embedded packs, or nothing.
//
// Separate from Embedded, which answers with an empty set on any problem: a reservation
// list reserving only core's paths is the conservative reading of "no packs" and needs no
// error, but a caller asking for a pack BY NAME (entrypoint.ConfigurePackByName, the CLI's
// surface merge) can say which pack broke instead of "no embedded pack named x". A broken
// embedded pack is a yolo bug either way.
func EmbeddedProblems() []string {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	if embeddedExiting {
		return nil
	}
	loadEmbeddedLocked()
	return embeddedProblems
}

// EmbeddedLoaded reports whether this process has materialized (or tried to materialize)
// the embedded packs since start or the last ReleaseEmbedded. It exists for the pins that a
// process which never reads a pack creates nothing — `yolo --version`, package init.
func EmbeddedLoaded() bool {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	return embeddedLoaded
}

// EmbeddedLocation reports the tree this process's packs were loaded from, and whether it
// is a per-process fallback (deleted by ReleaseEmbedded) rather than the shared cache tree.
// "" before the first Embedded() call, after a release, or when nothing could be loaded.
func EmbeddedLocation() (root string, fallback bool) {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	return embeddedRoot, embeddedFallback
}

// ReleaseEmbedded gives back the process's hold on the embedded tree and forgets the packs.
//
// Called on the way out of each binary that can reach Embedded (cli.Main, entrypoint.Main,
// yolo-jaild) and before every exec-shaped or signal-shaped exit that would skip a defer
// (`yolo host`'s exec, the launcher's terminate arm). What it gives back depends on where the
// tree lives:
//
//   - the shared CACHE tree is NOT deleted — other processes of this build use it — only this
//     process's lease on it is closed;
//   - a per-process FALLBACK tree is deleted.
//
// RELEASED, NOT POISONED — a later Embedded() loads again (re-adopting the same cache tree).
// That is what makes calling this at an exit path safe rather than a trap: a process that
// runs Main twice (the unit tests do) gets a live tree the second time instead of Packs whose
// Root has been deleted under them. Idempotent, so the exec-shaped exit paths may both defer
// it and call it explicitly.
func ReleaseEmbedded() {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	releaseEmbeddedLocked()
}

// ReleaseEmbeddedForExit permanently closes pack-tree allocation for this process, then releases
// its current embedded and process-pack trees. Use only immediately before a terminal process exit;
// unlike ReleaseEmbedded, this does not permit later calls to materialize or stage packs again.
func ReleaseEmbeddedForExit() {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	embeddedExiting = true
	releaseEmbeddedLocked()
}

// ErrEmbeddedExiting reports that the process is terminating and cannot allocate another pack tree.
var ErrEmbeddedExiting = errors.New("pack trees unavailable while process is exiting")

// releaseEmbeddedLocked releases current process pack trees and forgets the loaded state. Caller holds embeddedMu.
func releaseEmbeddedLocked() {
	// The process pack tree (processtree.go) goes with the embedded packs: it is released at
	// the same exits, for the same reason, and a Pack staged into it is as dead as one
	// loaded from a released fallback tree.
	releaseProcessTreeLocked()
	if embeddedFallback && embeddedRoot != "" {
		_ = os.RemoveAll(embeddedRoot)
	}
	if embeddedLease != nil {
		_ = embeddedLease.Close()
	}
	embeddedRoot = ""
	embeddedFallback = false
	embeddedLease = nil
	embeddedPacks = nil
	embeddedProblems = nil
	embeddedLoaded = false
}

// loadEmbeddedLocked loads the packs on first use: from the content-addressed cache when its
// location is usable, else from a per-process fallback tree. Caller holds embeddedMu.
func loadEmbeddedLocked() {
	if embeddedLoaded {
		return
	}
	embeddedLoaded = true
	if embeddedFS == nil {
		return
	}
	base, strict := embeddedCacheBaseLocked()
	var sharedFallback func() string
	if !cacheOverrideSet {
		if _, isTest := testBinaryCacheDir(); !isTest {
			sharedFallback = fallbackSharedCacheBase
		}
	}
	if loadCacheOrSharedFallbackLocked(base, strict, sharedFallback) {
		return
	}
	loadFallbackLocked()
}

// EmbeddedSharedDirs is the union of every embedded pack's sharedDirs.
func EmbeddedSharedDirs() []string { return SharedDirs(Embedded()) }

// EmbeddedRetireMiseTools is the retired mise-tool list the boot path strips.
//
// It reads NO pack, and must not: the list is core's own (RetiredMiseTools — RetireMiseTools
// ignores its packs argument), while the jail boot calls this on every start. Routed through
// Embedded() it materialized (or adopted and byte-verified) the whole tree on every boot to
// read a hard-coded list, and wrote a persistent copy into every workspace's `.local`
// overlay for each new build.
func EmbeddedRetireMiseTools() []string { return RetireMiseTools(nil) }

// EmbeddedNames lists the embedded pack directory names, sorted.
//
// Read from the embed.FS directly rather than via Embedded(), which materializes the trees
// to disk: config validation calls this to check a bare `packs: ["claude"]` entry, and a
// name list does not justify hashing and adopting a tree on every config read.
func EmbeddedNames() []string {
	names, _ := EmbeddedNamesFromFS(EmbeddedFS())
	return names
}

// EmbeddedSelectedByDefault lists, sorted, the embedded packs whose manifest declares
// `selected_by_default = true` (packdecl.Manifest.SelectedByDefault): the packs
// config.LoadPacks puts in every selection with no `packs` line naming them
// (docs/reference/loophole-grants.md PD-13).
//
// Read from the registered embed.FS, manifest by manifest, never through Embedded(): LoadPacks
// runs on every config read, and a flag does not justify materializing and leasing a tree
// (the reason EmbeddedNames reads the FS too; embeddedlazy_test.go pins it). Memoized per
// registration, since the embed cannot change under a process. A manifest that cannot be read
// or decoded contributes nothing here: the selection of that pack is then the user's alone, and
// the resolver reports the same manifest's problem to whoever selects it.
func EmbeddedSelectedByDefault() []string {
	embeddedMu.Lock()
	defer embeddedMu.Unlock()
	if embeddedByDefaultRead {
		return append([]string(nil), embeddedByDefaultMemo...)
	}
	embeddedByDefaultMemo = selectedByDefaultFromFS(embeddedFS)
	embeddedByDefaultRead = true
	return append([]string(nil), embeddedByDefaultMemo...)
}

func selectedByDefaultFromFS(fsys fs.FS) []string {
	names, err := EmbeddedNamesFromFS(fsys)
	if err != nil {
		return nil
	}
	var out []string
	for _, name := range names {
		data, found, problem := discoverManifestWith(name,
			func(p string) (os.FileInfo, error) { return fs.Stat(fsys, p) },
			func(p string) ([]byte, error) { return fs.ReadFile(fsys, p) },
			func(a, b string) string { return path.Join(a, b) })
		if problem != "" || found == "" {
			continue
		}
		decl, problems, _ := decodeManifest(data, found, name, true)
		if len(problems) == 0 && decl != nil && decl.SelectedByDefault {
			out = append(out, name)
		}
	}
	return out
}

// EmbeddedNamesFromFS lists the embedded pack directory names in one captured registered source.
// Explicit planned-config validation uses this with the same filesystem it resolves against.
func EmbeddedNamesFromFS(fsys fs.FS) ([]string, error) {
	if fsys == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}
