package sharedartifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestStoreEnsureCacheHitAndDigestMismatch(t *testing.T) {
	tmp := t.TempDir()
	store := NewStore(TierConfig{DefaultRoot: filepath.Join(tmp, "artifacts")})
	store.RetryDelays = nil

	payload := []byte("shared-model-weights-v1")
	digest := sha256Hex(payload)

	var fetches atomic.Int32
	store.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		fetches.Add(1)
		_, err := dst.Write(payload)
		return err
	}

	// First Ensure fetches, verifies, extracts, and caches.
	res1, err := store.Ensure(context.Background(), EnsureRequest{
		URL:    "https://dl.example.com/weights.bin",
		SHA256: digest,
		Format: FormatRaw,
		JailID: "jail-alpha",
	})
	if err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	if res1.CacheHit || !res1.Pinned || fetches.Load() != 1 {
		t.Fatalf("unexpected res1=%+v fetches=%d", res1, fetches.Load())
	}

	// Second Ensure hits cache with zero fetch calls.
	res2, err := store.Ensure(context.Background(), EnsureRequest{
		URL:    "https://dl.example.com/weights.bin",
		SHA256: digest,
		Format: FormatRaw,
	})
	if err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if !res2.CacheHit || fetches.Load() != 1 {
		t.Fatalf("expected cache hit with fetches=1, got res2=%+v fetches=%d", res2, fetches.Load())
	}

	// Digest mismatch deletes staged .part immediately and returns DigestMismatchError.
	badDigest := validDigestB
	_, err = store.Ensure(context.Background(), EnsureRequest{
		URL:    "https://dl.example.com/corrupt.bin",
		SHA256: badDigest,
		Format: FormatRaw,
	})
	var dmErr *DigestMismatchError
	if !errors.As(err, &dmErr) {
		t.Fatalf("expected *DigestMismatchError, got %v", err)
	}
	if dmErr.Expected != badDigest || dmErr.Observed != digest {
		t.Fatalf("unexpected mismatch details: %+v", dmErr)
	}
	partPath := filepath.Join(tmp, "artifacts", "staging", badDigest+".part")
	if _, statErr := os.Stat(partPath); !os.IsNotExist(statErr) {
		t.Fatalf("staged .part file %s was not deleted on digest mismatch", partPath)
	}
}

func TestStoreSingleflightDeduplication(t *testing.T) {
	tmp := t.TempDir()
	store := NewStore(TierConfig{DefaultRoot: filepath.Join(tmp, "artifacts")})
	store.RetryDelays = nil

	payload := []byte("concurrent-artifact-bytes")
	digest := sha256Hex(payload)

	var fetches atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	store.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		if fetches.Add(1) == 1 {
			close(started)
			<-release
		}
		_, err := dst.Write(payload)
		return err
	}

	const callers = 8
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = store.Ensure(context.Background(), EnsureRequest{
				URL:    "https://dl.example.com/shared.bin",
				SHA256: digest,
				Format: FormatRaw,
			})
		}(i)
	}

	<-started
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d failed: %v", i, err)
		}
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("expected 1 singleflight fetch, got %d", got)
	}
}

