package run

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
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
// warnings) and the precomputed digest entry.
type snapshotMeta struct {
	Result packstage.Result    `json:"result"`
	Digest packTreeDigestEntry `json:"digest"`
}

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

func snapshotKey(req config.StageRequest) (string, bool) {
	parts := []string{}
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
		"exclude", strings.Join(req.Entry.Exclude, "\x01"), fmt.Sprint(req.Spec.FollowSymlinks))
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:]), true
}

// snapshotStage is config.ResolvePackSpec.Stage for a launch.
func (o *Options) snapshotStage(req config.StageRequest) (*packstage.Result, error) {
	if !req.Cacheable || req.Spec.FollowSymlinks {
		return packstage.Stage(req.Spec)
	}
	base := o.snapshotBase()
	key, ok := snapshotKey(req)
	if base == "" || !ok {
		return packstage.Stage(req.Spec)
	}
	if res, ok := populateFromSnapshot(filepath.Join(base, key), req.Spec.Dest); ok {
		o.fastPath.noteHit()
		return res, nil
	}
	o.fastPath.noteMiss()
	res, err := packstage.Stage(req.Spec)
	if err != nil {
		return nil, err
	}
	storeSnapshot(base, key, req.Spec.Dest, res)
	return res, nil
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
// copying a file when the link fails (EXDEV, a filesystem without links, anything). false means
// dest holds nothing usable and the caller must stage the pack in full.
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
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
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
	if err != nil {
		_ = clearDirContents(dest)
		return nil, false
	}
	snapshotDigests.Store(dest, meta.Digest)
	res := meta.Result
	return &res, true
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
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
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
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		default:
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
	digest, err := packContentDigest(tree)
	if err != nil {
		return
	}
	meta := snapshotMeta{Result: *res, Digest: packTreeDigestEntry{ContentDigest: digest}}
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
	snapshotDigests.Store(dest, packTreeDigestEntry{ContentDigest: digest})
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
		if e.Local != "" {
			return "", false // a clone's working tree is edited in place
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return "", false
		}
		put("entry", string(raw))
		if e.Embedded() {
			continue
		}
		if e.IsLocal() {
			fp, ok := localTreeFingerprint(e.LocalPath, e.Source)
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

// localTreeFingerprint is the (path, size, mtime) of every file of a local pack directory.
func localTreeFingerprint(path, source string) (string, bool) {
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
	h := sha256.New()
	n := 0
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n++
		if n > 50000 {
			return errors.New("too many files")
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s %d %d %d\n", p, info.Size(), info.ModTime().UnixNano(), info.Mode())
		return nil
	})
	if err != nil {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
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
