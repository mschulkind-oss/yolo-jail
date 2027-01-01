package run

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// packfastpath.go holds the two unchanged-input fast paths of a launch
// (docs/design/host-launch-coalescing.md HLC-D3, HLC-D4):
//
//   - a read-only snapshot of every official and fetched pack under paths.PackSnapshotsDir(),
//     hardlinked into each launch's own pack tree (OQ-PK2 still holds: the tree is fresh per
//     launch) with the pack's content digest precomputed beside it;
//   - clean config-validation results under paths.LaunchCacheDir().
//
// Every cache read or write that fails degrades to the uncached path; no trust, disclosure or
// build gate is ever skipped here.

const (
	snapshotTreeDir  = "tree"
	snapshotMetaFile = "meta.json"
)

// linkFile is os.Link, a seam so a test can make the hardlink fail.
var linkFile = os.Link

// snapshotMeta is a snapshot's sidecar: what Stage reported (so a hit can say the same
// warnings), the precomputed digest entry, and the tree's manifest (the entries a hit recreates
// without walking the snapshot tree).
type snapshotMeta struct {
	Result   packstage.Result    `json:"result"`
	Digest   packTreeDigestEntry `json:"digest"`
	Manifest []snapshotEntry     `json:"manifest,omitempty"`
}

// snapshotEntry is one path of a snapshot tree, relative to it, in the walk order it was stored in
// (a directory before its contents).
type snapshotEntry struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

const (
	snapshotKindDir  = "dir"
	snapshotKindLink = "link"
	snapshotKindFile = "file"
)

// snapshotDigests maps a staged pack directory to the digest entry its snapshot recorded, so
// writePackTreeDigests does not re-hash a tree it populated from a verified snapshot.
var snapshotDigests sync.Map // string (staged dest) -> packTreeDigestEntry

// fastPathCounts tallies one launch's snapshot hits and misses, for the fastpath perf attribute.
type fastPathCounts struct{ hit, miss int32 }

func (c *fastPathCounts) noteHit()      { atomic.AddInt32(&c.hit, 1) }
func (c *fastPathCounts) noteMiss()     { atomic.AddInt32(&c.miss, 1) }
func (c *fastPathCounts) misses() int32 { return atomic.LoadInt32(&c.miss) }
func (c *fastPathCounts) reset() {
	atomic.StoreInt32(&c.hit, 0)
	atomic.StoreInt32(&c.miss, 0)
}

func (c *fastPathCounts) outcome() string {
	if atomic.LoadInt32(&c.hit) > 0 && c.misses() == 0 {
		return "hit"
	}
	return "miss"
}

// fastpathAttr is the perf attribute every fast-pathed span records.
func fastpathAttr(outcome string) perf.Attr { return perf.Attr{Key: "fastpath", Value: outcome} }

// packSnapshotFormat versions the snapshot key: v2 adds repo-relative sources, so a v1 snapshot
// never serves a pack whose `//` sources it did not stage.
const packSnapshotFormat = "yolo-pack-snapshots/v2"

// snapshotDigestFormat versions, in the same key, what a snapshot's digest entry records: v2 adds the
// digest of each pack-tree program's source directory, so a snapshot without it is stored again.
const snapshotDigestFormat = "digests/v2"

func snapshotKey(req config.StageRequest) (string, bool) {
	parts := []string{packSnapshotFormat}
	if req.Entry.Embedded() {
		h, ok := packload.EmbeddedHash()
		if !ok {
			return "", false
		}
		name := req.Entry.EmbeddedName
		if name == "" {
			name = req.Entry.Name
		}
		parts = append(parts, "embedded", h, name)
	} else {
		if req.Commit == "" {
			return "", false
		}
		parts = append(parts, "git", req.Entry.Source, req.Commit, req.Entry.Subdir)
	}
	parts = append(parts, "only", strings.Join(req.Entry.Only, "\x01"),
		"exclude", strings.Join(req.Entry.Exclude, "\x01"), fmt.Sprint(req.Spec.FollowSymlinks),
		snapshotDigestFormat)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:]), true
}

// snapshotStage is config.ResolvePackSpec.Stage for a launch.
func (o *Options) snapshotStage(req config.StageRequest) (*packstage.Result, error) {
	if !req.Cacheable || req.Spec.FollowSymlinks {
		return req.Copy()
	}
	base := o.snapshotBase()
	key, ok := snapshotKey(req)
	if base == "" || !ok {
		return req.Copy()
	}
	if res, ok := populateFromSnapshot(filepath.Join(base, key), req.Spec.Dest); ok {
		o.fastPath.noteHit()
		return res, nil
	}
	o.fastPath.noteMiss()
	res, err := req.Copy()
	if err != nil {
		return nil, err
	}
	storeSnapshot(base, key, req.Spec.Dest, res)
	return res, nil
}

