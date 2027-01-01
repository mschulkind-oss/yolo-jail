package config

// packresolve.go is THE PACK RESOLVER: one function from a `packs` entry to a loaded pack, which
// every notch and every verb calls (docs/plans/notch-convergence.md item 5, rows B3, B6 and B7).
//
// There were eight. The launch staged configured packs through packstage.Stage and copied the
// embedded ones out of a scratch materialization of its own; the host read a local pack's files
// in place, staging only a fetched or filtered one and then pointing Root back at the source; the
// footer, `yolo check`, config validation, the lazy loophole resolver and UseProfileCLINames each
// spelled a third variant. So an entry's `exclude` removed a skill from every jail and delivered
// it to the real home, a local pack's escaping symlink was refused by the launch and rendered by
// `yolo host apply`, and an embedded pack's `only`/`exclude` was ignored everywhere.
//
// TWO MODES, chosen by whether the caller names a destination:
//
//   - STAGE (Spec.Dest set): the pack is staged into Dest through packstage.Stage — its
//     filters and its no-escape rule — and loaded from that copy, so Pack.Root names the staged
//     tree and every file a caller reads is one the filters kept. The launch passes its jail's
//     tree; a host verb reading a FILTERED entry uses a shared leased content snapshot
//     (packload.ProcessPackDir), through ResolvePackForProcess.
//   - DECLARATION (no Dest): only the pack's declaration is read. A filtered entry is staged into
//     a temp dir removed before this returns, because the filters can drop the manifest itself;
//     an unfiltered one is read in place after packstage.Check applies the same no-escape rule
//     without a copy. A filtered entry's Pack.Root is then not for reading files; an unfiltered
//     one's is the pack's own tree, which is how ResolvePackForProcess reads it.
//
// FILTERS ALWAYS APPLY, embedded packs included: `{"source": "claude", "exclude": [...]}` used
// to be accepted and ignored at every notch.
//
// THE EMBEDDED PACKS COME FROM ONE MATERIALIZATION, packload.Embedded(), at every notch. The launch
// used to materialize its own scratch copy per launch, and treated a problem there as fatal, while
// the host read Embedded() and took its empty answer on a problem as "this build ships no pack by
// that name" — a yolo bug read as the user's typo. Both now ask EmbeddedProblems first.
//
// ReadOnlyStore is orthogonal to the mode, and each caller keeps the store posture it had: a
// verb that may check a fetched commit out of the local mirror (a launch, a host verb) resolves
// with Store.Resolve, and one that must write nothing (`yolo check`, config validation, the
// footer) with Store.ResolveExisting. Neither ever fetches.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ResolvePackSpec is how one caller wants an entry resolved.
type ResolvePackSpec struct {
	// Dest selects STAGE mode: the directory the pack is staged into and loaded from. Its
	// contents are cleared (packstage's rule). Empty selects DECLARATION mode.
	Dest string
	// ReadOnlyStore resolves a fetched pack with packsrc.Store.ResolveExisting, which writes
	// nothing into the pack store, instead of Store.Resolve, which may check a commit out of the
	// local mirror.
	ReadOnlyStore bool
	// StoreDir and Git override the pack store location/executable for read-only resolver tests.
	// Production leaves them empty and uses the normal paths.
	StoreDir string
	Git      string
	// Getenv is threaded to the pack store, whose staged-tree fallback reads YOLO_PACK_ROOT (how
	// a nested launch resolves the local packs its outer launch delivered). Nil reads the real
	// environment.
	Getenv func(string) string
	// Ctx, NoWait and Detached preserve a background caller's store posture through fetched-pack
	// resolution, including an incomplete checkout's materialization. Zero values keep ordinary
	// foreground resolution unchanged: lock waits and terminal-capable git.
	Ctx      context.Context
	NoWait   bool
	Detached bool
	// Tail, when non-nil, opens a stream named for the pack in the launch's progress line (the tail,
	// internal/progress) for a fetched or local pack: the pack store's git runs (a checkout's
	// fetch of file contents) and the staging copy write what they are doing there, and the stream
	// closes when the pack is resolved. Nil shows nothing, which is every caller but a launch's staging.
	Tail packsrc.TailOpener
	// WorkingTreeDir, when non-nil, allocates the directory a `local` clone's working tree is
	// copied into during resolution. When nil, ResolvePack uses a per-call temporary directory
	// removed before ResolvePack returns (both STAGE and DECLARATION modes); ResolvePackForProcess
	// uses disk-backed scratch and publishes a shared snapshot before that scratch is removed.
	WorkingTreeDir func() (string, error)
	// ProcessStage selects the shared leased store instead of Dest, even without filters.
	ProcessStage  bool
	processReader bool
	// Stage, when non-nil, replaces packstage.Stage in STAGE mode so a launch can populate Dest
	// from a cached immutable snapshot (docs/design/host-launch-coalescing.md HLC-D4). Nil stages
	// directly. It must honor packstage.Stage's contract: Dest's contents cleared, the same Result.
	Stage func(StageRequest) (*packstage.Result, error)
}