func TestStorePrivateSourceRefusedAndTierHints(t *testing.T) {
	tmp := t.TempDir()
	fastRoot := filepath.Join(tmp, "fast")
	coldRoot := filepath.Join(tmp, "cold")
	store := NewStore(TierConfig{
		DefaultRoot: filepath.Join(tmp, "default"),
		FastRoot:    fastRoot,
		ColdRoot:    coldRoot,
	})
	store.RetryDelays = nil

	// Private URL is refused naming all three next-step commands, keyed by the ref when set.
	_, err := store.Ensure(context.Background(), EnsureRequest{
		Ref:    "corp/dataset@1",
		URL:    "file:///host/secret/dataset.tar.gz",
		SHA256: validDigestA,
		Format: FormatRaw,
	})
	assertPrivateRefusalNamesNextSteps(t, err, "corp/dataset@1")

	// Without a ref the grant key is the URL, and the refusal names that.
	_, err = store.Ensure(context.Background(), EnsureRequest{
		URL:    "file:///host/secret/dataset.tar.gz",
		SHA256: validDigestA,
		Format: FormatRaw,
	})
	assertPrivateRefusalNamesNextSteps(t, err, "file:///host/secret/dataset.tar.gz")

	// Arbitrary path in tier_hint is rejected (SDA-D5).
	_, err = store.Ensure(context.Background(), EnsureRequest{
		URL:      "https://dl.example.com/a.bin",
		SHA256:   validDigestA,
		Format:   FormatRaw,
		TierHint: "/etc/evil",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid tier_hint") {
		t.Fatalf("expected invalid tier_hint error, got %v", err)
	}

	// Valid fast tier_hint routes to FastRoot.
	payload := []byte("fast-tier-data")
	digest := sha256Hex(payload)
	store.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}
	res, err := store.Ensure(context.Background(), EnsureRequest{
		URL:      "https://dl.example.com/fast.bin",
		SHA256:   digest,
		Format:   FormatRaw,
		TierHint: "fast",
	})
	if err != nil {
		t.Fatalf("fast tier Ensure: %v", err)
	}
	if res.Tier != TierFast || !strings.HasPrefix(res.Path, fastRoot) {
		t.Fatalf("expected TierFast under %s, got %+v", fastRoot, res)
	}
}