// snapshotDigest is the digest entry recorded in the snapshot that would serve req, empty when there
// is none.
func (o *Options) snapshotDigest(req config.StageRequest) packTreeDigestEntry {
	if !req.Cacheable || req.Spec.FollowSymlinks {
		return packTreeDigestEntry{}
	}
	base := o.snapshotBase()
	key, ok := snapshotKey(req)
	if base == "" || !ok {
		return packTreeDigestEntry{}
	}
	raw, err := os.ReadFile(filepath.Join(base, key, snapshotMetaFile))
	if err != nil {
		return packTreeDigestEntry{}
	}
	var meta struct {
		Digest packTreeDigestEntry `json:"digest"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return packTreeDigestEntry{}
	}
	return meta.Digest
}

// snapshotsOffByDefault is set by this package's TestMain: see there.
var snapshotsOffByDefault bool

func (o *Options) snapshotBase() string {
	if o.snapshotDir != "" {
		return o.snapshotDir
	}
	if snapshotsOffByDefault {
		return ""
	}
	if paths.GlobalStorage() == "" {
		return ""
	}
	return paths.PackSnapshotsDir()
}

// clearDirContents empties dir, keeping dir itself (packstage's rule: a bind mount may hold it).
func clearDirContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// populateFromSnapshot fills dest from snap by recreating directories and hardlinking files,
// copying a file when the link fails (EXDEV, a filesystem without links, anything). It follows the
// snapshot's manifest when the manifest is present and valid, and walks the snapshot tree otherwise.
// false means dest holds nothing usable and the caller must stage the pack in full.
func populateFromSnapshot(snap, dest string) (*packstage.Result, bool) {
	raw, err := os.ReadFile(filepath.Join(snap, snapshotMetaFile))
	if err != nil {
		return nil, false
	}
	var meta snapshotMeta
	if json.Unmarshal(raw, &meta) != nil {
		return nil, false
	}
	src := filepath.Join(snap, snapshotTreeDir)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, false
	}
	if err := clearDirContents(dest); err != nil {
		return nil, false
	}
	if !populateFromManifest(src, dest, meta.Manifest) {
		if err := clearDirContents(dest); err != nil {
			return nil, false
		}
		if err := walkPopulate(src, dest); err != nil {
			_ = clearDirContents(dest)
			return nil, false
		}
	}
	snapshotDigests.Store(dest, meta.Digest)
	res := meta.Result
	return &res, true
}

// populateFromManifest recreates the manifest's entries under dest from src, without walking src.
// false means the manifest is absent or unsafe, or an entry failed, and dest may hold a partial
// tree the caller must clear before it walks src.
func populateFromManifest(src, dest string, manifest []snapshotEntry) bool {
	if len(manifest) == 0 || !snapshotManifestSafe(manifest) {
		return false
	}
	for _, e := range manifest {
		from := filepath.Join(src, e.Path)
		to := filepath.Join(dest, e.Path)
		var err error
		switch e.Kind {
		case snapshotKindDir:
			err = os.MkdirAll(to, 0o755)
		case snapshotKindLink:
			err = os.Symlink(e.Target, to)
		default:
			if err = linkFile(from, to); err != nil {
				err = copyRegular(from, to)
			}
		}
		if err != nil {
			return false
		}
	}
	return true
}

// snapshotManifestSafe reports whether every entry stays inside the tree it populates: paths are
// local, only directories may be the root, link entries carry a target, and no entry lies beneath a
// link, which a write through would follow out of the tree.
func snapshotManifestSafe(manifest []snapshotEntry) bool {
	links := map[string]bool{}
	for _, e := range manifest {
		if !filepath.IsLocal(e.Path) {
			return false
		}
		switch e.Kind {
		case snapshotKindDir:
		case snapshotKindFile:
			if e.Path == "." {
				return false
			}
		case snapshotKindLink:
			if e.Path == "." || e.Target == "" {
				return false
			}
			links[e.Path] = true
		default:
			return false
		}
	}
	for _, e := range manifest {
		for p := filepath.Dir(e.Path); p != "."; p = filepath.Dir(p) {
			if links[p] {
				return false
			}
		}
	}
	return true
}

// walkPopulate is populateFromManifest by walking src: the path for a snapshot with no valid manifest.
func walkPopulate(src, dest string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dest, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		default:
			if err := linkFile(p, to); err == nil {
				return nil
			}
			return copyRegular(p, to)
		}
	})
}

func copyRegular(from, to string) error {
	st, err := os.Stat(from)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st.Mode().Perm()&0o111 != 0 {
		mode = 0o755
	}
	if dst, err := os.Stat(to); err == nil && os.SameFile(st, dst) {
		// to is a hard link to from: truncating it would erase the source too.
		return os.Chmod(to, mode)
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := cloneOrCopy(in, out, nil); err != nil {
		out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// storeSnapshot records the tree Stage just wrote into dest as a read-only snapshot at
// base/key, atomically (a temp dir renamed into place). Best effort: any failure leaves no entry.
func storeSnapshot(base, key, dest string, res *packstage.Result) {
	final := filepath.Join(base, key)
	if _, err := os.Stat(filepath.Join(final, snapshotMetaFile)); err == nil {
		return
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return
	}
	tmp, err := os.MkdirTemp(base, ".tmp-")
	if err != nil {
		return
	}
	committed := false
	defer func() {
		if !committed {
			removeReadOnlyTree(tmp)
		}
	}()
	tree := filepath.Join(tmp, snapshotTreeDir)
	var dirs []string
	var manifest []snapshotEntry
	err = filepath.WalkDir(dest, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dest, p)
		if err != nil {
			return err
		}
		to := filepath.Join(tree, rel)
		switch {
		case d.IsDir():
			dirs = append(dirs, to)
			manifest = append(manifest, snapshotEntry{Path: rel, Kind: snapshotKindDir})
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			manifest = append(manifest, snapshotEntry{Path: rel, Kind: snapshotKindLink, Target: target})
			return os.Symlink(target, to)
		default:
			manifest = append(manifest, snapshotEntry{Path: rel, Kind: snapshotKindFile})
			if err := copyRegular(p, to); err != nil {
				return err
			}
			mode := os.FileMode(0o444)
			if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0o111 != 0 {
				mode = 0o555
			}
			return os.Chmod(to, mode)
		}
	})
	if err != nil {
		return
	}
	// The manifest is read for which source directories to digest in the same pass. A tree that does
	// not load names none, and the launch refuses it a moment later.
	staged, _ := packload.LoadDirStagedForUse(tree, filepath.Base(dest))
	content, sources, err := packload.ContentDigests(tree, packload.PackTreeSourcePaths(staged))
	if err != nil {
		return
	}
	digest := packTreeDigestEntry{ContentDigest: content, SourceDigests: sources}
	meta := snapshotMeta{Result: *res, Digest: digest, Manifest: manifest}
	raw, err := json.Marshal(meta)
	if err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(tmp, snapshotMetaFile), raw, 0o444); err != nil {
		return
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Chmod(dirs[i], 0o555)
	}
	if err := os.Rename(tmp, final); err != nil {
		return
	}
	committed = true
	_ = os.Chmod(final, 0o555)
	snapshotDigests.Store(dest, digest)
}

// removeReadOnlyTree deletes a snapshot tree whose directories are 0555.
func removeReadOnlyTree(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
	_ = os.RemoveAll(root)
}

// --- config-validation cache (HLC-D3) ---

type configCacheRecord struct {
	Warnings []string `json:"warnings"`
}

// sharedPacks is the effective pack entries the config gate resolved, handed to staging when no
// refresh could have changed them (HLC-D3 step 1).
type sharedPacks struct {
	entries  []config.PackEntry
	wsRes    config.WorkspacePacksResult
	warnings []string
}

// loadSharedPacks resolves the effective pack entries once for this launch. nil when the launch
// is a trial or a narrowed build, which always resolve their own.
func (o *Options) loadSharedPacks() *sharedPacks {
	if o.TrialLayer != nil || o.OnlyPacks != nil {
		return nil
	}
	if o.shared != nil {
		return o.shared
	}
	sp := &sharedPacks{}
	entries, wsRes, err := config.LoadEffectivePacksWithTrial(o.Workspace, nil, func(msg string) {
		sp.warnings = append(sp.warnings, msg)
	})
	if err != nil {
		return nil
	}
	sp.entries, sp.wsRes = entries, wsRes
	o.shared = sp
	return sp
}

// configCacheKey is the fingerprint a clean validation is cached under; ok=false means the inputs
// cannot be fingerprinted exactly (a local pack clone, an unpinned fetched pack), so nothing is
// cached or replayed.
func (o *Options) configCacheKey(cfg *jsonx.OrderedMap, mode string) (string, bool) {
	if cfg == nil || o.TrialLayer != nil || o.OnlyPacks != nil {
		return "", false
	}
	hash, ok := packload.EmbeddedHash()
	if !ok {
		return "", false
	}
	sp := o.loadSharedPacks()
	if sp == nil {
		return "", false
	}
	dump, err := jsonx.DumpsCompact(cfg)
	if err != nil {
		return "", false
	}
	h := sha256.New()
	put := func(parts ...string) {
		for _, p := range parts {
			fmt.Fprintf(h, "%d:%s|", len(p), p)
		}
	}
	put("cfg", dump, "embedded", hash, "workspace", o.Workspace, "mode", mode,
		fmt.Sprint(o.Sealed, o.DryRun), version.CommitLabel(), version.StampLabel(), buildFingerprint())
	// The raw bytes of the user and workspace config files, beside the merged value above.
	if uf, ok := config.UserConfigFile(); ok {
		putFileBytes(h, uf)
	}
	if wf, _ := config.ResolveReadableWorkspaceConfigPath(o.Workspace, config.WorkspaceConfigName); wf != "" {
		putFileBytes(h, wf)
	}
	lockBytes := fileBytes(packsrc.LockPath(paths.UserConfigPath()))
	put("lock", string(lockBytes))
	for _, e := range sp.entries {
		raw, err := json.Marshal(e)
		if err != nil {
			return "", false
		}
		put("entry", string(raw))
		// Local and LocalDirty are json:"-", so the marshal above does not carry them.
		put("local", e.Local, fmt.Sprint(e.LocalDirty))
		if e.Local != "" {
			clone, ok := localCloneKey(e)
			if !ok {
				return "", false
			}
			put("clone", clone)
		}
		if e.Embedded() {
			continue
		}
		if e.IsLocal() {
			fp, ok := localTreeFingerprint(e.LocalPath, e.Source, e.Subdir)
			if !ok {
				return "", false
			}
			put("localtree", fp)
			continue
		}
		if len(lockBytes) == 0 {
			return "", false // no pin to key an immutable identity on
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func fileBytes(p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	return b
}

func putFileBytes(h io.Writer, p string) {
	b := fileBytes(p)
	fmt.Fprintf(h, "file %s %d:", p, len(b))
	_, _ = h.Write(b)
}

func buildFingerprint() string {
	exe, err := version.ExecutablePath()
	if err != nil {
		return "noexe"
	}
	st, err := os.Stat(exe)
	if err != nil {
		return "noexe"
	}
	return fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())
}

// localCloneKey keys a pack whose `local` clone the launch may run. The clone's working tree is read
// only through its launch record (packsrc.ResolveWorkingTree), so the key is the record's identity
// fields (never LocalCopyDecision.At, which refreshPacks rewrites every launch) plus the committed
// tree OID of the scope the planner reads. A dirty clone reads the live working tree, which no
// cheap identity covers, so it is not cacheable. ok=false means the clone state could not be read.
func localCloneKey(e config.PackEntry) (string, bool) {
	if e.LocalDirty {
		return "", false
	}
	addr, err := packsrc.Parse(e.Source)
	if err != nil {
		return "", false
	}
	if addr.Kind != packsrc.KindGit || e.Skills != nil {
		return "clone-unread", true // ResolveWorkingTree never reads the clone for this entry
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	rec, err := store.LoadLocalCopyRecord(e.Name)
	if err != nil {
		return "", false
	}
	ref := strings.TrimPrefix(addr.Ref, "refs/heads/")
	if rec == nil || rec.Copy != packsrc.CopyWorkingTree || rec.Clone != e.Local || rec.Ref != ref || rec.LocalDirty != e.LocalDirty {
		return fmt.Sprintf("no-record|%v", rec == nil), true // origin's pinned copy runs
	}
	scope := strings.Trim(path.Join(addr.Path, e.Subdir), "/")
	// A `<rev>:<path>` without a leading ./ is relative to the tree root, not the cwd, so one
	// query from e.Local resolves the same tree the launch reads from the repository top.
	tree, ok := gitReadOnly(e.Local, "rev-parse", "refs/heads/"+ref+":"+scope)
	if !ok {
		return "", false
	}
	return strings.Join([]string{fmt.Sprint(rec.Copy), rec.Clone, rec.Ref, rec.OriginCommit, tree}, "|"), true
}

// gitReadOnly runs one read-only git query in dir. It never takes an index or ref lock.
func gitReadOnly(dir string, args ...string) (string, bool) {
	full := append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = append(packsrc.CleanGitEnv(os.Environ()), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// localTreeFingerprint is the (path, size, mtime, mode) of every file packstage would stage from a
// local pack's directory, scoped to its subdir. It skips what packstage skips (.git directories and
// node_modules at any depth), and it follows symlinks as packstage does, failing closed on a dangling
// link or a link cycle.
func localTreeFingerprint(path, source, subdir string) (string, bool) {
	if path == "" {
		addr, err := packsrc.Parse(source)
		if err != nil {
			return "", false
		}
		path = addr.Path
	}
	if path == "" {
		return "", false
	}
	if subdir != "" {
		path = filepath.Join(path, filepath.FromSlash(subdir))
	}
	h := sha256.New()
	n := 0
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		if !fingerprintDir(h, path, "", map[string]bool{}, &n) {
			return "", false
		}
	} else {
		fmt.Fprintf(h, "%s %d %d %d\n", filepath.Base(path), info.Size(), info.ModTime().UnixNano(), info.Mode())
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// fingerprintDir hashes one directory's entries under rel, recursing into followed directory links.
// active holds the real paths on the current descent, so a link cycle fails closed.
func fingerprintDir(h io.Writer, dir, rel string, active map[string]bool, n *int) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || active[real] {
		return false
	}
	active[real] = true
	defer delete(active, real)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, de := range ents {
		name := de.Name()
		p := filepath.Join(dir, name)
		r := name
		if rel != "" {
			r = rel + "/" + name
		}
		*n++
		if *n > 50000 {
			return false
		}
		linfo, err := os.Lstat(p)
		if err != nil {
			return false
		}
		if linfo.Mode()&fs.ModeSymlink != 0 {
			if name == "node_modules" {
				continue
			}
			target, err := os.Readlink(p)
			if err != nil {
				return false
			}
			info, err := os.Stat(p)
			if err != nil {
				return false // dangling
			}
			fmt.Fprintf(h, "%s -> %s\n", r, target)
			if info.IsDir() {
				if !fingerprintDir(h, p, r, active, n) {
					return false
				}
				continue
			}
			fmt.Fprintf(h, "%s %d %d %d\n", r, info.Size(), info.ModTime().UnixNano(), info.Mode())
			continue
		}
		if linfo.IsDir() {
			if name == ".git" || name == "node_modules" {
				continue
			}
			if !fingerprintDir(h, p, r, active, n) {
				return false
			}
			continue
		}
		fmt.Fprintf(h, "%s %d %d %d\n", r, linfo.Size(), linfo.ModTime().UnixNano(), linfo.Mode())
	}
	return true
}

func (o *Options) launchCacheBase() string {
	if o.launchCacheDir != "" {
		return o.launchCacheDir
	}
	if paths.GlobalStorage() == "" {
		return ""
	}
	return paths.LaunchCacheDir()
}

// readConfigCache returns the warnings recorded for key, ok=false on any miss or damage.
func (o *Options) readConfigCache(key string) ([]string, bool) {
	base := o.launchCacheBase()
	if base == "" {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(base, "config-"+key+".json"))
	if err != nil {
		return nil, false
	}
	var rec configCacheRecord
	if json.Unmarshal(raw, &rec) != nil {
		return nil, false
	}
	return rec.Warnings, true
}

// writeConfigCache records a clean validation atomically; failures are ignored.
func (o *Options) writeConfigCache(key string, warnings []string) {
	base := o.launchCacheBase()
	if base == "" {
		return
	}
	raw, err := json.Marshal(configCacheRecord{Warnings: warnings})
	if err != nil || os.MkdirAll(base, 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(base, ".config-*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), filepath.Join(base, "config-"+key+".json")) != nil {
		_ = os.Remove(tmp.Name())
	}
}

func (o *Options) configFastPathOutcome() string {
	if o.configFastPath == "hit" {
		return "hit"
	}
	return "miss"
}

// stageFastPathOutcome is "hit" when the launch's packs resolved without redoing work: the
// config gate's shared entries were reused and every snapshot-eligible pack came from a snapshot.
func (o *Options) stageFastPathOutcome() string {
	if o.sharedUsed && o.fastPath.misses() == 0 {
		return "hit"
	}
	return "miss"
}
