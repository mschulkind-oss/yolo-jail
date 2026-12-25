package capture

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// materialize.go is the OTHER half of install-capture: putting an admitted entry into a
// jail's home, offline, without paying for the bytes again.
//
// # The mechanism, and why it is not the one the design named
//
// docs/reference/install-capture.md wrote the pipeline's second verb as
// *"materialize (per jail, offline): unpack/hardlink the capture"*, and the hardlink half
// of that cannot work from inside a jail. The store is a HOST directory; a jail reaches it
// only through a bind mount; and `link(2)` compares the MOUNT, not the device — a hardlink
// from one bind of a filesystem into another bind of the SAME filesystem returns EXDEV.
// Mounting the store somewhere else does not help, because wherever it is mounted is one
// more mount. (MEASURED 2026-09-04 in this jail, and again in a real podman container
// against the exact two mounts a materialize uses; see clone_linux.go.)
//
// REFLINK is the way through, and it is the one primitive whose predicate is the FILESYSTEM
// rather than the mount: FICLONE refuses only when the two inodes have different
// superblocks, and every bind of one filesystem shares one. So the chain is three steps,
// each MEASURED at the moment it is used rather than predicted from a mount table:
//
//  1. REFLINK — O(1), shares extents, and the destination is its own inode. Works on btrfs,
//     XFS with reflink=1, and ZFS, ACROSS mounts; on macOS it is APFS's clonefile(2), within
//     one APFS volume (clone_darwin.go).
//     When FICLONE refuses (a kernel before 5.18 refuses it across two mounts, even within one
//     filesystem), copy_file_range(2) is tried next: within one btrfs or XFS it reflinks too,
//     and it is counted as one only when the destination's extent map says so
//     (copyrange_linux.go).
//  2. HARDLINK — free to try, and it wins in the one arrangement reflink does not cover: a
//     store and a home that share a mount (a host-side materialize, or a jail whose home and
//     store arrive through one bind). Rare here, and it is second rather than first because
//     of the hazard below.
//  3. COPY — correct everywhere and expensive everywhere. ext4 has no reflink at all, so
//     this is a path real machines take, not a theoretical arm. It is LOUD, and it names the
//     filesystems that forced it, because "materialize was slow and my disk filled up" with
//     no explanation is the failure this whole subsystem exists to remove.
//
// # The hazard reflink DOWNGRADES
//
// install-capture.md's sharpest trap reads: *"a hardlinked CAS file is the running program's
// bytes"* — an installer or self-updater that opens a materialized file for WRITE corrupts
// the store and every other workspace at once, silently. That is true of a hardlink and it
// is NOT true of a reflink: a cloned file is its own inode, so a write to it copies-on-write
// and touches nothing else. The store still chmods its entry files read-only at admit
// (store.go, freezeTree) and that stays — it is what makes the hardlink arm safe, and it
// costs the reflink arm nothing. But under reflink the severity of the trap drops from
// "silent cross-workspace corruption" to "nothing"; under copy it was never there.
//
// The two arms therefore differ in ONE observable way, deliberately: a REFLINKED or COPIED
// file gets the manifest's recorded mode back (its own inode, so 0755 means 0755), while a
// HARDLINKED file keeps the store's frozen 0555, because chmod-ing it would chmod the store
// entry. A launcher's `[ -x "$REAL_BIN" ]` is satisfied either way; a vendor self-updater
// that rewrites its own binary in place succeeds on the first and fails loudly on the second,
// which is the right order of preference and is why reflink is tried first.
//
// # Not transactional, and it must not be
//
// A failed materialize leaves what it had already written. Making it atomic would mean
// staging a second complete copy of the tree and renaming it in — a per-workspace copy of
// gigabytes, which is the exact cost this subsystem exists to delete. The caller's recovery
// is the one the launcher already has: fall through to the vendor installer, which overwrites
// its own paths.

// ErrNotRelocatable reports that an entry cannot be materialized into the home it was asked
// for: that home is not the one it was captured under, and either the record says the entry
// may not move or the rewrite cannot honor one of its references (rewrite.go, planRelocation).
//
// A sentinel because the answer to it is a DIFFERENT ACT — recapture under this home — never a
// retry. Unreachable on the container backends by construction: capture home and materialize
// home are both /home/agent, which is why relocation is macos-user's problem. Every path that
// returns it returns BEFORE the home is written.
//
// See Manifest.Relocatable for the three-clause contract Materialize implements.
var ErrNotRelocatable = errors.New("the capture was made under a different home")