// StageRequest is one STAGE-mode copy handed to ResolvePackSpec.Stage.
type StageRequest struct {
	Spec  packstage.Spec
	Entry PackEntry
	// Commit is the fetched commit staged from, "" for an embedded pack.
	Commit string
	// Cacheable is true only when the source is immutable: an embedded pack, or a fetched pack at
	// a resolved commit. A local file:// pack and a `local` clone's working tree are never
	// cacheable, because the user edits them in place.
	Cacheable bool
	// files copies the pack from a file list already made, in place of walking Spec.Root (StagePlan).
	files func(dest string) (*packstage.Result, error)
}

// Copy stages the request from its source: the recorded file list when it has one, else
// packstage.Stage over Spec.
func (r StageRequest) Copy() (*packstage.Result, error) {
	if r.files != nil {
		return r.files(r.Spec.Dest)
	}
	return packstage.Stage(r.Spec)
}

// ResolvedPack is one entry the resolver loaded.
type ResolvedPack struct {
	// Pack is the loaded pack, nil when packload.LoadDir could not load one (Problems says why).
	Pack *packload.Pack
	// Problems are LoadDirForUse's problems over the tree the filters leave, each prefixed
	// "pack <name>: ". A launch refuses a pack that has any; each caller keeps its own
	// disposition. A contribution this build cannot read is no problem: it is skipped and
	// named in Pack.SkewNotes. When the pack has problems anyway, its SkewNotes follow them
	// here, so a refusal names what was skipped (PF-D75).
	Problems []string
	// Staged is what the filters kept and dropped: the copy's in STAGE mode, the check's in
	// DECLARATION mode. Nil for scoped projections and an unfiltered embedded declaration.
	Staged *packstage.Result
	// StagedFrom is packsrc.Resolved.StagedFrom: the delivered tree a nested resolution fell back
	// to, "" otherwise.
	StagedFrom string
	// Commit is the existing fetched commit read by the resolver, never a branch label. Empty when a `local`
	// clone's working tree was staged: it is no commit, and the lockfile does not pin it.
	Commit string
	// WorkingTree is set when the pack was staged from its `local` clone's working tree
	// (docs/reference/local-pack-clones.md#what-is-staged); nil for origin's copy.
	WorkingTree *packsrc.WorkingTree
	// WorkingTreeFallback is why a clone that was to run was not staged and origin's held copy runs instead
	// (§6.5); "" when nothing fell back. A launch prints it as a warning.
	WorkingTreeFallback string
	// RepoRoot is the repository the pack's repo-relative sources (RepoSources) resolve against: the
	// materialized checkout of a fetched pack, the clone's working tree for a `local` clone. "" when the
	// pack reads no repository (a bare file:// path, or a pack with no repo-relative sources).
	RepoRoot string
	// RepoSources are the clean repository-relative paths the pack reads outside its directory
	// (packload.PlanRepoSourcesFromRoot), each staged under .yolo-repo-sources/ in the pack's tree.
	RepoSources []string
	// PreStagedRepoSources is set when the working-tree snapshot already holds .yolo-repo-sources/
	// (WorkingTreeSpec.RepoPaths staged it), so packstage must not stage them again.
	PreStagedRepoSources bool
	// Plan is how to stage this pack later without resolving it again, set by DECLARATION mode
	// (packstageplan.go). Nil in STAGE mode, for a pack with problems, and where only a full
	// resolution can stage it: a `local` clone's snapshot, which is gone by the time this returns,
	// and a scoped projection.
	Plan *StagePlan
}

// PackResolveError is a resolution the resolver could not complete: the address, the store, the
// embedded packs, or a staging refusal (an escaping symlink). Its text is "packs: <name>: <why>",
// the spelling every caller printed before there was one resolver.
type PackResolveError struct {
	Name string
	Err  error
}

func (e *PackResolveError) Error() string { return "packs: " + e.Name + ": " + e.Err.Error() }
func (e *PackResolveError) Unwrap() error { return e.Err }

// workingTreeFallbackError marks an origin-resolution failure that followed a local-clone
// ResolveWorkingTree fallback (WorkingTreeFallback != ""), preserving both the fallback reason
// and the underlying origin error for ID-14 broker-authority handling.
type workingTreeFallbackError struct {
	fallback string
	err      error
}

func (e *workingTreeFallbackError) Error() string {
	return e.fallback + "; and origin's copy is not held: " + e.err.Error()
}

func (e *workingTreeFallbackError) Unwrap() error { return e.err }

