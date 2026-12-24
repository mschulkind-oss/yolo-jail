// Package capture is the machine-local content-addressed store for INSTALL CAPTURES —
// program-delivery.md §6.3's *"run the installer once, capture the delta, and from then on the
// capture is the package"*.
//
// store.go is the store itself: the layout, admission, offline resolution, and the completion
// marker that makes a half-written entry detectable. Nothing here runs an installer or knows what
// a pack is; it is handed a finished tree and decides where it lives and under what name.
//
// # Layout
//
//	<CapturesDir>/staging/<id>/            scratch for a capture IN FLIGHT
//	<CapturesDir>/entries/<key>/
//	    tree/                              the captured delta, UNPACKED
//	    .yolo-capture-complete             written LAST
//
// The entry root holds yolo's metadata and `tree/` holds the vendor's bytes, so materialization
// can hardlink the tree WHOLESALE without a list of yolo's own files to skip — and slice 2's
// manifest has an obvious place to live that is not inside the thing it describes.
//
// The tree is stored UNPACKED, not as a tar. The design's pipeline line reads "delta → tar+hash",
// but its own *materialize* verb reads "unpack/hardlink", and hardlinking is the point: you cannot
// hardlink out of a tarball, and a tar would have to be unpacked per workspace, which is the
// per-workspace copy this store exists to delete. (There is also no tar code in this repo to reuse.)
//
// # Three properties copied from packsrc.Store
//
// internal/packsrc/store.go is the same shape one problem over — a machine-wide store of fetched
// third-party content that a launch must resolve offline — and its discipline is copied here
// deliberately rather than re-invented:
//
//  1. TWO STAGES. Nothing is ever built inside entries/. A capture is assembled under staging/ and
//     ADMITTED by os.Rename. staging/ lives INSIDE the store on purpose: a rename is atomic and
//     free only within one filesystem, and these entries are gigabytes (claude: 1.2 GB, measured
//     2026-09-03). Admit refuses a staged tree from anywhere else rather than silently copying.
//  2. THE COMPLETION MARKER IS WRITTEN LAST. A process killed mid-admit leaves a tree that reads
//     as ABSENT — Resolve checks the marker and nothing else — and the next Admit clears it and
//     redoes it. A partial install materialized into a home would be worse than no capture at all.
//  3. RESOLVE IS STRICTLY OFFLINE. It never fetches, and a miss is an error naming the act that
//     would fix it. The download is precisely the thing the store exists to have already done.
//
// # And one property that is this store's own
//
// ENTRY FILES ARE CHMOD'D READ-ONLY AT ADMIT, and files are NEVER deduped within the store. A
// materialized file is a hardlink to the entry's inode: it is not a copy of the running program's
// bytes, it IS them. An installer or self-updater that opened one for write would corrupt every
// workspace on the machine at once, silently. Dropping `w` does not make that impossible — an
// owner can chmod it back — but it turns a silent corruption into an error at the moment of the
// write. Directories keep their write bit, because GC has to be able to unlink the entry.
package capture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/treedigest"
)

const (
	autoNamespaceLeaf = "auto"
	entriesLeaf       = "entries"
	stagingLeaf       = "staging"
	treeLeaf          = "tree"
	locksLeaf         = "locks"
	gcLeaf            = "gc"
	obligationsLeaf   = "obligations"
	pinsLeaf          = "pins"
	useLeaf           = "use"
	retiringLeaf      = "retiring"

	// completeMarker is the last thing Admit writes, and the only thing Resolve reads to
	// decide an entry exists. Named after packsrc's .yolo-pack-complete, which does the same
	// job for a checked-out pack tree.
	completeMarker = ".yolo-capture-complete"
)

// ErrNotCaptured reports that the store holds no COMPLETE entry for a key — either nothing was
// ever admitted under it, or an admit was interrupted before its marker landed. The two are
// deliberately the same answer: a torn entry is not a degraded entry, it is an absent one.
//
// It is a sentinel so the launcher's materialize branch can fall through to today's download on a
// miss (program-delivery.md §6.3: capture is additive, and the fallback is not removable
// without a ruling), while a caller that requires a capture can report the wrapped message as-is.
var ErrNotCaptured = errors.New("no capture entry in the store")