// ErrWrongPlatform reports that neither the entry's manifest nor a `record` beside it (when the
// caller hands Materialize a reader, MaterializeOptions.PlatformRecords) names the platform asked
// for. A sentinel so a caller can name its own next step: the answer is a capture or build FOR this
// platform, never a retry.
var ErrWrongPlatform = errors.New("the capture is not recorded for this platform")

// MaterializeOptions configures putting one admitted entry into one home.
type MaterializeOptions struct {
	// Entry is the resolved store entry (Store.Resolve). Its Tree is the source and its
	// Root is where the manifest is read from.
	Entry *Entry
	// Home is the destination HOME. Every manifest path is relative to it.
	Home string
	// Stderr receives the copy-fallback report. Nil discards it — and discarding it is a
	// real choice a caller should have to make on purpose, because the report is the only
	// place a machine learns why its materialize cost a gigabyte.
	Stderr io.Writer
	// Sink, when set, takes the copy-fallback report instead of Stderr: the process's one summary
	// (CopySink) names it with every other capture the process copied.
	Sink *CopySink
	// Confined says Home is a directory made for this entry alone, whose program the HOST runs
	// with the user's full authority — the host agent floor's install directory. On top of the
	// entry checks every materialize makes, a confined one requires Home to be absent or empty,
	// keeps every entry inside the capture surfaces, and follows no symlink beneath Home while it
	// writes (confine.go). Never set for a jail's home: macos-user's reaches `.local` through a
	// link a materialize must follow.
	Confined bool
	// Platform is the GOOS/GOARCH the home's programs run on, which the entry's manifest must
	// name. Empty is this process's own (Platform()); the host agent floor passes the platform it
	// installs for, so a floor is judged by one platform throughout.
	Platform string
	// PlatformRecords reads the `record` receipts beside the entry (the same reader selection
	// uses). The store is keyed by content alone (store.go), so bytes admitted for two platforms
	// share one entry whose manifest names the platform admitted FIRST; the platform is a property
	// of each record, not of the entry. When the manifest names another platform than Platform,
	// the materialize proceeds only if one of these records names Platform exactly. Nil judges by
	// the manifest alone.
	PlatformRecords Records
}

// MaterializeResult reports what was put where, and by which mechanism.
//
// The three mechanism counters are the point of the type. A caller that only learns "it
// worked" cannot tell a 3 ms reflink from a 90-second copy of the same tree, and those are
// the two outcomes this subsystem exists to distinguish.
type MaterializeResult struct {
	// Dirs, Files and Symlinks count the manifest entries realized, by kind.
	Dirs, Files, Symlinks int
	// Reflinked, Linked, Copied and Rewritten partition Files by the mechanism that placed
	// them. Reflinked counts a file copy_file_range placed only when its extent map shows its
	// data shared (or it holds no data extent to share); Copied counts every other file it
	// placed. Rewritten is a relocation's file-content rewrite (rewrite.go): new bytes, so no
	// arm of the chain could have placed them, and counted apart so the copy report stays a
	// report about the chain.
	Reflinked, Linked, Copied, Rewritten int
	// RangeCloned is the subset of Reflinked that copy_file_range placed, after FICLONE refused.
	// RangeCopied and RangeUnverified are the subsets of Copied it placed: the first with an
	// extent map showing unshared data, the second with one that could not be read.
	RangeCloned, RangeCopied, RangeUnverified int
	// CopiedBytes is the size of the files counted in Copied.
	CopiedBytes int64
	// RelocatedFrom is the capture home a relocating materialize rewrote references FROM,
	// empty when the destination was the capture home itself. RewrittenLinks counts the
	// symlinks created with a rewritten target; Rewritten above counts the files.
	RelocatedFrom  string
	RewrittenLinks int
	// Bytes is the total size of the files placed — what a copy actually cost, and what a
	// reflink did not. A rewritten file counts the bytes actually written.
	Bytes int64
	// ReflinkRetired, LinkRetired and RangeRetired carry the error that retired each mechanism
	// for this run, empty when it was never needed or never failed. RangeRetired is also set
	// when copy_file_range was demoted below hardlink because a file it placed was not shared. They are the "measured, never
	// assumed" half: a reader can see WHY the chain fell through rather than inferring it
	// from a counter.
	ReflinkRetired, LinkRetired, RangeRetired string
	// SourceFS and DestFS are the filesystems of the store and of the directory the first
	// copied file went into, named only when something had to be copied — the clause the loud
	// report owes its reader.
	SourceFS, DestFS string
}