func TestStorePinProtectedLRUEviction(t *testing.T) {
	if DefaultMaxBytes != 50<<30 {
		t.Fatalf("DefaultMaxBytes = %d, want %d (50 GiB)", DefaultMaxBytes, int64(50<<30))
	}

	tmp := t.TempDir()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	store := NewStore(TierConfig{DefaultRoot: filepath.Join(tmp, "artifacts")})
	store.MaxBytes = 250 // Tight cap for deterministic LRU test.
	store.RetryDelays = nil
	store.Now = func() time.Time {
		now = now.Add(time.Minute)
		return now
	}

	// Create 3 artifacts of 100 bytes each (total 300 > 250).
	// Artifact A (oldest) is PINNED by running jail "jail-1".
	// Artifact B (middle) is unpinned.
	// Artifact C (newest) is unpinned.
	makePayload := func(ch byte) ([]byte, string) {
		b := []byte(strings.Repeat(string(ch), 100))
		return b, sha256Hex(b)
	}
	bA, dA := makePayload('A')
	bB, dB := makePayload('B')
	bC, dC := makePayload('C')

	store.Fetch = func(_ context.Context, rawURL string, dst io.Writer) error {
		switch rawURL {
		case "https://example.com/a":
			_, err := dst.Write(bA)
			return err
		case "https://example.com/b":
			_, err := dst.Write(bB)
			return err
		default:
			_, err := dst.Write(bC)
			return err
		}
	}

	// Admit A (pinned by jail-1), B (unpinned), C (unpinned).
	if _, err := store.Ensure(context.Background(), EnsureRequest{
		URL: "https://example.com/a", SHA256: dA, Format: FormatRaw, JailID: "jail-1",
	}); err != nil {
		t.Fatalf("Ensure A: %v", err)
	}
	if _, err := store.Ensure(context.Background(), EnsureRequest{
		URL: "https://example.com/b", SHA256: dB, Format: FormatRaw,
	}); err != nil {
		t.Fatalf("Ensure B: %v", err)
	}
	if _, err := store.Ensure(context.Background(), EnsureRequest{
		URL: "https://example.com/c", SHA256: dC, Format: FormatRaw,
	}); err != nil {
		t.Fatalf("Ensure C: %v", err)
	}

	// Eviction on Ensure(C) must have evicted B (oldest unpinned), NEVER A (pinned),
	// leaving A and C (200 bytes <= 250).
	if _, err := os.Stat(filepath.Join(tmp, "artifacts", "sha256", dA)); err != nil {
		t.Fatalf("pinned artifact A was evicted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "artifacts", "sha256", dB)); !os.IsNotExist(err) {
		t.Fatalf("unpinned oldest artifact B should have been evicted, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "artifacts", "sha256", dC)); err != nil {
		t.Fatalf("newest artifact C should remain, stat err=%v", err)
	}

	// Even if MaxBytes is lowered below A's size alone, A must NEVER be evicted while pinned.
	store.MaxBytes = 50
	ev, err := store.EvictLRU(context.Background())
	if err != nil {
		t.Fatalf("EvictLRU: %v", err)
	}
	if ev.PinnedSkipped != 1 {
		t.Fatalf("expected PinnedSkipped=1, got %+v", ev)
	}
	if _, err := os.Stat(filepath.Join(tmp, "artifacts", "sha256", dA)); err != nil {
		t.Fatalf("pinned artifact A must never be evicted while jail-1 is running: %v", err)
	}

	// Once jail-1 exits (UnpinJail), A becomes eligible for LRU eviction.
	if err := store.UnpinJail("jail-1"); err != nil {
		t.Fatalf("UnpinJail: %v", err)
	}
	ev2, err := store.EvictLRU(context.Background())
	if err != nil {
		t.Fatalf("EvictLRU after unpin: %v", err)
	}
	if len(ev2.EvictedDigests) != 1 || ev2.EvictedDigests[0] != dA {
		t.Fatalf("expected A (%s) to be evicted after unpin, got %+v", dA, ev2)
	}
}

func TestStoreFetchCancellation(t *testing.T) {
	tmp := t.TempDir()
	store := NewStore(TierConfig{DefaultRoot: filepath.Join(tmp, "artifacts")})
	store.RetryDelays = []time.Duration{5 * time.Second}
	store.Fetch = func(ctx context.Context, _ string, _ io.Writer) error {
		return errors.New("transient network error")
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	_, err := store.Ensure(ctx, EnsureRequest{
		URL:    "https://dl.example.com/slow.bin",
		SHA256: validDigestA,
		Format: FormatRaw,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// assertPrivateRefusalNamesNextSteps pins the private refusal: it names the exact request, allow
// and apply commands for the grant key.
func assertPrivateRefusalNamesNextSteps(t *testing.T, err error, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("private artifact %q was not refused", key)
	}
	for _, want := range []string{
		"yolo request artifacts " + key,
		"yolo allow artifacts on_request " + key,
		"yolo config apply",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("private refusal lacks %q: %v", want, err)
		}
	}
}

// TestStoreEnsurePrivateSucceedsWhenApproved pins that a private URL materializes once the
// caller carries Approved: true, and that the artifact lands in the CAS.
func TestStoreEnsurePrivateSucceedsWhenApproved(t *testing.T) {
	tmp := t.TempDir()
	tiers := TierConfig{DefaultRoot: filepath.Join(tmp, "default")}
	store := NewStore(tiers)
	store.RetryDelays = nil
	payload := []byte("private-approved-payload")
	digest := sha256Hex(payload)
	store.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}
	res, err := store.Ensure(context.Background(), EnsureRequest{
		Ref:      "corp/dataset@1",
		URL:      "file:///host/secret/dataset.bin",
		SHA256:   digest,
		Format:   FormatRaw,
		Approved: true,
	})
	if err != nil {
		t.Fatalf("approved private Ensure: %v", err)
	}
	if _, err := os.Stat(res.Path); err != nil {
		t.Fatalf("materialized artifact missing at %q: %v", res.Path, err)
	}
	if res.Digest != digest || res.TrustClass != TrustPrivate {
		t.Fatalf("result = %+v, want digest %s private", res, digest)
	}
}