// ResolvePack resolves one `packs` entry by the one rule every notch shares. See the file doc.
func ResolvePack(entry PackEntry, spec ResolvePackSpec) (ResolvedPack, error) {
	return resolvePack(entry, spec, false)
}

// InspectPack reads a configured selection without transport, checkout, staging
// or embedded extraction. ReadOnlyStore alone remains a cache policy for writers.
func InspectPack(entry PackEntry, spec ResolvePackSpec) (ResolvedPack, error) {
	spec.Dest = ""
	spec.ReadOnlyStore = true
	return resolvePack(entry, spec, true)
}

func resolvePack(entry PackEntry, spec ResolvePackSpec, inspection bool) (ResolvedPack, error) {
	fail := func(err error) (ResolvedPack, error) {
		return ResolvedPack{}, &PackResolveError{Name: entry.Name, Err: err}
	}
	if spec.Ctx != nil && spec.Ctx.Err() != nil {
		return fail(spec.Ctx.Err())
	}
	if err := validateScopedPackEntry(entry); err != nil {
		return fail(err)
	}
	filtered := len(entry.Only) > 0 || len(entry.Exclude) > 0
	var out ResolvedPack
	var root string
	var workingTreeSource string
	var commit string
	cacheable := entry.Embedded()
	var tail io.WriteCloser // this pack's stream of the progress tail; nil is none
	defer func() {
		if tail != nil {
			tail.Close()
		}
	}()
	if entry.Embedded() {
		name := entry.EmbeddedName
		if name == "" {
			name = entry.Name
		}
		if entry.Skills != nil && inspection {
			source, err := fs.Sub(packload.EmbeddedFS(), name)
			if err != nil {
				return fail(err)
			}
			projected, err := projectPackSkills(entry, spec, filepath.Join(string(filepath.Separator), "embedded", name), "", source)
			if err != nil {
				return fail(err)
			}
			return projected, nil
		}
		if inspection {
			p, problems, err := packload.ReadSelectedPackFS(packload.EmbeddedFS(), name, filepath.Join(string(filepath.Separator), "embedded", name), entry.Name, entry.Only, entry.Exclude)
			if err != nil {
				return fail(err)
			}
			if len(problems) > 0 {
				return fail(fmt.Errorf("%s", strings.Join(problems, "; ")))
			}
			p.Official = true
			p.KeepNamesStep, p.AcceptNamesStep, p.BareStep, p.NamespaceStep = entry.KeepNamesStep, entry.AcceptNamesStep, entry.BareStep, entry.NamespaceStep
			p.Namespace, p.NamespaceOwner, p.Landing = entry.Namespace, entry.NamespaceOwner, entry.Landing
			if len(entry.Only) > 0 {
				p.SourcedSkillsWithheld = "legacy only filter withholds every sourced skill; remove only to register these rows"
			}
			source, err := fs.Sub(packload.EmbeddedFS(), name)
			if err != nil {
				return fail(err)
			}
			checked, err := packstage.CheckEmbedded(source, entry.Only, entry.Exclude)
			if err != nil {
				return fail(err)
			}
			return ResolvedPack{Pack: p, Staged: checked}, nil
		}
		p, err := embeddedPackNamed(name)
		if err != nil {
			return fail(err)
		}
		if spec.Dest == "" && !spec.ProcessStage && !filtered && entry.Skills == nil {
			// The one materialization, read in place: it is yolo's own immutable tree, leased for
			// the process, with nothing to filter and nothing a no-escape check could find.
			named := *p
			applyEntryNaming(&named, entry)
			return ResolvedPack{Pack: p, Plan: newStagePlan(StageRequest{Spec: packstage.Spec{Root: p.Root},
				Entry: entry, Cacheable: true}, &named, nil)}, nil
		}
		root = p.Root
	} else {
		addr, err := packsrc.Parse(entry.Source)
		if entry.AllowDefaultRef {
			addr, err = packsrc.ParsePackAddress(entry.Source)
		}
		if err != nil {
			return fail(err)
		}
		pureWholeInspection := inspection
		storeDir := spec.StoreDir
		if storeDir == "" {
			storeDir = paths.PacksDir()
		}
		store := &packsrc.Store{Dir: storeDir, Git: spec.Git, Getenv: spec.Getenv, Ctx: spec.Ctx,
			NoWait: spec.NoWait, Detached: spec.Detached}
		if tail = spec.Tail.Open(entry.Name); tail != nil {
			store = store.WithTail(tail)
			store.Say("resolving " + entry.Source)
		}
		var wt *packsrc.WorkingTree
		var wtTempRoot string
		var wtCleanup func()
		defer func() {
			if wtCleanup != nil {
				wtCleanup()
			}
		}()
		if entry.Local != "" && addr.Kind == packsrc.KindGit && entry.Skills == nil {
			// THE CLONE'S WORKING TREE RUNS when the launch's record says so (LPC-D14): the one reader of the
			// record, so every notch and verb agrees.
			wtAddr := addr
			wtDir := spec.WorkingTreeDir
			if wtDir == nil {
				// Both STAGE mode (copies into spec.Dest) and DECLARATION mode (reads the manifest
				// only) need the working-tree snapshot only for this call's lifetime — never the
				// process pack tree, where long-lived daemons would leak one copy per request.
				// ResolvePackForProcess uses disk-backed scratch here and publishes its shared
				// snapshot before this call releases the scratch.
				wtDir = func() (string, error) {
					if spec.ProcessStage || spec.processReader {
						dir, cleanup, err := packload.ProcessPackTemp()
						if err == nil {
							wtCleanup = cleanup
						}
						return dir, err
					}
					tmp, err := paths.MkdirTemp("yolo-pack-workingtree-")
					if err != nil {
						return "", err
					}
					wtTempRoot = tmp
					return filepath.Join(tmp, entry.Slug()), nil
				}
			}
			// The repo-relative sources a snapshot stages come from the manifest it runs. A dirty clone runs its
			// working tree, so the manifest there counts, uncommitted edits included. A clean clone runs the
			// committed tip, so only that tip's manifest counts (RSM-D5, LPC-D19): an uncommitted edit to
			// pack.toml never declares a path the snapshot lacks. A tip with no manifest plans none.
			var cloneRepoPaths []string
			if entry.LocalDirty {
				cloneRepoPaths = packload.PlanRepoSourcesFromRoot(filepath.Join(entry.Local,
					filepath.FromSlash(wtAddr.Path), filepath.FromSlash(entry.Subdir)))
			} else if manifestName, data, ok, err := store.ReadCommittedManifest(entry.Local, wtAddr, entry.Subdir); err == nil && ok {
				cloneRepoPaths = packload.PlanRepoSourcesFromBytes(data, manifestName)
			}
			wt, out.WorkingTreeFallback = store.ResolveWorkingTree(packsrc.WorkingTreeSpec{
				Name: entry.Name, Clone: entry.Local, Addr: wtAddr, Subdir: entry.Subdir,
				LocalDirty: entry.LocalDirty, Dir: wtDir, RepoPaths: cloneRepoPaths,
			})
			if wt != nil && len(cloneRepoPaths) > 0 {
				// The snapshot holds them beside the pack (.yolo-repo-sources/), so packstage must not stage them again.
				out.RepoRoot, out.RepoSources, out.PreStagedRepoSources = entry.Local, cloneRepoPaths, true
			}
			if wtTempRoot != "" {
				// Declaration mode removes the snapshot on return, so the digest the attach diff
				// compares is taken here, from the same staged-copy algorithm a running jail's tree
				// digests with (packload.StagedContentDigest). Skipped only when the snapshot is absent.
				defer os.RemoveAll(wtTempRoot)
				defer func() {
					if out.Pack != nil && wt != nil {
						if d, err := packload.StagedContentDigest(wt.Root, packload.DigestFilter{Only: entry.Only, Exclude: entry.Exclude, FollowSymlinks: followsSymlinks(entry)}); err == nil {
							out.Pack.WorkingTreeDigest = d
						}
					}
				}()
			}
		}
		var res *packsrc.Resolved
		if (entry.Skills != nil || pureWholeInspection) && !addr.IsLocal() && wt == nil {
			// A scoped or pure whole read binds to the launch's recorded pin, not a branch tip
			// that an unrelated mirror refresh may have advanced.
			lock, err := packsrc.LoadLock(packsrc.LockPath(paths.UserConfigPath()))
			if err != nil {
				return fail(err)
			}
			if pin, ok := lock.Get(entry.Name); ok && pin.Source == entry.Source && pin.Commit != "" {
				addr.Ref = pin.Commit
			} else if spec.ReadOnlyStore {
				return fail(fmt.Errorf("%w: selection has no matching recorded pin; the next host launch resolves it", packsrc.ErrDefaultRefUnavailable))
			}
		}
		if wt != nil {
			workingTreeSource = filepath.Join(entry.Local, filepath.FromSlash(addr.Path), filepath.FromSlash(entry.Subdir))
			if physical, err := filepath.EvalSymlinks(workingTreeSource); err == nil {
				workingTreeSource = physical
			}
			res = &packsrc.Resolved{Root: wt.Root}
			out.WorkingTree = wt
		} else if entry.AllowDefaultRef && addr.Ref == "" {
			res, err = store.ResolvePackDefault(addr, entry.Name, entry.Slug(), entry.Source,
				packsrc.LockPath(paths.UserConfigPath()), spec.ReadOnlyStore)
		} else if spec.ReadOnlyStore {
			res, err = store.ResolveExisting(addr, entry.Slug())
		} else {
			res, err = store.Resolve(addr, entry.Slug())
		}
		if err != nil && out.WorkingTreeFallback != "" {
			err = &workingTreeFallbackError{fallback: out.WorkingTreeFallback, err: err}
		}
		if err != nil {
			if inspection && addr.IsLocal() {
				if _, statErr := os.Stat(addr.Path); errors.Is(statErr, fs.ErrNotExist) || errors.Is(statErr, fs.ErrPermission) {
					return fail(fmt.Errorf("%w: local source is not readable; restore its directory before the next launch", packsrc.ErrNotFetched))
				}
			}
			return fail(err)
		}
		root, out.StagedFrom, commit = res.Root, res.StagedFrom, res.Commit
		if out.StagedFrom != "" {
			// A delivered tree is a launch's own staged copy: its .yolo-repo-sources/ subtree is kept
			// verbatim, not refused as reserved and not re-planned from a repository it cannot see (RSM-D3).
			out.PreStagedRepoSources = true
		}
		out.Commit = commit
		cacheable = wt == nil && !entry.IsLocal() && entry.Local == "" && commit != "" && out.StagedFrom == ""
		if wt == nil && out.StagedFrom == "" && commit != "" && !addr.IsLocal() {
			// A fetched pack reads its repo-relative sources from the checkout of its commit, which
			// holds them only when materialized with their paths (the plain checkout has none). The
			// plan reads the manifest of the pack directory the launch stages, so a subdirectory
			// pack is planned from its subdirectory; a path the pack cannot be confined to is left
			// for the subdirectory step below to report.
			planRoot := root
			if entry.Subdir != "" {
				if confined, cerr := confinedPackRoot(root, entry.Subdir, entry.IsLocal()); cerr == nil {
					planRoot = confined
				}
			}
			if repoPaths := packload.PlanRepoSourcesFromRoot(planRoot); len(repoPaths) > 0 {
				if spec.ReadOnlyStore {
					// A read-only store uses the checkout a host launch made (RSM-D5): it resolves offline,
					// or fails closed with ErrNotFetched and writes nothing.
					repoRes, err := store.ResolveExistingWithRepoPaths(addr, commit, repoPaths)
					if err != nil {
						return fail(err)
					}
					root = repoRes.Root
					out.RepoRoot, out.RepoSources = repoRes.RepoRoot, repoPaths
				} else {
					repoRes, err := store.MaterializeWithRepoPaths(addr, commit, repoPaths)
					if err != nil {
						return fail(err)
					}
					root = repoRes.Root
					out.RepoRoot, out.RepoSources = repoRes.RepoRoot, repoPaths
				}
			}
		}
		if addr.IsLocal() && wt == nil && entry.Subdir != "" && out.StagedFrom == "" {
			// A file:// pack named with its repository (source = the repo, subdir = the pack directory)
			// reads its repo-relative sources from that repository in place (OQ-RSM2 Option A); nothing is
			// copied, so packstage stages them from addr.Path. An unconfinable subdir is reported below.
			if confined, cerr := confinedPackRoot(root, entry.Subdir, true); cerr == nil {
				if repoPaths := packload.PlanRepoSourcesFromRoot(confined); len(repoPaths) > 0 {
					out.RepoRoot, out.RepoSources = addr.Path, repoPaths
				}
			}
		}
	}
	// A bare file:// pack has no repository above its own directory to read a repo-relative source
	// from (OQ-RSM2 Option A): the launch refuses it and names the two fields that place the pack
	// inside its repository, rather than leaving the source unstaged.
	if entry.IsLocal() && entry.Subdir == "" && out.StagedFrom == "" &&
		len(packload.PlanRepoSourcesFromRoot(root)) > 0 {
		return fail(fmt.Errorf("pack %s: from \"//...\" names a repository path, but this file:// directory has no repository above it — "+
			"place the pack in its repository with { local = \"<repo>\", subdir = \"<pack-subdir>\" } "+
			"(or { pack = \"<handle>\", subdir = \"<pack-subdir>\" }), "+
			"or spell from as a path inside the pack", entry.Name))
	}
	// Store provenance distinguishes source roots from launcher-delivered copies,
	// whose import root was already selected before staging.
	if entry.Subdir != "" && out.StagedFrom == "" {
		var err error
		root, err = confinedPackRoot(root, entry.Subdir, entry.IsLocal())
		if err != nil {
			copy, fix := stagedCopy(entry, &out, commit)
			return fail(withCopy(err, copy, fix))
		}
	}
	if entry.Skills != nil {
		if entry.Skills.Dir != "" {
			if _, err := confinedPackRoot(root, entry.Skills.Dir, entry.IsLocal()); err != nil {
				copy, fix := stagedCopy(entry, &out, commit)
				return fail(withCopy(err, copy, fix))
			}
		}
		if entry.IsLocal() || entry.Embedded() {
			projected, err := projectPackSkills(entry, spec, root, commit, os.DirFS(root))
			if err != nil {
				return fail(err)
			}
			return projected, nil
		}
		confined, err := os.OpenRoot(root)
		if err != nil {
			return fail(err)
		}
		defer confined.Close()
		projected, err := projectPackSkills(entry, spec, root, commit, confined.FS())
		if err != nil {
			return fail(err)
		}
		return projected, nil
	}

	stage := packstage.Spec{Root: root, Only: entry.Only, Exclude: entry.Exclude,
		FollowSymlinks: followsSymlinks(entry), RepoRoot: out.RepoRoot,
		AllowPreStagedRepoSources: out.PreStagedRepoSources}
	if !out.PreStagedRepoSources {
		stage.RepoSources = out.RepoSources
	}
	loadFrom := root
	packName := entry.Name
	if entry.EmbeddedName != "" {
		packName = entry.EmbeddedName
	}
	var err error
	plannable := spec.Dest == "" && !spec.ProcessStage && !spec.processReader && !inspection && out.WorkingTree == nil
	// The walk below runs BEFORE the manifest is read, so an edit in between makes a mutable source's
	// plan stale rather than wrong.
	stage.Identify = plannable && !cacheable
	switch {
	case spec.ProcessStage || (spec.processReader && out.WorkingTree != nil) || (len(out.RepoSources) > 0 && spec.Dest == "" && !inspection):
		identity := ""
		if cacheable {
			identity = commit
		}
		loadFrom, out.Staged, err = packload.ProcessPackDir(stage, entry.Slug(), entry.Source+"\x00"+entry.Subdir+"\x00"+entry.Local, identity)
	case spec.Dest != "":
		stage.Dest = spec.Dest
		if tail != nil {
			fmt.Fprintf(tail, "staging %s\n", root)
		}
		if spec.Stage != nil {
			out.Staged, err = spec.Stage(StageRequest{Spec: stage, Entry: entry, Commit: commit, Cacheable: cacheable})
		} else {
			out.Staged, err = packstage.Stage(stage)
		}
		if tail != nil && err == nil && out.Staged != nil {
			fmt.Fprintf(tail, "staged %d files\n", len(out.Staged.Staged))
		}
		loadFrom = spec.Dest
	case filtered && !entry.Embedded() && !out.PreStagedRepoSources:
		// Read the selected view directly for a local or fetched pack. Declaration-mode staging used
		// to remove its filtered temporary tree before callers could inspect nested loophole
		// metadata; the path-backed reader retains the filtered view without a copy. A fetched
		// pack's store checkout is read the same way: followsSymlinks is false for it. A pre-staged
		// tree (a nested launch or a local-clone snapshot) holds .yolo-repo-sources/, which only the
		// packstage copy path accepts (RSM-D3), so it takes the copy arm below.
		out.Staged, err = packstage.Check(stage)
		if err == nil {
			out.Pack, out.Problems, err = packload.ReadSelectedPackPath(root, packName, entry.Only, entry.Exclude, followsSymlinks(entry))
		}
	case filtered:
		// The filters can drop the manifest itself, or a file whose presence is a problem, so the
		// declaration is the filtered copy's — deleted before return, since only the declaration
		// is wanted. <tmp>/<slug>, the shape a launch stages, so the loaded pack's StagedSlug
		// (the base name of its Root) reads the same here as there.
		tmp, terr := paths.MkdirTemp("yolo-pack-declaration-")
		if terr != nil {
			return fail(terr)
		}
		defer os.RemoveAll(tmp)
		stage.Dest = filepath.Join(tmp, entry.Slug())
		out.Staged, err = packstage.Stage(stage)
		loadFrom = stage.Dest
	default:
		out.Staged, err = packstage.Check(stage)
	}
	if err != nil {
		return fail(err)
	}
	if (spec.ProcessStage || spec.processReader) && out.WorkingTree != nil && loadFrom != root {
		out.WorkingTree.Root = loadFrom
	}
	// A USE READ (packload.LoadDirForUse): every notch and verb acts on what this resolves, so a
	// contribution this build cannot read is skipped and named in Pack.SkewNotes rather than
	// failing the pack (docs/reference/patched-forks.md PF-D68). Each caller says so its own way.
	// A tree a launch staged (loadFrom != root), or a snapshot or delivered tree that already holds
	// .yolo-repo-sources/ (PreStagedRepoSources), is read by the staged loaders, which accept that
	// reserved subtree; the unstaged reads refuse it. (RSM-D3)
	staged := loadFrom != root || out.PreStagedRepoSources
	load := packload.LoadDirForUse
	switch {
	case staged && followsSymlinks(entry):
		load = packload.LoadDirStagedForLocalUse
	case staged:
		load = packload.LoadDirStagedForUse
	case followsSymlinks(entry):
		load = packload.LoadDirForLocalUse
	}
	if out.Pack == nil {
		out.Pack, out.Problems = load(loadFrom, packName)
	}
	if !entry.Embedded() && out.Pack != nil && out.Pack.Decl != nil && out.Pack.Decl.SelectedByDefault {
		out.Problems = append(out.Problems, selectedByDefaultProblem(entry.Name))
	}
	if out.Pack != nil && len(out.Problems) > 0 && len(out.Pack.SkewNotes) > 0 {
		// A REFUSED PACK SAYS WHAT WAS SKIPPED TOO (PF-D75): every caller's refusal prints Problems
		// alone, and a problem may be one only the skip left, such as a restriction kept without the
		// field it could not read that no longer validates. The notes name the field and `update
		// yolo`, the step the problem alone does not.
		out.Problems = append(out.Problems, out.Pack.SkewNotes...)
	}
	if out.Pack != nil && entry.Subdir != "" {
		out.Pack.ImportIdentity = entry.ImportIdentity()
	}
	if out.Pack != nil && loadFrom != root {
		out.Pack.SourceRoot = root
	}
	if out.Pack != nil && workingTreeSource != "" {
		// The snapshot scratch is retired before return. Relative patch-branch
		// references and edit diagnostics must keep naming the real clone.
		out.Pack.SourceRoot = workingTreeSource
	}
	if out.Pack != nil {
		// The resolved commit reaches the pack on every path (snapshot hit or miss): "" when the
		// pack did not come from a pinned git commit (PKC-D1).
		out.Pack.Commit = commit
		// A staged or filtered copy of an embedded pack is still yolo's own
		// (packload.Pack.Official); nothing else is. A file:// entry, the conventional local pack
		// included, is content at a path on this machine (packload.Pack.Local), and a staged or
		// filtered copy of it still is; a git+file:// entry is a fetched pack, whatever its
		// repository's path. The two decide whether a launch runs the pack's host code
		// (packload.Pack.MayRunHostHalf; docs/reference/host-notch-services.md HS-D27).
		out.Pack.Official = entry.Embedded()
		out.Pack.Local = entry.IsLocal() && !entry.Embedded()
		if len(entry.Only) > 0 {
			out.Pack.SourcedSkillsWithheld = "legacy only filter withholds every sourced skill; remove only to register these rows"
		}
		// The agent-facing naming the config entry computed (docs/reference/pack-system.md#delivered-names).
		applyEntryNaming(out.Pack, entry)
		if plannable && len(out.Problems) == 0 {
			stage.Dest = ""
			out.Plan = newStagePlan(StageRequest{Spec: stage, Entry: entry, Commit: commit, Cacheable: cacheable},
				out.Pack, out.Staged)
		}
	}
	return out, nil
}