// Store is an install-capture store rooted at Dir (paths.CapturesDir()).
//
// Constructed by the caller with an explicit Dir, like packsrc.Store, so a test never has to
// arrange for the process $HOME to be somewhere safe to write gigabytes.
type Store struct {
	// Dir is the store root. Every path this type touches is under it — including the
	// staging area, which is what makes admission a rename.
	Dir string
	// InNamespace removes a path from inside the container runtime's user namespace, where the
	// subordinate uids a rootless capture leaves on disk are the user's own, and so the only place
	// they can be unlinked from. Nil when no such helper is wired: Store.Stage then names the
	// `podman unshare` command itself instead of clearing the dir (clearStaging).
	InNamespace func(dir string) error

	// faults is a test seam for metadata-write and removal failures (ENOSPC, a crash
	// between steps). Nil in production.
	faults *storeFaults
}

// Entry is an admitted capture.
type Entry struct {
	// Key is the content address: the first 16 hex chars of sha256 over the tree's canonical
	// digest (see Key).
	Key string
	// Root is <Dir>/entries/<key> — the entry directory, holding yolo's metadata.
	Root string
	// Tree is <Root>/tree — the captured delta as an ordinary directory tree, ready to be
	// hardlinked into a home. Its files are read-only; see the package comment.
	Tree string
	// Digest is the CANONICAL TREE DIGEST the Key was computed from — the full
	// treedigest.Of output, of which Key is hex(sha256(·))[:16].
	//
	// SET BY ADMIT, EMPTY FROM RESOLVE, and that asymmetry is the honest one: admission
	// walks the tree to compute the key, so it has the digest in hand for free, while a
	// resolve reads one marker file and re-deriving the digest there would mean walking
	// gigabytes to answer a question nothing on that path asked. A caller that needs it
	// after a resolve must ask for it (treedigest.Of) and know what it is paying.
	Digest string
}

// Key is the store key for a canonical digest: hex(sha256(x))[:16].
//
// This is image.ImageStoreKey's convention, reused rather than re-decided — one key shape across
// the repo's content-addressed dirs means a human reading `entries/3f2a…` and `roots/3f2a…` does
// not have to ask whether they mean the same kind of thing.
func Key(digest string) string { return DigestHash(digest)[:16] }

// DigestHash is the FULL sha256 of a canonical tree digest, hex-encoded — the 64-character
// string of which Key is the first 16.
//
// Both are written into a capture receipt: Key is what a human looks up under entries/, and
// this is the whole hash, so neither has to be re-derived from the other to be checked.
func DigestHash(digest string) string {
	sum := sha256.Sum256([]byte(digest))
	return hex.EncodeToString(sum[:])
}

// KeyForTree is the key a tree would be admitted under: Key over the tree's canonical digest
// (internal/treedigest — relative paths, entry kinds, exec bits, file bytes, and symlink targets
// read by readlink rather than followed).
//
// The canonical digest IS the "file manifest" §6.3's receipt tuple names, hashed rather than
// stored: two installs that produce byte-identical trees are one capture, and an install whose
// binary merely lost its exec bit is a different one.
func KeyForTree(root string) (string, error) {
	d, err := treedigest.Of(root)
	if err != nil {
		return "", err
	}
	return Key(d), nil
}

// AutoDir is the root of the automatic-GC-managed namespace under s.Dir.
// Older non-cooperating binaries only touch <s.Dir>/entries and <s.Dir>/staging,
// so isolating new admissions here prevents uncoordinated access or mutation (P6).
func (s *Store) AutoDir() string { return filepath.Join(s.Dir, autoNamespaceLeaf) }

