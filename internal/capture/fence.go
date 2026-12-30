package capture

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// DefaultUseCoalesceWindow is the minimum interval between verified-use timestamp
// writes for the same capture key, keeping GC metadata bounded.
const DefaultUseCoalesceWindow = time.Hour

// ObligationKind identifies whether an active fence obligation is a producer
// publication (P2) or a cooperative reader (P3).
type ObligationKind string

const (
	ObligationPublication ObligationKind = "publication"
	ObligationReader      ObligationKind = "reader"
)

type obligationRecord struct {
	ID        string         `json:"id"`
	Kind      ObligationKind `json:"kind"`
	Key       string         `json:"key"`
	Reason    string         `json:"reason,omitempty"`
	PID       int            `json:"pid"`
	CreatedAt time.Time      `json:"created_at"`
}

// Obligation is an active cooperative protection held under the retirement fence.
// Callers must call Release once attribution/consumer-reference establishment (P2)
// or reader materialization/handoff (P3) completes.
type Obligation struct {
	store *Store
	id    string
	key   string
	noop  bool
}

// ID returns the unique obligation identifier.
func (o *Obligation) ID() string {
	if o == nil {
		return ""
	}
	return o.id
}

// Key returns the protected capture key.
func (o *Obligation) Key() string {
	if o == nil {
		return ""
	}
	return o.key
}

// Release removes the obligation under the retirement fence. It is idempotent and
// safe to call on a nil or no-op obligation.
func (o *Obligation) Release() error {
	if o == nil || o.noop || o.store == nil || o.id == "" {
		return nil
	}
	err := o.store.withFence(context.Background(), func() error {
		p := filepath.Join(o.store.obligationsDir(), o.id+".json")
		if rerr := os.Remove(p); rerr != nil && !os.IsNotExist(rerr) {
			return rerr
		}
		return nil
	})
	o.id = ""
	return err
}