// applyEntryNaming gives p the agent-facing naming its config entry computed.
func applyEntryNaming(p *packload.Pack, entry PackEntry) {
	p.KeepNamesStep, p.AcceptNamesStep, p.BareStep, p.NamespaceStep =
		entry.KeepNamesStep, entry.AcceptNamesStep, entry.BareStep, entry.NamespaceStep
	p.Namespace, p.NamespaceOwner, p.Landing = entry.Namespace, entry.NamespaceOwner, entry.Landing
}

// followsSymlinks reports whether entry's pack is staged with packstage.Spec.FollowSymlinks: every
// symlink followed wherever it points, and a linked directory walked as one, instead of refusing a
// link that leaves the pack. It is the pack's ORIGIN that decides, never the caller, so every
// notch and every verb gives one answer (docs/plans/notch-convergence.md OQ-NC9, ruled A,
// 2026-09-28):
//
//   - A LOCAL pack (a file:// entry, the conventional local pack included) is FOLLOWED, filtered
//     or not. It is a directory the user named in their own user config, which `packs` alone can
//     say (workspace scope is inexpressible, packs.go's header), and OQ-TP9
//     (docs/reference/trust-paths.md) already gives that act full trust. A dotfile manager (rcm,
//     stow, chezmoi) deploys exactly this shape: the pack's files, or whole directories of it, are
//     links into the dotfiles repo. The launch refused such a pack while `yolo host apply`
//     delivered it; the jail's staged copy holds the links' targets as plain files.
//   - A FETCHED pack is NOT followed, and neither is an embedded one: packstage's no-escape rule
//     refuses an escaping link at every notch, because the threat it was written for is someone
//     else's repository smuggling a host file into a jail or a real home.
//
// This replaced an input each caller set (FollowLocalSymlinks), which kept the host's reading and
// the launch's refusal apart. It is not the workspace skills reader's rule and does not reach it:
// that tree is agent-editable, and jailcontent's confined reader never follows a link.
func followsSymlinks(entry PackEntry) bool {
	return entry.IsLocal() && !entry.Embedded()
}