// AutoEntryDir is the automatic-namespace directory an entry with this key occupies.
func (s *Store) AutoEntryDir(key string) string {
	return filepath.Join(s.AutoDir(), entriesLeaf, key)
}

// LegacyEntryDir is the legacy-namespace directory an entry with this key occupies.
func (s *Store) LegacyEntryDir(key string) string {
	return filepath.Join(s.Dir, entriesLeaf, key)
}

// IsLegacyEntry reports whether key exists only as a legacy entry outside the
// automatic-GC-managed namespace.
func (s *Store) IsLegacyEntry(key string) bool {
	if validSegment(key) != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(s.AutoEntryDir(key), completeMarker)); err == nil {
		return false
	}
	_, err := os.Stat(filepath.Join(s.LegacyEntryDir(key), completeMarker))
	return err == nil
}

// EntryDir is the directory an entry with this key occupies: the automatic namespace
// by default, or the legacy namespace when a complete/existing legacy entry lives there
// and none exists in the automatic namespace.
func (s *Store) EntryDir(key string) string {
	autoDir := s.AutoEntryDir(key)
	if _, err := os.Stat(filepath.Join(autoDir, completeMarker)); err == nil {
		return autoDir
	}
	legacyDir := s.LegacyEntryDir(key)
	if _, err := os.Stat(filepath.Join(legacyDir, completeMarker)); err == nil {
		return legacyDir
	}
	if _, err := os.Stat(autoDir); err == nil {
		return autoDir
	}
	if _, err := os.Stat(legacyDir); err == nil {
		return legacyDir
	}
	return autoDir
}

// StagingDir is the scratch directory for a capture in flight, whether or not it exists.
func (s *Store) StagingDir(id string) string { return filepath.Join(s.AutoDir(), stagingLeaf, id) }

