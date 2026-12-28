package sharedartifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// DefaultMaxBytes is the 50 GiB pin-aware LRU cache cap per OQ-SDA1.
	DefaultMaxBytes int64 = 50 << 30

	// DefaultConnectTimeout is the 30-second HTTP connect timeout per SDA-D8.
	DefaultConnectTimeout = 30 * time.Second

	completeMarkerName = ".artifact-complete"
)

// DefaultRetryDelays defines the 3-retry exponential backoff (1s, 4s, 16s) per SDA-D8.
var DefaultRetryDelays = []time.Duration{
	1 * time.Second,
	4 * time.Second,
	16 * time.Second,
}

// DigestMismatchError is returned when downloaded bytes do not match the expected sha256 (SDA-D8).
type DigestMismatchError struct {
	Expected string `json:"expected"`
	Observed string `json:"observed"`
}

func (e *DigestMismatchError) Error() string {
	return fmt.Sprintf("sha256 digest mismatch: expected %s, observed %s (staged file deleted)", e.Expected, e.Observed)
}

// ArtifactRecord is persisted in .artifact-complete inside each CAS entry.
type ArtifactRecord struct {
	Digest     string    `json:"digest"`
	Tier       TierName  `json:"tier"`
	SizeBytes  int64     `json:"size_bytes"`
	Entries    int       `json:"entries"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// EnsureRequest describes an artifact materialization request.
type EnsureRequest struct {
	Ref      string
	URL      string
	SHA256   string
	Format   ArchiveFormat
	TierHint string
	JailID   string
	Approved bool
}

// EnsureResult describes the materialized CAS artifact.
type EnsureResult struct {
	Digest     string     `json:"digest"`
	Tier       TierName   `json:"tier"`
	Path       string     `json:"path"`
	SizeBytes  int64      `json:"size_bytes"`
	CacheHit   bool       `json:"cache_hit"`
	Pinned     bool       `json:"pinned"`
	TrustClass TrustClass `json:"trust_class"`
}

// EvictResult summarizes a pin-aware LRU eviction pass.
type EvictResult struct {
	TotalBytesBefore int64    `json:"total_bytes_before"`
	TotalBytesAfter  int64    `json:"total_bytes_after"`
	EvictedDigests   []string `json:"evicted_digests,omitempty"`
	EvictedBytes     int64    `json:"evicted_bytes"`
	PinnedSkipped    int      `json:"pinned_skipped"`
}

// StoreStatus summarizes current cache bytes, records, and active pins (SDA-D9).
type StoreStatus struct {
	TotalBytes    int64               `json:"total_bytes"`
	MaxBytes      int64               `json:"max_bytes"`
	Artifacts     []ArtifactRecord    `json:"artifacts"`
	PinnedDigests map[string][]string `json:"pinned_digests"`
}

type flightCall struct {
	done chan struct{}
	res  EnsureResult
	err  error
}

// FetchFunc downloads an artifact URL into dstWriter. When nil on Store,
// Store uses its HTTPClient with DefaultRetryDelays.
type FetchFunc func(ctx context.Context, rawURL string, dst io.Writer) error

// Store is the single-writer, content-addressed shared artifact store (SDA-D6).
type Store struct {
	Tiers       TierConfig
	MaxBytes    int64
	Limits      ExtractLimits
	HTTPClient  *http.Client
	RetryDelays []time.Duration
	Fetch       FetchFunc
	Now         func() time.Time

	mu       sync.Mutex
	inFlight map[string]*flightCall
}

// NewStore constructs a Store with settled SDA-D8 and OQ-SDA1 defaults.
func NewStore(tiers TierConfig) *Store {
	return &Store{
		Tiers:    tiers,
		MaxBytes: DefaultMaxBytes,
		Limits:   ExtractLimits{}.withDefaults(),
		HTTPClient: &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout: DefaultConnectTimeout,
				}).DialContext,
			},
		},
		RetryDelays: append([]time.Duration(nil), DefaultRetryDelays...),
		Now:         func() time.Time { return time.Now().UTC() },
		inFlight:    make(map[string]*flightCall),
	}
}

func (s *Store) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func (s *Store) maxBytes() int64 {
	if s != nil && s.MaxBytes > 0 {
		return s.MaxBytes
	}
	return DefaultMaxBytes
}

func (s *Store) retryDelays() []time.Duration {
	if s != nil && s.RetryDelays != nil {
		return s.RetryDelays
	}
	return DefaultRetryDelays
}

// Ensure materializes an artifact into its resolved storage tier, deduplicating
// concurrent fetches via singleflight and a per-digest host flock (SDA-D6).
func (s *Store) Ensure(ctx context.Context, req EnsureRequest) (EnsureResult, error) {
	if err := ValidateDigest(req.SHA256); err != nil {
		return EnsureResult{}, err
	}
	tierName, tierRoot, err := ResolveTierRoot(s.Tiers, req.TierHint)
	if err != nil {
		return EnsureResult{}, err
	}

	// Classify trust posture if URL is provided.
	trust := TrustPublic
	if strings.TrimSpace(req.URL) != "" {
		cls, err := ClassifyArtifact(ArtifactSource{
			URL:    req.URL,
			SHA256: req.SHA256,
		})
		if err != nil {
			return EnsureResult{}, err
		}
		trust = cls.Class
		if cls.NeedsApproval && !req.Approved {
			// The key is the grant key the request and allow verbs take: the ref when set, else the URL.
			key := strings.TrimSpace(req.Ref)
			if key == "" {
				key = strings.TrimSpace(req.URL)
			}
			return EnsureResult{}, fmt.Errorf("artifact %q is private (%s) and not approved for this workspace (default-off).\n"+
				"  request it:  yolo request artifacts %s\n"+
				"  allow it:    yolo allow artifacts on_request %s   (host)\n"+
				"  then apply:  yolo config apply   (host)", key, cls.Reason, key, key)
		}
	}

	// Fast path: already present in CAS.
	finalDir := filepath.Join(tierRoot, "sha256", req.SHA256)
	if rec, ok := readCompleteMarker(finalDir); ok {
		_ = s.touchLastUsed(finalDir, rec)
		pinned := false
		if strings.TrimSpace(req.JailID) != "" {
			if err := s.Pin(req.JailID, req.SHA256); err != nil {
				return EnsureResult{}, err
			}
			pinned = true
		}
		return EnsureResult{
			Digest:     req.SHA256,
			Tier:       tierName,
			Path:       finalDir,
			SizeBytes:  rec.SizeBytes,
			CacheHit:   true,
			Pinned:     pinned,
			TrustClass: trust,
		}, nil
	}

	if strings.TrimSpace(req.URL) == "" {
		return EnsureResult{}, fmt.Errorf("artifact %s is not cached and no URL was provided", req.SHA256)
	}

	// In-process singleflight keyed by tierRoot + ":" + digest.
	key := tierRoot + ":" + req.SHA256
	s.mu.Lock()
	if s.inFlight == nil {
		s.inFlight = make(map[string]*flightCall)
	}
	if call, ok := s.inFlight[key]; ok {
		s.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return EnsureResult{}, call.err
			}
			res := call.res
			res.CacheHit = true
			if strings.TrimSpace(req.JailID) != "" {
				if err := s.Pin(req.JailID, req.SHA256); err != nil {
					return EnsureResult{}, err
				}
				res.Pinned = true
			}
			return res, nil
		case <-ctx.Done():
			return EnsureResult{}, ctx.Err()
		}
	}
	call := &flightCall{done: make(chan struct{})}
	s.inFlight[key] = call
	s.mu.Unlock()

	res, err := s.ensureSingleflight(ctx, tierName, tierRoot, req, trust)
	call.res = res
	call.err = err
	close(call.done)

	s.mu.Lock()
	delete(s.inFlight, key)
	s.mu.Unlock()

	if err != nil {
		return EnsureResult{}, err
	}
	return res, nil
}

func (s *Store) ensureSingleflight(ctx context.Context, tierName TierName, tierRoot string, req EnsureRequest, trust TrustClass) (EnsureResult, error) {
	locksDir := filepath.Join(tierRoot, "locks")
	stagingDir := filepath.Join(tierRoot, "staging")
	casParent := filepath.Join(tierRoot, "sha256")
	for _, dir := range []string{locksDir, stagingDir, casParent} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return EnsureResult{}, err
		}
	}

	// Cross-process single-writer flock per digest (SDA-D6).
	lockPath := filepath.Join(locksDir, req.SHA256+".lock")
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return EnsureResult{}, err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return EnsureResult{}, err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }()

	finalDir := filepath.Join(casParent, req.SHA256)
	if rec, ok := readCompleteMarker(finalDir); ok {
		_ = s.touchLastUsed(finalDir, rec)
		pinned := false
		if strings.TrimSpace(req.JailID) != "" {
			if err := s.Pin(req.JailID, req.SHA256); err != nil {
				return EnsureResult{}, err
			}
			pinned = true
		}
		return EnsureResult{
			Digest:     req.SHA256,
			Tier:       tierName,
			Path:       finalDir,
			SizeBytes:  rec.SizeBytes,
			CacheHit:   true,
			Pinned:     pinned,
			TrustClass: trust,
		}, nil
	}

	partPath := filepath.Join(stagingDir, req.SHA256+".part")
	extractDir := filepath.Join(stagingDir, req.SHA256+".extract")
	_ = os.Remove(partPath)
	_ = os.RemoveAll(extractDir)

	// Download to staging/<digest>.part while computing sha256.
	observedDigest, err := s.fetchAndHash(ctx, req.URL, partPath)
	if err != nil {
		_ = os.Remove(partPath)
		return EnsureResult{}, err
	}
	if observedDigest != req.SHA256 {
		// SDA-D8: delete staged file immediately on mismatch.
		_ = os.Remove(partPath)
		return EnsureResult{}, &DigestMismatchError{
			Expected: req.SHA256,
			Observed: observedDigest,
		}
	}

	// Hardened extraction into staging/<digest>.extract.
	extRes, err := ExtractArchive(partPath, extractDir, req.Format, s.Limits)
	_ = os.Remove(partPath)
	if err != nil {
		_ = os.RemoveAll(extractDir)
		return EnsureResult{}, fmt.Errorf("extract %s: %w", req.SHA256, err)
	}

	now := s.now()
	rec := ArtifactRecord{
		Digest:     req.SHA256,
		Tier:       tierName,
		SizeBytes:  extRes.UncompressedBytes,
		Entries:    extRes.Entries,
		CreatedAt:  now,
		LastUsedAt: now,
	}
	if err := writeCompleteMarker(extractDir, rec); err != nil {
		_ = os.RemoveAll(extractDir)
		return EnsureResult{}, err
	}

	// Atomic rename into <tier-root>/sha256/<digest>.
	if err := os.Rename(extractDir, finalDir); err != nil {
		_ = os.RemoveAll(extractDir)
		return EnsureResult{}, fmt.Errorf("promote artifact %s: %w", req.SHA256, err)
	}

	pinned := false
	if strings.TrimSpace(req.JailID) != "" {
		if err := s.Pin(req.JailID, req.SHA256); err != nil {
			return EnsureResult{}, err
		}
		pinned = true
	}

	// Enforce 50 GiB pin-aware LRU cap after admitting new artifact.
	if _, err := s.EvictLRU(ctx); err != nil {
		return EnsureResult{}, fmt.Errorf("lru eviction after admit: %w", err)
	}

	return EnsureResult{
		Digest:     req.SHA256,
		Tier:       tierName,
		Path:       finalDir,
		SizeBytes:  rec.SizeBytes,
		CacheHit:   false,
		Pinned:     pinned,
		TrustClass: trust,
	}, nil
}

func (s *Store) fetchAndHash(ctx context.Context, rawURL, partPath string) (string, error) {
	delays := s.retryDelays()
	var lastErr error
	for attempt := 0; attempt <= len(delays); attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(delays[attempt-1])
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}

		f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		mw := io.MultiWriter(f, h)

		var fetchErr error
		if s.Fetch != nil {
			fetchErr = s.Fetch(ctx, rawURL, mw)
		} else {
			fetchErr = s.httpFetch(ctx, rawURL, mw)
		}
		closeErr := f.Close()
		if fetchErr == nil && closeErr == nil {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if fetchErr != nil {
			lastErr = fetchErr
		} else {
			lastErr = closeErr
		}
		if errors.Is(lastErr, context.Canceled) || errors.Is(lastErr, context.DeadlineExceeded) {
			return "", lastErr
		}
	}
	return "", lastErr
}

func (s *Store) httpFetch(ctx context.Context, rawURL string, dst io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	client := s.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	_, err = io.Copy(dst, resp.Body)
	return err
}

func readCompleteMarker(dir string) (ArtifactRecord, bool) {
	data, err := os.ReadFile(filepath.Join(dir, completeMarkerName))
	if err != nil {
		return ArtifactRecord{}, false
	}
	var rec ArtifactRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return ArtifactRecord{}, false
	}
	return rec, true
}

func writeCompleteMarker(dir string, rec ArtifactRecord) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, completeMarkerName+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, completeMarkerName)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *Store) touchLastUsed(dir string, rec ArtifactRecord) error {
	rec.LastUsedAt = s.now()
	return writeCompleteMarker(dir, rec)
}

// Pin records that a running jail (jailID) is pinning digest against LRU eviction (OQ-SDA1).
func (s *Store) Pin(jailID, digest string) error {
	if err := validatePinSegment("jail_id", jailID); err != nil {
		return err
	}
	if err := ValidateDigest(digest); err != nil {
		return err
	}
	if strings.TrimSpace(s.Tiers.DefaultRoot) == "" {
		return fmt.Errorf("default tier root is required for pins")
	}
	pinsDir := filepath.Join(s.Tiers.DefaultRoot, "pins")
	locksDir := filepath.Join(s.Tiers.DefaultRoot, "locks")
	for _, d := range []string{pinsDir, locksDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}

	lf, err := os.OpenFile(filepath.Join(locksDir, "pins.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }()

	fp := filepath.Join(pinsDir, jailID+".json")
	digests, err := readPinList(fp)
	if err != nil {
		return err
	}
	for _, d := range digests {
		if d == digest {
			return nil
		}
	}
	digests = append(digests, digest)
	sort.Strings(digests)
	data, err := json.MarshalIndent(digests, "", "  ")
	if err != nil {
		return err
	}
	tmp := fp + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, fp)
}

// UnpinJail releases all artifact pins held by jailID when the jail exits.
func (s *Store) UnpinJail(jailID string) error {
	if err := validatePinSegment("jail_id", jailID); err != nil {
		return err
	}
	if strings.TrimSpace(s.Tiers.DefaultRoot) == "" {
		return nil
	}
	fp := filepath.Join(s.Tiers.DefaultRoot, "pins", jailID+".json")
	if err := os.Remove(fp); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// PinnedDigests returns a map of digest -> sorted list of pinning jail IDs.
func (s *Store) PinnedDigests() (map[string][]string, error) {
	out := make(map[string][]string)
	if strings.TrimSpace(s.Tiers.DefaultRoot) == "" {
		return out, nil
	}
	pinsDir := filepath.Join(s.Tiers.DefaultRoot, "pins")
	entries, err := os.ReadDir(pinsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		jailID := strings.TrimSuffix(e.Name(), ".json")
		digests, err := readPinList(filepath.Join(pinsDir, e.Name()))
		if err != nil {
			return nil, err
		}
		for _, d := range digests {
			out[d] = append(out[d], jailID)
		}
	}
	for d := range out {
		sort.Strings(out[d])
	}
	return out, nil
}

func readPinList(fp string) ([]string, error) {
	data, err := os.ReadFile(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func validatePinSegment(label, val string) error {
	if strings.TrimSpace(val) == "" {
		return fmt.Errorf("%s is empty", label)
	}
	if val == "." || val == ".." || strings.ContainsAny(val, `/\`) {
		return fmt.Errorf("%s %q contains invalid path characters", label, val)
	}
	return nil
}

type cachedEntry struct {
	Record ArtifactRecord
	Path   string
}

func (s *Store) listCachedEntries() ([]cachedEntry, error) {
	var entries []cachedEntry
	for _, tier := range s.Tiers.AllConfiguredTiers() {
		casRoot := filepath.Join(tier.Root, "sha256")
		dirEntries, err := os.ReadDir(casRoot)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, de := range dirEntries {
			if !de.IsDir() {
				continue
			}
			p := filepath.Join(casRoot, de.Name())
			rec, ok := readCompleteMarker(p)
			if !ok {
				continue
			}
			if rec.Tier == "" {
				rec.Tier = tier.Name
			}
			entries = append(entries, cachedEntry{Record: rec, Path: p})
		}
	}
	return entries, nil
}

// Status returns a snapshot of cached artifacts, total bytes, and active pins (SDA-D9).
func (s *Store) Status() (StoreStatus, error) {
	entries, err := s.listCachedEntries()
	if err != nil {
		return StoreStatus{}, err
	}
	pins, err := s.PinnedDigests()
	if err != nil {
		return StoreStatus{}, err
	}
	var total int64
	recs := make([]ArtifactRecord, 0, len(entries))
	for _, e := range entries {
		total += e.Record.SizeBytes
		recs = append(recs, e.Record)
	}
	return StoreStatus{
		TotalBytes:    total,
		MaxBytes:      s.maxBytes(),
		Artifacts:     recs,
		PinnedDigests: pins,
	}, nil
}

// EvictLRU prunes unpinned artifacts oldest-first when total cached bytes exceed
// MaxBytes (default 50 GiB). Artifacts pinned by any running jail are NEVER evicted (OQ-SDA1).
func (s *Store) EvictLRU(ctx context.Context) (EvictResult, error) {
	entries, err := s.listCachedEntries()
	if err != nil {
		return EvictResult{}, err
	}
	pins, err := s.PinnedDigests()
	if err != nil {
		return EvictResult{}, err
	}

	var total int64
	var unpinned []cachedEntry
	pinnedSkipped := 0
	for _, e := range entries {
		total += e.Record.SizeBytes
		if len(pins[e.Record.Digest]) > 0 {
			pinnedSkipped++
			continue
		}
		unpinned = append(unpinned, e)
	}

	res := EvictResult{
		TotalBytesBefore: total,
		TotalBytesAfter:  total,
		PinnedSkipped:    pinnedSkipped,
	}

	capBytes := s.maxBytes()
	if total <= capBytes {
		return res, nil
	}

	// Oldest LastUsedAt first (tie-break by Digest for determinism).
	sort.Slice(unpinned, func(i, j int) bool {
		if !unpinned[i].Record.LastUsedAt.Equal(unpinned[j].Record.LastUsedAt) {
			return unpinned[i].Record.LastUsedAt.Before(unpinned[j].Record.LastUsedAt)
		}
		return unpinned[i].Record.Digest < unpinned[j].Record.Digest
	})

	for _, e := range unpinned {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if res.TotalBytesAfter <= capBytes {
			break
		}
		if err := os.RemoveAll(e.Path); err != nil {
			return res, fmt.Errorf("evict artifact %s: %w", e.Record.Digest, err)
		}
		res.EvictedDigests = append(res.EvictedDigests, e.Record.Digest)
		res.EvictedBytes += e.Record.SizeBytes
		res.TotalBytesAfter -= e.Record.SizeBytes
	}

	return res, nil
}