// Mechanism names the arm that placed the bulk of the files, for a one-line report.
func (r *MaterializeResult) Mechanism() string {
	switch {
	case r.Copied > 0 && r.Copied >= r.Reflinked && r.Copied >= r.Linked:
		return "copy"
	case r.Linked > 0 && r.Linked >= r.Reflinked:
		return "hardlink"
	case r.Reflinked > 0:
		return "reflink"
	case r.Rewritten > 0:
		return "rewrite"
	default:
		return "nothing"
	}
}

// Materialize puts an admitted entry's tree into a home.
//
// IT IS DRIVEN BY THE MANIFEST, not by a walk of the tree, and the reason is the modes. The
// store freezes entry files read-only at admit, so the tree on disk no longer remembers that
// the vendor's binary was 0755 — the manifest, written by the driver BEFORE admission, does.
// A walk would faithfully reproduce the frozen 0555 into every home; the manifest reproduces
// what the installer actually made. (It also creates parents before children for free: the
// manifest is sorted by path, and a parent's path is a prefix of its children's.)
//
// An existing destination FILE or SYMLINK is replaced; an existing DIRECTORY is left exactly
// as it is, mode included — and where the manifest names a directory, a symlink that resolves
// to one IS an existing directory (dirExists). That asymmetry is deliberate: the directories a
// capture names are shared with the rest of the home (`.local`, `.local/bin`,
// `.npm-global/lib`) and stomping their modes would be this function editing a home it was
// only asked to add to, while the files and links are the captured program's own and a stale
// one is what a re-materialize is for.
func Materialize(opts MaterializeOptions) (*MaterializeResult, error) {
	if opts.Entry == nil {
		return nil, errors.New("capture materialize: no entry")
	}
	if opts.Home == "" || !filepath.IsAbs(opts.Home) {
		return nil, fmt.Errorf("capture materialize: home %q must be an absolute path", opts.Home)
	}
	home := filepath.Clean(opts.Home)
	m, err := ReadManifest(opts.Entry.Root)
	if err != nil {
		return nil, fmt.Errorf("capture materialize: %w", err)
	}
	// THE PLATFORM GATE IS HERE AND NOT ONLY IN THE LOOKUP. Whatever chose this entry did
	// so from a receipt; the manifest is the entry's own claim about itself, and a
	// linux/arm64 tree unpacked into a linux/amd64 home is a program that exists and does
	// not run. Checking it twice costs one string compare and removes a whole class of
	// caller bug (§6.3: "captures are per-platform, and only for platforms we can run").
	//
	// THE MANIFEST'S PLATFORM IS THE FIRST ADMISSION'S, NOT THE ENTRY'S. The key is the tree's
	// content alone, so the same bytes admitted for a second platform (a script, which no build
	// changes) land on the existing entry, keep its manifest, and add only a record. A record
	// beside the entry naming the platform asked for is therefore as good as the manifest's own
	// claim; with no reader, or no such record, the gate fails closed as before.
	want := opts.Platform
	if want == "" {
		want = Platform()
	}
	if m.Platform != "" && m.Platform != want && !recordedFor(opts.PlatformRecords, opts.Entry, want) {
		return nil, fmt.Errorf("capture materialize: entry %s is a %s capture and this is %s: %w",
			opts.Entry.Key, m.Platform, want, ErrWrongPlatform)
	}
	// THE ENTRIES ARE A TREE UNDER THE HOME, checked before anything is written (confine.go):
	// the manifest is the capture jail's own account of itself, and an entry that climbs out, or
	// lies beneath a link the same run creates, would otherwise be placed outside the home.
	if err := checkEntries(m.Entries); err != nil {
		return nil, fmt.Errorf("capture materialize: entry %s has a manifest no capture writes: %w",
			opts.Entry.Key, err)
	}
	if opts.Confined {
		if err := checkConfinedManifest(m, home); err != nil {
			return nil, fmt.Errorf("capture materialize: entry %s: %w", opts.Entry.Key, err)
		}
	}
	// THE RELOCATION CONTRACT (Manifest.Relocatable), all three clauses.
	//
	// Clause one is the whole container story and it is the fall-through below: a
	// destination home EQUAL to the capture home ignores Relocatable entirely, because
	// every absolute self-reference in the tree is still correct, and rel stays nil.
	// Clauses two and three are planRelocation: refuse when the record says the entry may
	// not move, and otherwise plan the rewrite of every AbsoluteRefs entry — refusing, too,
	// when any one of them cannot be honored. Both refusals happen HERE, before the first
	// entry is placed. Materializing a tree full of references to a home that does not
	// exist is the one outcome no clause permits.
	var rel *relocation
	if m.Home != "" && filepath.Clean(m.Home) != home {
		var reasons []string
		rel, reasons, err = planRelocation(m, opts.Entry.Tree, home)
		if err != nil {
			return nil, fmt.Errorf("capture materialize: entry %s: %w", opts.Entry.Key, err)
		}
		if len(reasons) > 0 {
			return nil, fmt.Errorf("capture materialize: entry %s was captured under %s and "+
				"cannot be materialized into %s — %s: %w",
				opts.Entry.Key, m.Home, home, strings.Join(reasons, "; "), ErrNotRelocatable)
		}
	}

	res := &MaterializeResult{}
	if rel != nil {
		res.RelocatedFrom = rel.from
	}
	ch := newChain(true, "")
	for _, e := range m.Entries {
		if opts.Confined {
			if err := confinedParents(home, e.Path, e.Kind == KindDir); err != nil {
				return res, fmt.Errorf("capture materialize %s: %w", e.Path, err)
			}
		}
		if err := placeEntry(opts.Entry.Tree, home, e, ch, rel, res); err != nil {
			return res, fmt.Errorf("capture materialize %s: %w", e.Path, err)
		}
	}
	ch.finish(res, opts.Entry.Tree, home)
	if res.Copied > 0 {
		if opts.Sink != nil {
			opts.Sink.add(home, res)
		} else {
			reportCopy(opts.Stderr, opts.Entry, home, res)
		}
	}
	return res, nil
}