// clearStaging removes dir, or the refusal naming the command that does.
//
// A rootless podman capture that extracted a vendor archive as root leaves the archive's uid on the
// files, a subordinate uid on the host, and the store's owner cannot unlink them. InNamespace is
// the one way through; when it is not wired, or it fails, the refusal names `podman unshare` so the
// next capture does not stop on a bare unlinkat error every time.
func (s *Store) clearStaging(dir string) error {
	err := os.RemoveAll(dir)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if s.InNamespace != nil {
		if nerr := s.InNamespace(dir); nerr == nil {
			if rerr := os.RemoveAll(dir); rerr == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("capture staging: %s, an unfinished capture an earlier run left, "+
		"holds files that are not yours to remove (%w) — on a rootless podman an installer "+
		"that extracts a vendor archive as root leaves the archive's uid behind; remove the "+
		"staging dir with `podman unshare rm -rf %s`", dir, err, dir)
}

// Stage creates an EMPTY scratch directory for a capture in flight and returns it.
//
// Any leftover from an interrupted capture under the same id is cleared first: a redo that
// inherited a dead run's files would admit an entry whose key describes a tree no single installer
// run ever produced.
//
// The returned path is inside the store, which is the whole reason this method exists rather than
// a caller reaching for os.MkdirTemp: see the package comment on admission being a rename.
func (s *Store) Stage(id string) (string, error) {
	if err := validSegment(id); err != nil {
		return "", fmt.Errorf("capture staging id: %w", err)
	}
	dir := s.StagingDir(id)
	if err := s.clearStaging(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// Admit moves a finished tree out of staging and into the store under the key its own content
// dictates, returning the entry. The staged tree is consumed either way — renamed away on a fresh
// admit, removed on a repeat.
//
// The caller does not choose the key. Passing one in would make it possible to file a tree under
// an address that does not describe it, and every later slice (materialize, GC) trusts that the
// address and the bytes agree.
//
// Idempotent, and idempotent WITHOUT touching the existing entry: a re-admit of an identical tree
// returns the entry already on disk rather than rebuilding it, because a workspace may be holding
// one of those inodes by hardlink and swapping it out would be a silent version change under a
// running program.
func (s *Store) Admit(staged string) (*Entry, error) {
	entry, pub, err := s.admit(context.Background(), staged, staged, false, nil, nil)
	if pub != nil {
		_ = pub.Release()
	}
	return entry, err
}

// AdmitEntry admits a whole ENTRY-SHAPED staging directory — `<staged>/tree` plus whatever
// metadata sits beside it (the capture manifest, and the receipt a later act appends) — as
// one rename, returning the entry.
//
// It exists because Admit alone cannot keep the completion marker's promise for anything
// but the tree. Admit renames `tree/` in and writes the marker LAST, so a caller that then
// moved the manifest up beside it would have a window in which the entry reads COMPLETE and
// its manifest is not there yet — small, harmless today (nothing on the materialize path
// reads the manifest), and exactly the kind of "it cannot happen in practice" that the
// two-stage discipline exists to not rely on. Moving the whole directory closes it by
// construction: everything the driver produced arrives together or not at all.
//
// The key is still computed from the TREE and only the tree. Metadata beside it must not
// change the content address, or a manifest whose Home string differed would file identical
// vendor bytes under a second key.
func (s *Store) AdmitEntry(staged string) (*Entry, error) {
	return s.AdmitEntryGuarded(context.Background(), staged, nil)
}

// AdmitEntryGuarded prepares immutable bytes before entering a caller's short
// selected-input publication guard. The guard must call commit exactly once on
// success. Nil preserves the historical explicit-capture route.
func (s *Store) AdmitEntryGuarded(ctx context.Context, staged string, guard func(func() error) error) (*Entry, error) {
	tree := TreeDir(staged)
	if fi, err := os.Lstat(tree); err != nil {
		return nil, fmt.Errorf("capture admit: %s is not entry-shaped (no tree/): %w", staged, err)
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("capture admit: %s is not a directory", tree)
	}
	entry, pub, err := s.admit(ctx, staged, tree, true, guard, nil)
	if pub != nil {
		_ = pub.Release()
	}
	return entry, err
}

// AdmitEntryValidated checks the metadata that will actually survive admission under
// the CAS lock, before publication. Duplicate bytes never replace canonical metadata.
// Validation and lock waits remain outside the caller's short publication guard.
func (s *Store) AdmitEntryValidated(ctx context.Context, staged string, validate func(*Manifest) error, guard func(func() error) error) (*Entry, error) {
	if validate == nil {
		return nil, fmt.Errorf("yolo could not store this capture: no check of its metadata was supplied. This is a yolo bug; report it at the issues page with `yolo --version`")
	}
	entry, pub, err := s.admit(ctx, staged, TreeDir(staged), true, guard, validate)
	if pub != nil {
		_ = pub.Release()
	}
	return entry, err
}

// AdmitEntryWithPublication admits an entry-shaped staged directory and returns
// the active publication obligation so the caller can keep it held until receipt
// append and consumer-reference establishment complete (P2).
func (s *Store) AdmitEntryWithPublication(ctx context.Context, staged string, validate func(*Manifest) error, guard func(func() error) error) (*Entry, *Obligation, error) {
	tree := TreeDir(staged)
	if fi, err := os.Lstat(tree); err != nil {
		return nil, nil, fmt.Errorf("capture admit: %s is not entry-shaped (no tree/): %w", staged, err)
	} else if !fi.IsDir() {
		return nil, nil, fmt.Errorf("capture admit: %s is not a directory", tree)
	}
	return s.admit(ctx, staged, tree, true, guard, validate)
}

// admit is the shared body of Admit and AdmitEntry.
//
// `staged` is the directory RENAMED into the store, `digestOf` is the tree whose content
// decides the key, and `whole` says which of the two shapes this is: for Admit they are the
// same path and the tree lands INSIDE a freshly-made entry dir; for AdmitEntry the staged
// dir already IS the entry (tree plus metadata) and becomes the entry dir itself. That is
// the whole difference between the two.
func (s *Store) admit(ctx context.Context, staged, digestOf string, whole bool, guard func(func() error) error, validate func(*Manifest) error) (*Entry, *Obligation, error) {
	stagingRoot := filepath.Join(s.AutoDir(), stagingLeaf)
	if !within(stagingRoot, staged) {
		return nil, nil, fmt.Errorf("yolo could not store this capture: its files (%s) are not under %s. "+
			"Storing moves a capture's files, so files outside the store would be copied in full. "+
			"Build the capture in a folder yolo made for it, then store it", staged, stagingRoot)
	}
	if fi, err := os.Lstat(digestOf); err != nil {
		return nil, nil, fmt.Errorf("capture admit: %w", err)
	} else if !fi.IsDir() {
		return nil, nil, fmt.Errorf("capture admit: staged tree %s is not a directory", digestOf)
	}
	if whole {
		if err := refuseHostOwnedMetadata(staged); err != nil {
			return nil, nil, err
		}
	}
	// The staging root is yolo's own, reached as the OS does, so a user's link to the store or the
	// state directory is followed; below it is the capture jail's workspace, where no link is
	// (BG-D23).
	digest, err := treedigest.OfBelow(stagingRoot, digestOf, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("capture admit: digesting %s: %w", digestOf, err)
	}
	key := Key(digest)
	// Separate identities can produce identical bytes; serialize the CAS rename by
	// content address too, without holding any selection guard while waiting.
	lock, err := pidlock.Acquire(filepath.Join(s.locksDir(), "entry-"+key+".lock"), pidlock.Mode{Wait: true, Bound: 20 * time.Minute, Cancel: ctx.Done()}, nil)
	if err != nil {
		return nil, nil, err
	}
	defer lock.Release()
	if err := freezeTree(digestOf); err != nil {
		return nil, nil, fmt.Errorf("capture admit: making staged tree read-only: %w", err)
	}
	entryPath := s.AutoEntryDir(key)
	duplicate := entryComplete(entryPath)
	if validate != nil {
		canonical := staged
		if duplicate {
			canonical = entryPath
		}
		m, err := ReadManifest(canonical)
		if err != nil {
			return nil, nil, err
		}
		if err := validate(m); err != nil {
			return nil, nil, fmt.Errorf("yolo could not store this capture: the metadata it kept does not fit this install. Capture the program again (%w)", err)
		}
	}
	if !duplicate {
		if err := s.clearIncompleteEntry(entryPath); err != nil {
			return nil, nil, err
		}
		if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
			return nil, nil, err
		}
		if !whole {
			if err := os.MkdirAll(entryPath, 0o755); err != nil {
				return nil, nil, err
			}
		}
	}
	// Register the publication obligation under the retirement fence before committing
	// admission or running the caller's guard, so a paused admission before receipt
	// attribution is protected against concurrent retirement (P2).
	pub, err := s.BeginPublication(ctx, key, "admit")
	if err != nil {
		return nil, nil, err
	}
	// Same-key re-admission supersedes any retirement intent: the entry is being published
	// again, and a resumed retirement must not delete the new payload. The entry lock is held.
	if err := s.supersedeRetirement(key); err != nil {
		_ = pub.Release()
		return nil, nil, err
	}
	var entry *Entry
	commit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if duplicate {
			entry = &Entry{Key: key, Root: entryPath, Tree: TreeDir(entryPath), Digest: digest}
			_ = s.RecordVerifiedUse(ctx, key)
			return nil
		}
		var err error
		entry, err = s.commitAdmission(staged, key, digest, whole)
		return err
	}
	if guard == nil {
		err = commit()
	} else {
		err = guard(commit)
	}
	if err != nil {
		_ = pub.Release()
		return nil, nil, err
	}
	if entry == nil {
		_ = pub.Release()
		return nil, nil, errors.New("yolo could not store this capture: the step that publishes it did not run. Run the capture again")
	}
	if duplicate {
		if err := os.RemoveAll(staged); err != nil {
			_ = pub.Release()
			return nil, nil, err
		}
	}
	// An admit can change which complete entry is the newest exact match, so every mark goes.
	if err := s.clearExactMarks(); err != nil {
		_ = pub.Release()
		return nil, nil, err
	}
	return entry, pub, nil
}

// hostOwnedNames are the names beside an entry's tree that only the HOST writes, after admission:
// the record receipts that selection and the materialize's platform gate trust, and the
// completion marker that alone says the entry exists. A proto-entry is the out directory a capture
// or build jail filled, so one that already holds either was written by the installer or build
// under capture — a forged record, or a marker that commitAdmission would write through.
var hostOwnedNames = []string{ReceiptsName, completeMarker}

// refuseHostOwnedMetadata refuses an entry-shaped staged directory that holds any hostOwnedNames,
// in any form (Lstat: a link counts too), before anything is digested, locked or renamed.
func refuseHostOwnedMetadata(staged string) error {
	for _, name := range hostOwnedNames {
		if _, err := os.Lstat(filepath.Join(staged, name)); err == nil {
			return fmt.Errorf("capture admit: %s holds %s, which only yolo writes beside an admitted "+
				"entry — the installer or build that ran in the capture jail wrote it into its out "+
				"directory, so nothing was stored; change that installer or build so it writes nothing "+
				"outside its home, then run the capture or build again", staged, name)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("capture admit: checking %s for %s: %w — nothing was stored", staged, name, err)
		}
	}
	return nil
}

func (s *Store) clearIncompleteEntry(entry string) error {
	// Absent, or a previous admit died partway. Start clean: a torn entry silently kept would
	// be an installer's half-written state presented as a package.
	if err := os.RemoveAll(entry); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			// Files in it are not the store owner's: an older yolo's capture on a rootless
			// podman left them a container user's (ownership.go), and only that user
			// namespace can delete them. Every capture of the same bytes stops here until
			// they are gone, so the message names the command that removes them.
			return fmt.Errorf("capture admit: %s, an unfinished entry an earlier capture left, "+
				"holds files that are not yours to remove (%w) — an older yolo's capture on a rootless "+
				"podman left them owned by a container user; remove the entry with "+
				"`podman unshare rm -rf %s`", entry, err, entry)
		}
		return err
	}
	return nil
}

