package capture

// Resumable capture retirement (P1, P2, P5).
//
// ONE protocol deletes a capture entry, for every caller — manual `yolo prune`,
// PruneSupersededCaptures, a patched fork's writer retirement, and any automatic pass:
//
//	protected publication → available → durably retiring → payload removed → completed bookkeeping
//
//   - available: the entry has a completion marker and nothing protects it. Under the
//     retirement fence every protection is rechecked (obligations, pins, external keys).
//   - durably retiring: still under the fence, an intent record is written to
//     gc/retiring/<key>.json BEFORE anything is deleted, and only then is the completion
//     marker removed. A failed intent write (ENOSPC) refuses to proceed: nothing was deleted.
//   - payload removed: tree/ is removed in bounded batches under the entry's own lock, so a
//     same-key re-admission (which holds that lock) can never race the removal. A call that
//     runs out of budget leaves the intent in place; the next call resumes.
//   - completed bookkeeping: the intent record is deleted only after the tree is verified
//     gone. Receipts and the manifest beside the tree survive.
//
// The intent's key, generation, start time and manifest digest never change across restarts.
// A resume proceeds only when the intent still names this key, the manifest still matches
// the one recorded, and no protection has appeared. A re-admission of the same key deletes
// the intent (supersedeRetirement), so the new payload is never removed.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// ErrRetirementIdentity reports that a durable retirement intent no longer matches the
// entry it names, so the payload is retained rather than removed (P1).
var ErrRetirementIdentity = errors.New("capture retire: the retirement record does not match the entry on disk, so nothing was removed")

// storeFaults is the test seam behind Store.faults.
type storeFaults struct {
	// writeMeta fails a durable metadata write (intent, cursor) before it happens.
	writeMeta func(path string) error
	// remove fails a single removal (marker, tree member, intent) before it happens.
	remove func(path string) error
}

func (s *Store) writeMeta(path string, data []byte) error {
	if s.faults != nil && s.faults.writeMeta != nil {
		if err := s.faults.writeMeta(path); err != nil {
			return err
		}
	}
	return atomicWriteFile(path, data, 0o644)
}

func (s *Store) removeOne(path string) error {
	if s.faults != nil && s.faults.remove != nil {
		if err := s.faults.remove(path); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

type retireProvenance struct {
	ManifestSHA string `json:"manifest_sha256,omitempty"`
	ReceiptsSHA string `json:"receipts_sha256,omitempty"`
}

type retiringRecord struct {
	Key        string           `json:"key"`
	PID        int              `json:"pid"`
	StartedAt  time.Time        `json:"started_at"`
	Generation string           `json:"generation,omitempty"`
	Provenance retireProvenance `json:"provenance"`
	Passes     int              `json:"passes,omitempty"`
	UpdatedAt  time.Time        `json:"updated_at,omitempty"`
}

// RetireResult is what one retirement call did.
type RetireResult struct {
	// Authorized is true when protections held clear and a durable intent covers the removal.
	Authorized bool
	// Resumed is true when an intent from an earlier call was continued.
	Resumed bool
	// Done is true when the payload is gone and the bookkeeping is complete.
	Done bool
	// Ops is the filesystem operations spent removing payload this call.
	Ops int
}

func fileSHA(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Store) retiringPath(key string) string { return filepath.Join(s.retiringDir(), key+".json") }

func (s *Store) entryLockPath(key string) string {
	return filepath.Join(s.locksDir(), "entry-"+key+".lock")
}

// readRetiring reads key's intent. found is false when none exists; a malformed intent is an
// error, which retains the entry.
func (s *Store) readRetiring(key string) (retiringRecord, bool, error) {
	data, err := os.ReadFile(s.retiringPath(key))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return retiringRecord{}, false, nil
		}
		return retiringRecord{}, false, err
	}
	var rec retiringRecord
	if jerr := json.Unmarshal(data, &rec); jerr != nil || rec.Key == "" {
		return retiringRecord{}, false, fmt.Errorf("capture retire: malformed retirement record for %s", key)
	}
	return rec, true, nil
}