// placeEntry realizes one manifest entry under home. rel is the relocation plan, nil when home
// is the capture home.
func placeEntry(tree, home string, e ManifestEntry, ch *chain, rel *relocation, res *MaterializeResult) error {
	p := filepath.FromSlash(e.Path)
	src := filepath.Join(tree, p)
	dst := filepath.Join(home, p)
	switch e.Kind {
	case KindDir:
		// MkdirAll, not Mkdir: a manifest lists every ancestor it captured, but a home
		// may be missing an ancestor the manifest never captured because it already
		// existed at capture time and does not exist here.
		existed := dirExists(dst)
		if err := os.MkdirAll(dst, permOf(e, src, 0o755)); err != nil {
			return err
		}
		if !existed {
			// Mkdir's mode is masked by umask; the home gets the capture's shape.
			if err := os.Chmod(dst, permOf(e, src, 0o755)); err != nil {
				return err
			}
		}
		res.Dirs++
		return nil
	case KindSymlink:
		target := e.Target
		rewritten := false
		if rel != nil {
			if t, ok := rel.links[e.Path]; ok {
				target, rewritten = t, true
			}
		}
		if err := replaceable(dst); err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
		res.Symlinks++
		if rewritten {
			res.RewrittenLinks++
		}
		return nil
	default:
		if err := regularSource(src); err != nil {
			return err
		}
		if rel != nil && rel.content[e.Path] {
			// Not through the chain: see rewrite.go for why a rewritten file is always
			// its own inode, and why it never passes through replaceable (a failed
			// rewrite must leave the old file where it was).
			n, err := rewriteFile(src, dst, permOf(e, src, 0o644), rel.from, rel.to)
			if err != nil {
				return err
			}
			res.Files++
			res.Rewritten++
			res.Bytes += n
			return nil
		}
		if err := replaceable(dst); err != nil {
			return err
		}
		if err := ch.placeFile(src, dst, permOf(e, src, 0o644)); err != nil {
			return err
		}
		res.Files++
		res.Bytes += e.Size
		ch.count(res, dst, e.Size)
		return nil
	}
}

// mechanism identifies which arm of the chain placed the last file.
type mechanism int

const (
	mechReflink mechanism = iota
	// mechRangeClone, mechRangeCopy and mechRangeUnknown are copy_file_range placements, by
	// what the destination's extent map said: shared (or no data to share), unshared, unread.
	mechRangeClone
	mechLink
	mechRangeCopy
	mechRangeUnknown
	mechCopy
)