// ResolvePackForProcess resolves an entry for a caller with no tree of its own — the host verbs
// and the lazy read-only resolvers — into a Pack whose Root the caller may READ FILES from, every
// one of them a file the entry's filters kept and packstage's no-escape rule passed. spec.Dest is
// ignored.
//
// FILTERED ENTRIES share an immutable content-addressed snapshot in staged-packs,
// leased until packload.ReleaseEmbedded. Mutable sources are fingerprinted on each
// resolution, so edits select a new snapshot rather than changing another reader's tree.
// An UNFILTERED one is read in place, in DECLARATION mode — the
// embedded packs' one materialization, a local pack's own directory, the pack store's checkout —
// after packstage.Check applied the no-escape rule, because a copy of it holds exactly the same
// files. That is what the host read before there was one resolver, and it matters beyond the copy's
// cost (paid on every host verb and every `yolo host --` launch): a loophole module's directory is
// where a host-scope daemon spawned by `yolo host-daemon start` resolves {loophole_dir}, and that
// daemon outlives the verb that resolved the pack.
func ResolvePackForProcess(entry PackEntry, spec ResolvePackSpec) (ResolvedPack, error) {
	spec.Dest = ""
	spec.ProcessStage = len(entry.Only) > 0 || len(entry.Exclude) > 0
	spec.processReader = true
	if entry.Skills == nil {
		return ResolvePack(entry, spec)
	}
	resolved, err := ResolvePack(entry, spec)
	if err != nil {
		return resolved, err
	}
	scratch, cleanup, err := packload.ProcessPackTemp()
	if err != nil {
		return ResolvedPack{}, &PackResolveError{Name: entry.Name, Err: err}
	}
	defer cleanup()
	if err := materializeProjectedCarrier(resolved.Pack, entry, scratch); err != nil {
		return ResolvedPack{}, &PackResolveError{Name: entry.Name, Err: err}
	}
	identity, err := json.Marshal(struct {
		Entry      PackEntry
		Projection *packload.SkillProjection
	}{entry, resolved.Pack.Projection})
	if err != nil {
		return ResolvedPack{}, &PackResolveError{Name: entry.Name, Err: err}
	}
	dir, _, err := packload.ProcessPackDir(packstage.Spec{Root: scratch}, entry.Slug(), string(identity), "")
	if err != nil {
		return ResolvedPack{}, &PackResolveError{Name: entry.Name, Err: err}
	}
	resolved.Pack.Root = dir
	if _, err := os.Stat(filepath.Join(dir, packload.ScopedCarrierDir)); err == nil {
		if err := packload.BindProjectedLocalCarrier(resolved.Pack, filepath.Join(dir, packload.ScopedCarrierDir)); err != nil {
			return ResolvedPack{}, err
		}
	} else if !os.IsNotExist(err) {
		return ResolvedPack{}, &PackResolveError{Name: entry.Name, Err: err}
	}
	return resolved, nil
}