func (s *Store) commitAdmission(staged, key, digest string, whole bool) (*Entry, error) {
	entry := s.AutoEntryDir(key)
	dest := entry
	if !whole {
		// A bare tree: the entry directory is ours to create, and the tree lands inside it.
		dest = TreeDir(entry)
	}
	if whole {
		// BEFORE the rename and BEFORE the marker: an entry-shaped capture that reaches the store
		// without a usable manifest is one every copy would abort on, so it is not stored.
		if err := manifestUsable(staged); err != nil {
			return nil, fmt.Errorf("capture admit: %s has no usable capture manifest, so nothing was stored: %w", staged, err)
		}
	}
	if err := os.Rename(staged, dest); err != nil {
		return nil, fmt.Errorf("capture admit: moving %s into the store: %w", staged, err)
	}
	tree := TreeDir(entry)
	// LAST, always: everything above is redoable, and the marker is the only claim that it
	// all happened. Written through writeMeta, the same atomic write the manifest uses.
	if err := s.writeMeta(filepath.Join(entry, completeMarker), []byte(key+"\n")); err != nil {
		return nil, err
	}
	_ = s.RecordVerifiedUse(context.Background(), key)
	return &Entry{Key: key, Root: entry, Tree: tree, Digest: digest}, nil
}

// Resolve returns the COMPLETE entry for a key, using only what is already on disk.
//
// Strictly offline, and it never fetches: this is the materialize path, which runs per workspace
// and must not turn into a surprise download halfway through a launch. A miss — nothing admitted,
// or an admit interrupted before its marker — is ErrNotCaptured, wrapped in a message naming the
// act that would fix it.
//
// The marker AND a usable manifest are checked (entryComplete). The marker is written last, after
// the manifest is durable, so a marker over an empty or torn manifest is a crash state this check
// refuses: it reads as absent, and the next admit rebuilds it.
func (s *Store) Resolve(key string) (*Entry, error) {
	autoEntry := s.AutoEntryDir(key)
	if entryComplete(autoEntry) {
		return &Entry{Key: key, Root: autoEntry, Tree: TreeDir(autoEntry)}, nil
	}
	legacyEntry := s.LegacyEntryDir(key)
	if entryComplete(legacyEntry) {
		return &Entry{Key: key, Root: legacyEntry, Tree: TreeDir(legacyEntry)}, nil
	}
	return nil, fmt.Errorf("capture %s is not in the store at %s — run `yolo capture <bin>` "+
		"to make one: %w", key, s.Dir, ErrNotCaptured)
}