// chain is the fallback chain, with each arm's verdict remembered FOR THE RUN.
//
// Stickiness is the whole reason this is a type rather than three calls. "Measured, never
// assumed" means the first file is placed by trying reflink for real — but a store and a
// home on ext4 will refuse every single file for the same reason, and paying one failed
// ioctl per file across a 1.2 GB tree of thousands of files is a cost with no information in
// it. So a mechanism that reports "not here" (errCloneUnsupported, EXDEV) is retired, with
// the reason kept for the report; a mechanism that reports a real I/O error is NOT retired,
// because that is a fact about one file and not about the pair of filesystems.
type chain struct {
	reflink, link bool
	// rangeOK is the copy_file_range arm, retired by a "not here" answer. rangeFirst puts it
	// BEFORE hardlink, which it is only when FICLONE was retired by EXDEV — the one refusal
	// copy_file_range can get past, a kernel before 5.18 answering it for two mounts of one
	// filesystem. Any other refusal means the filesystem cannot share extents, and a hardlink
	// costs no bytes where a kernel copy does. A file it places unshared (or unverifiably)
	// demotes it below hardlink for the rest of the run, for the same reason.
	rangeOK, rangeFirst bool
	// reflinkWhy, linkWhy and rangeWhy are the errors that retired each arm — reported, so a
	// human sees the measurement rather than the conclusion.
	reflinkWhy, linkWhy, rangeWhy string
	// last is the arm that placed the most recent file.
	last mechanism
	// copiedDir is the directory the first copied file went into, whose filesystem the copy
	// report names.
	copiedDir string
}

// newChain is a chain with every arm live, except hardlink when link is false (noLinkWhy says
// why).
func newChain(link bool, noLinkWhy string) *chain {
	return &chain{reflink: true, link: link, linkWhy: noLinkWhy, rangeOK: copyRangeAvailable}
}

// placeFile puts one file at dst, trying each arm in turn.
func (c *chain) placeFile(src, dst string, perm fs.FileMode) error {
	if c.reflink {
		err := reflinkOne(src, dst, perm)
		if err == nil {
			c.last = mechReflink
			return nil
		}
		if !errors.Is(err, errCloneUnsupported) {
			return err
		}
		c.reflink = false
		c.reflinkWhy = err.Error()
		c.rangeFirst = errors.Is(err, syscall.EXDEV)
	}
	if c.rangeOK && c.rangeFirst {
		if placed, err := c.placeByRange(src, dst, perm); placed || err != nil {
			return err
		}
	}
	if c.link {
		// NO CHMOD AFTER A HARDLINK: dst and the store entry are one inode, so a chmod
		// here would unfreeze the store's copy for every workspace at once. The
		// materialized file therefore keeps the entry's frozen mode (exec bit intact,
		// write bit dropped) — see the file comment on the two arms' one difference.
		err := hardlinkOne(src, dst)
		if err == nil {
			c.last = mechLink
			return nil
		}
		if !isCrossDevice(err) && !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EMLINK) {
			return err
		}
		c.link = false
		c.linkWhy = err.Error()
	}
	if c.rangeOK {
		if placed, err := c.placeByRange(src, dst, perm); placed || err != nil {
			return err
		}
	}
	if err := copyOne(src, dst, perm); err != nil {
		return err
	}
	c.last = mechCopy
	return nil
}

// placeByRange is the copy_file_range arm: placed is false, with no error and no file left at
// dst, when the arm answered "not here" and is retired for the run.
func (c *chain) placeByRange(src, dst string, perm fs.FileMode) (placed bool, err error) {
	v, err := copyRangeOne(src, dst, perm)
	if err != nil {
		if errors.Is(err, errCopyRangeUnsupported) {
			c.rangeOK = false
			c.rangeWhy = err.Error()
			return false, nil
		}
		return false, err
	}
	switch v {
	case rangeShared, rangeNoData:
		c.last = mechRangeClone
		return true, nil
	case rangeUnshared:
		c.last = mechRangeCopy
	default:
		c.last = mechRangeUnknown
	}
	if c.rangeFirst {
		c.rangeFirst = false
		how := "and its extents could not be read"
		if v == rangeUnshared {
			how = "without sharing its extents"
		}
		c.rangeWhy = "copy_file_range placed " + src + " " + how
	}
	return true, nil
}