// supersedeRetirement drops key's intent because the entry was published again.
func (s *Store) supersedeRetirement(key string) error {
	if err := s.removeOne(s.retiringPath(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("capture admit: clearing the retirement record for %s: %w", key, err)
	}
	return nil
}

// protectedUnderFence reports whether anything protects key. Any error retains (P1).
func (s *Store) protectedUnderFence(key string, opts RetireOptions) (bool, error) {
	if active, err := s.activeObligationsFor(key); err != nil || active {
		return true, err
	}
	if pinned, err := s.IsPinned(key); err != nil || pinned {
		return true, err
	}
	if opts.ProtectedKeys != nil {
		protected, err := opts.ProtectedKeys()
		if err != nil {
			return true, err
		}
		if protected[key] {
			return true, nil
		}
	}
	return false, nil
}

// RetireEntry retires key through the guarded protocol and reports whether it was authorized
// (and so retired, or left durably retiring when opts.Budget ran out). Legacy entries are
// conservatively retained (P6).
func (s *Store) RetireEntry(ctx context.Context, key string, opts RetireOptions) (bool, error) {
	res, err := s.RetireEntryBudgeted(ctx, key, opts)
	return res.Authorized, err
}

// RetireEntryBudgeted is RetireEntry reporting how far the retirement got.
func (s *Store) RetireEntryBudgeted(ctx context.Context, key string, opts RetireOptions) (RetireResult, error) {
	var res RetireResult
	if err := validSegment(key); err != nil {
		return res, fmt.Errorf("capture retire: %w", err)
	}
	if s.IsLegacyEntry(key) {
		return res, nil
	}
	dir := s.AutoEntryDir(key)
	marker := filepath.Join(dir, completeMarker)
	var rec retiringRecord
	err := s.withFence(ctx, func() error {
		existing, found, rerr := s.readRetiring(key)
		if rerr != nil {
			return rerr
		}
		if _, serr := os.Lstat(dir); errors.Is(serr, fs.ErrNotExist) {
			if !found {
				return nil
			}
			// The entry is gone altogether: only the bookkeeping is left.
			if err := s.removeOne(s.retiringPath(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			res.Authorized, res.Done = true, true
			return nil
		} else if serr != nil {
			return serr
		}
		_, merr := os.Stat(marker)
		markerPresent := merr == nil
		if merr != nil && !errors.Is(merr, fs.ErrNotExist) {
			return merr
		}
		protected, perr := s.protectedUnderFence(key, opts)
		if perr != nil {
			return perr
		}
		switch {
		case found && markerPresent && protected:
			// Available again and protected: the retirement is cancelled, the entry stays.
			return s.supersedeRetirement(key)
		case found && !markerPresent:
			if existing.Key != key || existing.Provenance.ManifestSHA != fileSHA(ManifestPath(dir)) {
				return ErrRetirementIdentity
			}
			if protected {
				return nil
			}
			rec = existing
			res.Resumed = true
		case found:
			rec = existing
			res.Resumed = true
		default:
			if !markerPresent || protected {
				// No intent and no marker is an unexplained tree (P1); retain it.
				return nil
			}
			rec = retiringRecord{
				Key:        key,
				PID:        os.Getpid(),
				StartedAt:  time.Now().UTC(),
				Generation: newObligationID(),
				Provenance: retireProvenance{
					ManifestSHA: fileSHA(ManifestPath(dir)),
					ReceiptsSHA: fileSHA(ReceiptsPath(dir)),
				},
			}
		}
		rec.Passes++
		rec.UpdatedAt = time.Now().UTC()
		data, merr2 := json.Marshal(rec)
		if merr2 != nil {
			return merr2
		}
		// The durable write comes first: if it fails nothing has been deleted.
		if werr := s.writeMeta(s.retiringPath(key), data); werr != nil {
			return fmt.Errorf("capture retire: recording retirement of %s: %w — nothing was removed", key, werr)
		}
		if rerr := s.removeOne(marker); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return rerr
		}
		res.Authorized = true
		return nil
	})
	if err != nil || !res.Authorized || res.Done {
		return res, err
	}

	// Payload removal, serialized against admission by the entry's own lock.
	lock, err := pidlock.Acquire(s.entryLockPath(key), pidlock.NoWait, nil)
	if err != nil {
		if errors.Is(err, pidlock.ErrHeld) {
			return res, nil // an admission holds it; the intent stays and the next call resumes
		}
		return res, err
	}
	defer lock.Release()
	cur, found, rerr := s.readRetiring(key)
	if rerr != nil {
		return res, rerr
	}
	if !found || cur.Generation != rec.Generation {
		res.Authorized = false // superseded by a re-admission
		return res, nil
	}
	if _, serr := os.Stat(marker); serr == nil {
		res.Authorized = false
		return res, nil
	}
	budget := opts.Budget
	if budget <= 0 {
		budget = math.MaxInt
	}
	r := &remover{s: s, left: budget}
	tree := TreeDir(dir)
	empty, rmErr := r.removeTree(tree)
	res.Ops = budget - r.left
	if budget == math.MaxInt {
		res.Ops = r.spent
	}
	if rmErr != nil {
		return res, s.explainRemoval(tree, rmErr)
	}
	if !empty {
		return res, nil
	}
	if err := s.removeOne(s.retiringPath(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	res.Done = true
	return res, nil
}

func (s *Store) explainRemoval(tree string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("capture retire: %s holds files that are not yours to remove (%w) — "+
			"on a rootless podman, remove them with `podman unshare rm -rf %s`; the retirement resumes afterwards", tree, err, tree)
	}
	return err
}

// remover removes a tree in operations-bounded steps.
type remover struct {
	s     *Store
	left  int
	spent int
}

func (r *remover) spend() bool {
	if r.left <= 0 {
		return false
	}
	r.left--
	r.spent++
	return true
}

// removeTree removes root, spending at most the remaining budget. It reports whether root is
// gone. A rootless permission failure retries once from inside the user namespace.
func (r *remover) removeTree(root string) (bool, error) {
	empty, err := r.removeDir(root)
	if err != nil && errors.Is(err, fs.ErrPermission) && r.s.InNamespace != nil {
		if nerr := r.s.InNamespace(root); nerr == nil {
			if _, serr := os.Lstat(root); errors.Is(serr, fs.ErrNotExist) {
				return true, nil
			}
		}
	}
	return empty, err
}

func (r *remover) removeDir(path string) (bool, error) {
	if !r.spend() {
		return false, nil
	}
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	if !fi.IsDir() {
		if err := r.s.removeOne(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		return true, nil
	}
	for {
		if !r.spend() {
			return false, nil
		}
		f, err := os.Open(path)
		if err != nil {
			return false, err
		}
		n := r.left
		if n > 64 {
			n = 64
		}
		if n < 1 {
			_ = f.Close()
			return false, nil
		}
		names, rerr := f.Readdirnames(n)
		_ = f.Close()
		if rerr != nil && len(names) == 0 && !errors.Is(rerr, io.EOF) {
			return false, rerr
		}
		if len(names) == 0 {
			if !r.spend() {
				return false, nil
			}
			if err := r.s.removeOne(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			return true, nil
		}
		sort.Strings(names)
		for _, name := range names {
			child := filepath.Join(path, name)
			cfi, lerr := os.Lstat(child)
			if lerr != nil {
				if errors.Is(lerr, fs.ErrNotExist) {
					continue
				}
				return false, lerr
			}
			if cfi.IsDir() {
				gone, derr := r.removeDir(child)
				if derr != nil || !gone {
					return false, derr
				}
				continue
			}
			if !r.spend() {
				return false, nil
			}
			if err := r.s.removeOne(child); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
		}
	}
}

// RetiringKeys lists the keys with a durable retirement intent, sorted.
func (s *Store) RetiringKeys() ([]string, error) {
	ents, err := os.ReadDir(s.retiringDir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok && !e.IsDir() && !strings.HasPrefix(e.Name(), ".tmp-") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ResumeRetirements continues every durable retirement intent through the guarded protocol,
// so an interrupted retirement is finished by whichever caller runs next (P5). It returns
// the keys it authorized. A key that cannot continue is retained, not an error for the rest.
func (s *Store) ResumeRetirements(ctx context.Context, opts RetireOptions) ([]string, error) {
	keys, err := s.RetiringKeys()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, key := range keys {
		res, rerr := s.RetireEntryBudgeted(ctx, key, opts)
		if rerr != nil {
			if cerr := ctx.Err(); cerr != nil {
				return out, cerr
			}
			continue
		}
		if res.Authorized {
			out = append(out, key)
		}
	}
	return out, nil
}