// Complete reports whether e's completion marker is still in place: whether the entry is still in
// the store. A reap removes the marker FIRST (reapEntry), so a copy of e's tree checked with this
// AFTER it ends is a copy of a whole entry whenever this says true — the one check a reader needs
// that, unlike a materialize into a jail, has no vendor installer to fall back to when an entry is
// reaped under it (docs/reference/patched-forks.md PF-D51: the host floor's copy of a patched fork's
// build, whose move reaps every build no running jail was handed).
func (e *Entry) Complete() bool {
	if e == nil || e.Root == "" {
		return false
	}
	return entryComplete(e.Root)
}

// entryComplete reports whether the entry directory root is complete: its completion marker is
// present AND its capture manifest is usable. The manifest half is what a marker alone cannot
// promise — a crash or a second writer can leave the marker over an empty or torn manifest, and
// every copy of the entry reads that manifest.
func entryComplete(root string) bool {
	if _, err := os.Stat(filepath.Join(root, completeMarker)); err != nil {
		return false
	}
	return manifestUsable(root) == nil
}

// EntryKeys lists the keys of every COMPLETE entry in the store, sorted.
//
// AN ABSENT STORE IS AN EMPTY ONE, not an error: a machine that has never captured anything
// is the normal state, and the materialize path's whole contract is to fall through quietly
// to the vendor installer when there is nothing here.
//
// This is what makes "which entry holds <bin> for <platform>?" answerable at all. The store
// is content-addressed, so nothing can COMPUTE a key from a program name; the answer lives in
// each entry's own receipt (ReceiptsPath) and is found by scanning. That is deliberate, and
// materialize.go's caller states the reasoning: the question is asked once per workspace per
// program, from a cold install branch, so a handful of small file reads is cheaper than an
// index that GC and admit would both have to keep true.
func (s *Store) EntryKeys() ([]string, error) {
	seen := map[string]bool{}
	for _, entriesDir := range []string{
		filepath.Join(s.AutoDir(), entriesLeaf),
		filepath.Join(s.Dir, entriesLeaf),
	} {
		ents, err := os.ReadDir(entriesDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, e := range ents {
			if !e.IsDir() || seen[e.Name()] {
				continue
			}
			if !entryComplete(filepath.Join(entriesDir, e.Name())) {
				continue
			}
			seen[e.Name()] = true
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, nil
}

// freezeTree drops the write bits from every REGULAR FILE in the tree.
//
// Files only. Directories keep `w` so the entry stays removable (GC unlinks whole entries), and
// symlinks are skipped entirely — os.Chmod follows them, so chmod-ing a link would reach through
// to whatever it points at, which for a captured installer is frequently a file outside the tree.
func freezeTree(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		return os.Chmod(path, info.Mode().Perm()&^0o222)
	})
}

// within reports whether path is dir itself or lies beneath it, lexically.
func within(dir, path string) bool {
	dir = filepath.Clean(dir)
	path = filepath.Clean(path)
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// validSegment rejects anything that is not a single, non-traversing path component, so a
// caller-supplied id can never address a directory outside the staging area.
func validSegment(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsRune(id, filepath.Separator) ||
		strings.Contains(id, "/") {
		return fmt.Errorf("%q must be a single path segment", id)
	}
	return nil
}