// EmbeddedPackEntry is the entry a bare `packs: ["<name>"]` lowers to, for a caller that selects an
// embedded pack no config line named: the selection closure's additions (`needs`, `via`).
func EmbeddedPackEntry(name string) PackEntry {
	return PackEntry{Source: embeddedSourceFor(name), Name: name, EmbeddedName: name, IsEmbedded: true}
}

// embeddedPackNamed is the embedded pack of this name from the one materialization, or why there
// is none. A materialization problem is reported AS ONE — a yolo bug — before the lookup, because
// on a problem Embedded() answers with an empty set, and "this build ships no pack by that name"
// would then send the user to fix a config line that is right.
func embeddedPackNamed(name string) (*packload.Pack, error) {
	if probs := packload.EmbeddedProblems(); len(probs) > 0 {
		return nil, fmt.Errorf("the packs this build of yolo ships could not be loaded (a yolo "+
			"bug, not your config): %s", strings.Join(probs, "; "))
	}
	for _, p := range packload.Embedded() {
		if p.Name == name {
			return p, nil
		}
	}
	return nil, errors.New("this build of yolo ships no pack by that name")
}

// selectedByDefaultProblem refuses `selected_by_default` in a pack yolo does not ship
// (packdecl.Manifest.SelectedByDefault; docs/reference/loophole-grants.md PD-13). A
// configured pack, local or fetched, is already selected by the `packs` line naming it, and a
// fetched one must not promote itself into every launch, so the key has nothing honest to do
// there. ResolvePack is the one resolver every notch and verb goes through, so the refusal is the
// launch's, `yolo check`'s and `yolo host apply`'s alike.
func selectedByDefaultProblem(name string) string {
	return fmt.Sprintf("pack %s: only packs that ship with yolo can use selected_by_default. "+
		"Delete that line from its pack.toml. Your packs list already selects it.", name)
}