// PinRecord is a durable exact-key retention promise (GC-D4).
type PinRecord struct {
	Key       string    `json:"key"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// VerifiedUse reports the last verified use of a capture key.
// Missing or malformed use evidence has Known == false (unknown, never ancient).
type VerifiedUse struct {
	Known bool
	Time  time.Time
}

type useRecord struct {
	Key    string    `json:"key"`
	UsedAt time.Time `json:"used_at"`
}

// RetireOptions supplies external/consumer protection checks evaluated under the
// retirement fence, and the bound on one retirement call's filesystem work.
type RetireOptions struct {
	// Budget bounds the filesystem operations (directory reads, lstats, unlinks and
	// rmdirs) one call spends removing an entry's payload; 0 is unbounded. An entry
	// that outgrows it is left durably retiring and resumes on the next call.
	Budget int
	// ProtectedKeys returns keys currently protected by external/consumer pointers
	// (such as lazy handed keys, good builds, or current pointers). An error
	// conservatively retains all entries (P1).
	ProtectedKeys func() (map[string]bool, error)
}

func (s *Store) locksDir() string       { return filepath.Join(s.AutoDir(), locksLeaf) }
func (s *Store) fenceLockPath() string  { return filepath.Join(s.locksDir(), "retirement-fence.lock") }
func (s *Store) gcDir() string          { return filepath.Join(s.AutoDir(), gcLeaf) }
func (s *Store) obligationsDir() string { return filepath.Join(s.gcDir(), obligationsLeaf) }
func (s *Store) pinsDir() string        { return filepath.Join(s.gcDir(), pinsLeaf) }
func (s *Store) useDir() string         { return filepath.Join(s.gcDir(), useLeaf) }
func (s *Store) retiringDir() string    { return filepath.Join(s.gcDir(), retiringLeaf) }

func isReadOnlyFS(err error) bool {
	return errors.Is(err, syscall.EROFS) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, fs.ErrPermission)
}

func (s *Store) withFence(ctx context.Context, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	lock, err := pidlock.Acquire(s.fenceLockPath(), pidlock.Mode{
		Wait:   true,
		Bound:  5 * time.Minute,
		Cancel: ctx.Done(),
	}, nil)
	if err != nil {
		return err
	}
	defer lock.Release()
	return fn()
}

func newObligationID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d-%s", time.Now().UTC().UnixNano(), hex.EncodeToString(b[:]))
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	// Synced before the rename, so a crash leaves the old file or the whole new one, never a
	// torn one under the final name.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// BeginPublication registers a durable publication obligation for key under the
// retirement fence (P2), spanning admission through receipt append and consumer
// reference establishment.
func (s *Store) BeginPublication(ctx context.Context, key, reason string) (*Obligation, error) {
	if err := validSegment(key); err != nil {
		return nil, fmt.Errorf("capture publication obligation: %w", err)
	}
	id := newObligationID()
	rec := obligationRecord{
		ID:        id,
		Kind:      ObligationPublication,
		Key:       key,
		Reason:    reason,
		PID:       os.Getpid(),
		CreatedAt: time.Now().UTC(),
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	if err := s.withFence(ctx, func() error {
		return atomicWriteFile(filepath.Join(s.obligationsDir(), id+".json"), data, 0o644)
	}); err != nil {
		return nil, err
	}
	return &Obligation{store: s, id: id, key: key}, nil
}

// BeginRead registers a cooperative reader obligation for key under the retirement
// fence (P3) after verifying the entry is complete and not retiring.
// On a read-only filesystem (such as an in-jail :ro mount), it returns a no-op
// obligation so read-only materialization continues.
func (s *Store) BeginRead(ctx context.Context, key, reason string) (*Obligation, error) {
	if err := validSegment(key); err != nil {
		return nil, fmt.Errorf("capture reader obligation: %w", err)
	}
	if isReadOnlyCapturesStore(s.Dir) {
		if _, err := s.Resolve(key); err != nil {
			return nil, err
		}
		return &Obligation{store: s, key: key, noop: true}, nil
	}
	id := newObligationID()
	rec := obligationRecord{
		ID:        id,
		Kind:      ObligationReader,
		Key:       key,
		Reason:    reason,
		PID:       os.Getpid(),
		CreatedAt: time.Now().UTC(),
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	var noop bool
	err = s.withFence(ctx, func() error {
		if _, rerr := s.Resolve(key); rerr != nil {
			return rerr
		}
		if _, serr := os.Stat(filepath.Join(s.retiringDir(), key+".json")); serr == nil {
			return fmt.Errorf("capture %s is retiring: %w", key, ErrNotCaptured)
		} else if serr != nil && !os.IsNotExist(serr) {
			return serr
		}
		return atomicWriteFile(filepath.Join(s.obligationsDir(), id+".json"), data, 0o644)
	})
	if err != nil {
		if isReadOnlyFS(err) {
			if _, rerr := s.Resolve(key); rerr != nil {
				return nil, rerr
			}
			noop = true
			return &Obligation{store: s, key: key, noop: noop}, nil
		}
		return nil, err
	}
	return &Obligation{store: s, id: id, key: key}, nil
}

// Pin records a durable pin for key under the retirement fence (GC-D4).
func (s *Store) Pin(ctx context.Context, key, reason string) error {
	if err := validSegment(key); err != nil {
		return fmt.Errorf("capture pin: %w", err)
	}
	data, err := json.Marshal(PinRecord{
		Key:       key,
		Reason:    reason,
		CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	return s.withFence(ctx, func() error {
		return atomicWriteFile(filepath.Join(s.pinsDir(), key+".json"), data, 0o644)
	})
}

// Unpin removes the durable pin for key under the retirement fence.
func (s *Store) Unpin(ctx context.Context, key string) error {
	if err := validSegment(key); err != nil {
		return fmt.Errorf("capture unpin: %w", err)
	}
	return s.withFence(ctx, func() error {
		err := os.Remove(filepath.Join(s.pinsDir(), key+".json"))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

// IsPinned reports whether key has a durable pin. Malformed or unreadable pin
// files conservatively report true with an error (P1).
func (s *Store) IsPinned(key string) (bool, error) {
	if err := validSegment(key); err != nil {
		return false, err
	}
	p := filepath.Join(s.pinsDir(), key+".json")
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return true, err
	}
	var rec PinRecord
	if err := json.Unmarshal(data, &rec); err != nil || rec.Key != key {
		return true, fmt.Errorf("malformed pin record for %s", key)
	}
	return true, nil
}

// PinnedKeys returns all durably pinned keys. Any malformed pin entry marks its
// key as protected and returns an error so callers retain conservatively.
func (s *Store) PinnedKeys() (map[string]bool, error) {
	out := map[string]bool{}
	entries, err := os.ReadDir(s.pinsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		key := e.Name()[:len(e.Name())-len(".json")]
		data, rerr := os.ReadFile(filepath.Join(s.pinsDir(), e.Name()))
		if rerr != nil {
			out[key] = true
			return out, rerr
		}
		var rec PinRecord
		if jerr := json.Unmarshal(data, &rec); jerr != nil || rec.Key == "" {
			out[key] = true
			return out, fmt.Errorf("malformed pin record %s", e.Name())
		}
		out[rec.Key] = true
	}
	return out, nil
}

// RecordVerifiedUse records a coalesced verified-use timestamp for key under the
// retirement fence using DefaultUseCoalesceWindow.
func (s *Store) RecordVerifiedUse(ctx context.Context, key string) error {
	return s.RecordVerifiedUseAt(ctx, key, time.Now().UTC(), DefaultUseCoalesceWindow)
}

// RecordVerifiedUseAt records a verified-use timestamp for key under the
// retirement fence, coalescing writes within coalesce. It never modifies or
// truncates canonical receipts or manifests.
func (s *Store) RecordVerifiedUseAt(ctx context.Context, key string, at time.Time, coalesce time.Duration) error {
	if err := validSegment(key); err != nil {
		return fmt.Errorf("capture verified use: %w", err)
	}
	if isReadOnlyCapturesStore(s.Dir) {
		return nil
	}
	at = at.UTC()
	p := filepath.Join(s.useDir(), key+".json")
	err := s.withFence(ctx, func() error {
		if existing := readVerifiedUseFile(p, key); existing.Known {
			if coalesce > 0 && !at.Before(existing.Time) && at.Sub(existing.Time) < coalesce {
				return nil
			}
		}
		data, merr := json.Marshal(useRecord{Key: key, UsedAt: at})
		if merr != nil {
			return merr
		}
		return atomicWriteFile(p, data, 0o644)
	})
	if isReadOnlyFS(err) {
		return nil
	}
	return err
}

// ReadVerifiedUse returns the persisted verified-use timestamp for key.
// Missing or malformed use evidence returns Known: false (unknown, never ancient).
func (s *Store) ReadVerifiedUse(key string) VerifiedUse {
	if validSegment(key) != nil {
		return VerifiedUse{}
	}
	return readVerifiedUseFile(filepath.Join(s.useDir(), key+".json"), key)
}

// HasVerifiedUseFile reports whether gc/use/<key>.json exists on disk (even if malformed).
func (s *Store) HasVerifiedUseFile(key string) (bool, error) {
	if err := validSegment(key); err != nil {
		return false, err
	}
	_, err := os.Lstat(filepath.Join(s.useDir(), key+".json"))
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return true, err
}

// FallbackVerifiedUse returns verified use from a managed auto/entries/<key> entry's
// .yolo-capture-complete mtime when gc/use/<key>.json is absent and the entry has a
// valid completion marker, manifest, and receipt naming key. Malformed use records,
// legacy entries, and historical receipt timestamps are never used.
func (s *Store) FallbackVerifiedUse(key string, records Records) VerifiedUse {
	if validSegment(key) != nil || s.IsLegacyEntry(key) {
		return VerifiedUse{}
	}
	if exists, err := s.HasVerifiedUseFile(key); err != nil || exists {
		return VerifiedUse{}
	}
	dir := s.AutoEntryDir(key)
	markerPath := filepath.Join(dir, completeMarker)
	info, err := os.Lstat(markerPath)
	if err != nil || !info.Mode().IsRegular() || info.ModTime().IsZero() {
		return VerifiedUse{}
	}
	markerData, err := os.ReadFile(markerPath)
	if err != nil || strings.TrimSpace(string(markerData)) != key {
		return VerifiedUse{}
	}
	if _, err := ReadManifest(dir); err != nil {
		return VerifiedUse{}
	}
	if records == nil {
		return VerifiedUse{}
	}
	recs, err := records(dir)
	if err != nil {
		return VerifiedUse{}
	}
	hasReceipt := false
	for _, r := range recs {
		if r.Key == key {
			hasReceipt = true
			break
		}
	}
	if !hasReceipt {
		return VerifiedUse{}
	}
	return VerifiedUse{Known: true, Time: info.ModTime().UTC()}
}

// BackfillVerifiedUse persists gc/use/<key>.json from the entry's completion marker
// mtime when gc/use/<key>.json is absent and the managed entry has a valid completion
// marker, manifest, and receipt naming key. Legacy entries and existing (including
// malformed) use records are never mutated.
func (s *Store) BackfillVerifiedUse(ctx context.Context, key string, records Records) error {
	u := s.FallbackVerifiedUse(key, records)
	if !u.Known {
		return nil
	}
	p := filepath.Join(s.useDir(), key+".json")
	err := s.withFence(ctx, func() error {
		if exists, err := s.HasVerifiedUseFile(key); err != nil || exists {
			return err
		}
		data, merr := json.Marshal(useRecord{Key: key, UsedAt: u.Time})
		if merr != nil {
			return merr
		}
		return atomicWriteFile(p, data, 0o644)
	})
	if isReadOnlyFS(err) {
		return nil
	}
	return err
}

func readVerifiedUseFile(path, key string) VerifiedUse {
	data, err := os.ReadFile(path)
	if err != nil {
		return VerifiedUse{}
	}
	var rec useRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return VerifiedUse{}
	}
	if rec.Key != key || rec.UsedAt.IsZero() {
		return VerifiedUse{}
	}
	return VerifiedUse{Known: true, Time: rec.UsedAt.UTC()}
}

func (s *Store) activeObligationsFor(key string) (bool, error) {
	entries, err := os.ReadDir(s.obligationsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return true, err
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(s.obligationsDir(), e.Name()))
		if rerr != nil {
			if os.IsNotExist(rerr) {
				continue
			}
			return true, rerr
		}
		var rec obligationRecord
		if jerr := json.Unmarshal(data, &rec); jerr != nil || rec.Key == "" {
			return true, fmt.Errorf("malformed obligation record %s", e.Name())
		}
		if rec.Key == key {
			return true, nil
		}
	}
	return false, nil
}