// count adds the file just placed at dst, of size bytes, to res under the arm that placed it.
func (c *chain) count(res *MaterializeResult, dst string, size int64) {
	switch c.last {
	case mechReflink:
		res.Reflinked++
		return
	case mechRangeClone:
		res.Reflinked++
		res.RangeCloned++
		return
	case mechLink:
		res.Linked++
		return
	case mechRangeCopy:
		res.RangeCopied++
	case mechRangeUnknown:
		res.RangeUnverified++
	}
	res.Copied++
	res.CopiedBytes += size
	if c.copiedDir == "" {
		c.copiedDir = filepath.Dir(dst)
	}
}

// finish records the chain's retirements in res and, when anything was copied, the two
// filesystems the copy report names: the store's, and that of the directory the first copy
// went into (dest's when unknown). dest itself is not always the right one: a home's surfaces
// are separate mounts, which may sit on another filesystem than the home's root.
func (c *chain) finish(res *MaterializeResult, tree, dest string) {
	res.ReflinkRetired, res.LinkRetired, res.RangeRetired = c.reflinkWhy, c.linkWhy, c.rangeWhy
	if res.Copied == 0 {
		return
	}
	dir := c.copiedDir
	if dir == "" {
		dir = dest
	}
	res.SourceFS, res.DestFS = fsName(tree), fsName(dir)
}

// reflinkOne and hardlinkOne are the two O(1) arms, behind package vars so a test can force
// the chain down its lower steps. reflinkOne is the platform's reflinkFile: FICLONE on Linux
// (clone_linux.go), clonefile(2) on macOS (clone_darwin.go).
//
// A SEAM RATHER THAN A FILESYSTEM FIXTURE, because the property under test is the FALLBACK,
// and arranging for a real ext4 (no reflink) and a real second mount (no hardlink) inside a
// unit test would mean requiring root and two loopback filesystems to assert a branch. The
// real mechanisms are measured where they can be — the integration cell and the premise test
// in materialize_test.go, clone_linux_test.go on btrfs, and on macOS clone_darwin_test.go — and
// the chain's ORDER and stickiness are measured here. Only the last two FAIL when reflinkOne
// stops reflinking; the others accept any mechanism or skip.
var (
	reflinkOne  = reflinkFile
	hardlinkOne = func(src, dst string) error { return os.Link(src, dst) }
	// copyRangeOne is the kernel copy arm: copy_file_range(2) on Linux (copyrange_linux.go),
	// "not here" everywhere else.
	copyRangeOne = copyRangeFile
)

// errCopyRangeUnsupported reports that copy_file_range cannot work for this pair, which
// retires the arm for the run, as errCloneUnsupported retires reflink.
var errCopyRangeUnsupported = errors.New("copy_file_range is not supported here")

// copyRangeVerdict is what the destination's extent map says about a file copy_file_range
// placed (copyrange_linux.go, extentVerdict).
type copyRangeVerdict int

const (
	// rangeShared: every data extent of the destination is shared — a reflink.
	rangeShared copyRangeVerdict = iota
	// rangeNoData: the destination holds no data extent of its own (empty, or btrfs inline
	// data kept in its metadata), so there was nothing a reflink could share; FICLONE leaves
	// the same file behind.
	rangeNoData
	// rangeUnshared: some data extent is not shared — the kernel copied it.
	rangeUnshared
	// rangeUnknown: the extent map could not be read.
	rangeUnknown
)

// copyOne duplicates the bytes in user space. The arm that is always correct and never cheap.
//
// The writer and reader are wrapped so io.Copy cannot hand the copy to os.File.ReadFrom, which
// on Linux tries copy_file_range itself: that is the arm above, which retired or was demoted
// for a reason, and a copy this arm reports must be one it made.
func copyOne(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(struct{ io.Writer }{out}, struct{ io.Reader }{in}); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, perm)
}

// replaceable removes whatever is at dst so a file or symlink can be created there.
//
// A DIRECTORY IS REFUSED rather than removed. A capture that says "this path is a file" and
// a home that says "this path is a directory full of things" disagree about something this
// function cannot adjudicate, and `os.RemoveAll` on the home's side of that disagreement is
// how a materialize would delete a user's data.
func replaceable(dst string) error {
	fi, err := os.Lstat(dst)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.IsDir() {
		return fmt.Errorf("%s is a directory in this home and a file in the capture — "+
			"refusing to remove it", dst)
	}
	return os.Remove(dst)
}

