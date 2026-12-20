package packsrc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// HostCheckCoalesceTTL is how long, on the store's clock, a successful remote check answers ordinary
// launches on this host without another upstream probe (HLC-D1). Explicit acts, fresh-boundary checks,
// local checkout reads and failed fetches never use it.
const HostCheckCoalesceTTL = 15 * time.Second

// Coalesce outcomes, the value of the preparation.check coalesce attribute (HLC-D5).
const (
	CoalesceHitTTL          = "hit_ttl"
	CoalesceHitSingleflight = "hit_singleflight"
	CoalesceMiss            = "miss"
	CoalesceBypass          = "bypass"
)

// hostStamp is the atomic record of one successful remote check, keyed by hostCoalesceKey.
type hostStamp struct {
	Repo        string    `json:"repo"`
	Ref         string    `json:"ref"`
	Remote      bool      `json:"remote_tracking"`
	ProbeTags   bool      `json:"probe_tags"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
	// MirrorStamp is the mirror's observed fetch stamp (stampAt) after the check: a stamp whose mirror
	// has since been fetched by another path no longer matches and is not reused.
	MirrorStamp int64 `json:"mirror_stamp"`
}

// hostCoalesceKey is the canonical 16-byte hex digest of (storeDir, repo, ref, remoteTracking, probeTags).
// probeTags is part of the key: a check that asked the remote for tags answers a different question from a
// branch fetch that did not, so a stamp from one must never satisfy the other.
func hostCoalesceKey(storeDir, repo, ref string, mode fetchMode) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%t\x00%t", canonicalStoreDir(storeDir), repo, ref, mode.remoteTracking, mode.probeTags)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// canonicalStoreDir resolves storeDir to one absolute, symlink-free spelling, so relative and absolute
// paths to the same store share a lock and stamp. A path that cannot be resolved keeps its cleaned absolute form.
func canonicalStoreDir(storeDir string) string {
	abs, err := filepath.Abs(storeDir)
	if err != nil {
		return filepath.Clean(storeDir)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

func (s *Store) hostStampPath(key string) string {
	return filepath.Join(s.Dir, "checks", "coalesce-"+key+".json")
}

func (s *Store) hostLockPath(key string) string {
	return filepath.Join(s.Dir, "locks", "check-coalesce-"+key+".lock")
}

// localCheckoutRepo reports whether repo names a checkout on this machine (a file:// URL or a path), whose
// reads are never TTL-coalesced: a branch moved locally must be seen at once.
func localCheckoutRepo(repo string) bool {
	if strings.HasPrefix(repo, "file://") {
		return true
	}
	return !strings.Contains(repo, "://") && !scpLike(repo) && repo != ""
}

// hostStampValid reports a stamp for (repo, ref) completed within HostCheckCoalesceTTL of now, whose mirror
// still exists and still shows the observed fetch stamp. Any read error is a miss.
func (s *Store) hostStampValid(key, repo, ref string, mode fetchMode, now time.Time, observed int64) bool {
	data, err := os.ReadFile(s.hostStampPath(key))
	if err != nil {
		return false
	}
	var st hostStamp
	if err := json.Unmarshal(data, &st); err != nil || st.Repo != repo || st.Ref != ref ||
		st.Remote != mode.remoteTracking || st.ProbeTags != mode.probeTags {
		return false
	}
	age := now.Sub(st.CompletedAt)
	if age < 0 || age >= HostCheckCoalesceTTL {
		return false
	}
	return st.MirrorStamp == observed && mirrorExists(s.mirrorPath(repo))
}

// writeHostStamp atomically persists a successful check's stamp (CreateTemp, Sync, Rename).
func (s *Store) writeHostStamp(key string, st hostStamp) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	path := s.hostStampPath(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".coalesce-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// hostCoalesced runs fetch at most once per host for (repo, ref, remoteTracking) within HostCheckCoalesceTTL.
// It is hostCoalescedObserved with a fetch that reports no separately sampled mirror stamp: the stamp recorded
// is observe()'s value after the fetch, and a fetch error or a nil error both count as a remote check.
func (s *Store) hostCoalesced(ctx context.Context, repo, ref string, mode fetchMode, waiting func(string),
	observe func() int64, fetch func() error) (outcome string, ran bool, err error) {
	return s.hostCoalescedObserved(ctx, repo, ref, mode, waiting, observe, func() (int64, bool, error) {
		if err := fetch(); err != nil {
			return 0, false, err
		}
		return observe(), true, nil
	})
}

// hostCoalescedObserved is the host singleflight and TTL rule (HLC-D1). A fresh stamp answers with hit_ttl
// without running fetch. Otherwise the host lock serializes callers: a peer that stamped while this caller
// waited answers with hit_singleflight. Otherwise fetch runs under the host lock. fetch reports the mirror's
// observed stamp as sampled under the mirror lock, and whether its run was a remote check that may be
// stamped (cacheable). Only a successful, cacheable run writes a stamp. A failed or non-cacheable run
// never writes one. Lock and stamp I/O errors degrade to running fetch uncoalesced. A cancelled wait returns
// the context error and runs nothing. ran reports whether fetch ran.
func (s *Store) hostCoalescedObserved(ctx context.Context, repo, ref string, mode fetchMode, waiting func(string),
	observe func() int64, fetch func() (int64, bool, error)) (outcome string, ran bool, err error) {
	if s.Dir == "" {
		_, _, ferr := fetch()
		return CoalesceBypass, true, ferr
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return CoalesceMiss, false, err
	}
	key := hostCoalesceKey(s.Dir, repo, ref, mode)
	if s.hostStampValid(key, repo, ref, mode, s.now(), observe()) {
		return CoalesceHitTTL, false, nil
	}
	lockMode := pidlock.Mode{Wait: true, Cancel: ctx.Done()}
	var onWait func(int)
	if waiting != nil {
		onWait = func(int) { waiting("waiting for another yolo to check " + repo + " on this host") }
	}
	lockStart := time.Now()
	lock, lerr := pidlock.Acquire(s.hostLockPath(key), lockMode, onWait)
	if s.CoalesceLockObserve != nil {
		s.CoalesceLockObserve(time.Since(lockStart))
	}
	if lerr != nil {
		if ctx.Err() != nil {
			return CoalesceMiss, false, fmt.Errorf("%w: %w", ctx.Err(), lerr)
		}
		if errors.Is(lerr, pidlock.ErrCanceled) {
			return CoalesceMiss, false, lerr
		}
		// A lock I/O error never fails the launch: run the check uncoalesced.
		_, _, ferr := fetch()
		return CoalesceMiss, true, ferr
	}
	defer lock.Release()
	if err := ctx.Err(); err != nil {
		// Cancellation that raced the lock's release runs nothing.
		return CoalesceMiss, false, err
	}
	if s.hostStampValid(key, repo, ref, mode, s.now(), observe()) {
		return CoalesceHitSingleflight, false, nil
	}
	started := s.now()
	observed, cacheable, ferr := fetch()
	if ferr != nil || !cacheable {
		return CoalesceMiss, true, ferr
	}
	// A stamp write error only costs the reuse: the check itself succeeded.
	_ = s.writeHostStamp(key, hostStamp{Repo: repo, Ref: ref, Remote: mode.remoteTracking, ProbeTags: mode.probeTags,
		StartedAt: started, CompletedAt: s.now(), MirrorStamp: observed})
	return CoalesceMiss, true, nil
}

// observeCoalesce reports one coalesce outcome to the store's observer when one is set (HLC-D5).
func (s *Store) observeCoalesce(outcome string) {
	if s.CoalesceObserve != nil {
		s.CoalesceObserve(outcome)
	}
}