// dirExists reports whether dst is already a directory, so a materialize can leave an
// existing home directory's mode alone.
//
// IT FOLLOWS A SYMLINK, and that is the macos-user home. That backend's account home reaches
// the installed-program surfaces through links into the workspace sidecar
// (docs/reference/macos-user-home-tiers.md, `.local` -> <ws>/.yolo/home/local), so the manifest's
// `.local` directory lands on a link. The link resolves to a directory the home already has.
// Treating it as absent would chmod the sidecar through the link: an edit to a directory the
// materialize was only asked to add to, and, where the sandbox user does not own that
// directory, an EPERM that fails the whole materialize. (Who owns it is NOT MEASURED: the
// bootstrap creates it as the sandbox user when it is missing, but a workspace another backend
// or the host already populated has the workspace owner's.)
func dirExists(dst string) bool {
	fi, err := os.Stat(dst)
	return err == nil && fi.IsDir()
}

// permOf is the manifest's recorded mode, falling back to the SOURCE's when the manifest
// carries none.
//
// The fallback matters for exactly one thing and it is the important one: the source's mode
// has been frozen read-only by admit, so falling back means a file that would have been 0755
// arrives 0555. That is degraded but not broken (the exec bit survives freezeTree), and it
// only happens for a manifest field the schema says is always present — belt to the braces of
// a version boundary that already refuses anything it does not understand.
func permOf(e ManifestEntry, src string, def fs.FileMode) fs.FileMode {
	if e.Mode != "" {
		if n, err := strconv.ParseUint(strings.TrimPrefix(e.Mode, "0"), 8, 32); err == nil {
			return fs.FileMode(n).Perm()
		}
	}
	if fi, err := os.Lstat(src); err == nil {
		return fi.Mode().Perm()
	}
	return def
}

// reportCopy is the LOUD half of the copy fallback.
//
// It is loud because a silent copy is indistinguishable from the thing this subsystem
// promises: the launch still works, the program still runs, and the only symptom is that
// every workspace on the machine quietly holds its own gigabyte. Naming the two filesystems
// is what makes the message actionable — "ext2/3/4" is the whole diagnosis, and the reader's
// next move (a btrfs/XFS store, or accepting the cost) follows from it directly.
func reportCopy(w io.Writer, entry *Entry, home string, res *MaterializeResult) {
	if w == nil {
		return
	}
	where := ""
	if res.SourceFS != "" || res.DestFS != "" {
		where = fmt.Sprintf(" — the store is on %s and this home is on %s",
			orUnknown(res.SourceFS), orUnknown(res.DestFS))
	}
	why := res.ReflinkRetired
	if why == "" {
		why = "reflink was not attempted"
	}
	if res.RangeRetired != "" {
		why += "; " + res.RangeRetired
	}
	kernel := ""
	if res.RangeCopied > 0 {
		kernel += fmt.Sprintf(" %d of them were copied by the kernel (copy_file_range): their "+
			"extents are not shared with the store.", res.RangeCopied)
	}
	if res.RangeUnverified > 0 {
		kernel += fmt.Sprintf(" %d of them were cloned or copied by the kernel "+
			"(copy_file_range): their extents could not be read to tell which.", res.RangeUnverified)
	}
	fmt.Fprintf(w, "yolo: capture %s was COPIED into %s: %d of %d files (%d bytes) could be "+
		"neither reflinked nor hardlinked%s (%s).%s Those bytes are this workspace's own, and "+
		"every other workspace will pay for them again.\n",
		entry.Key, home, res.Copied, res.Files, res.CopiedBytes, where, why, kernel)
}

func orUnknown(s string) string {
	if s == "" {
		return "an unknown filesystem"
	}
	return s
}

// recordedFor reports whether a `record` beside entry, read by read and keyed to it, names platform
// exactly. Nil read, an unreadable log, or no such record is false: the platform gate fails closed.
func recordedFor(read Records, entry *Entry, platform string) bool {
	if read == nil || platform == "" {
		return false
	}
	recs, err := read(entry.Root)
	if err != nil {
		return false
	}
	for _, r := range recs {
		if r.Platform == platform && r.namesEntry(entry.Key) {
			return true
		}
	}
	return false
}
