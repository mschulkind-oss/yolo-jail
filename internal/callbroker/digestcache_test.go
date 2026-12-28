package callbroker

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// useDigestCacheClock points the default digest cache at clock and counts real reads. The
// cache is emptied before and after, so no test sees another test's digests.
func useDigestCacheClock(t *testing.T, clock func() time.Time) *atomic.Int64 {
	t.Helper()
	cache := defaultFileDigestCache
	reads := &atomic.Int64{}
	cache.mu.Lock()
	prevNow, prevRead := cache.now, cache.onRead
	cache.entries = nil
	cache.now = clock
	cache.onRead = func() { reads.Add(1) }
	cache.mu.Unlock()
	t.Cleanup(func() {
		cache.mu.Lock()
		cache.now, cache.onRead = prevNow, prevRead
		cache.entries = nil
		cache.mu.Unlock()
	})
	return reads
}

// oldEnoughClock reports a time well past the racy window of any file this test writes.
func oldEnoughClock() time.Time { return time.Now().Add(time.Hour) }

// racyClock reports a time inside the racy window of path's current ctime.
func racyClock(t *testing.T, path string) func() time.Time {
	t.Helper()
	ctime := fileCtime(t, path)
	return func() time.Time { return ctime.Add(digestCacheRacyWindow - time.Millisecond) }
}

func fileCtime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("no syscall.Stat_t on this platform")
	}
	return time.Unix(0, newFileStatKey(st).ctimeNS)
}

// digestCacheFixture writes an executable named fixture and pins it the way the
// production identity map does.
func digestCacheFixture(t *testing.T, dir, body string) (string, map[string]loopholedecl.CallBrokerProgramIdentity) {
	t.Helper()
	path := filepath.Join(dir, "fixture")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, digestCacheIdentities(t, path)
}

func digestCacheIdentities(t *testing.T, path string) map[string]loopholedecl.CallBrokerProgramIdentity {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]loopholedecl.CallBrokerProgramIdentity{"fixture": {
		Bin: "fixture", Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(raw))}}
}

func TestDigestCacheReusesDigestForUnchangedExecutable(t *testing.T) {
	path, identities := digestCacheFixture(t, canonicalTempDir(t), "#!/bin/sh\necho A\n")
	reads := useDigestCacheClock(t, oldEnoughClock)
	for range 3 {
		if _, err := resolvePinnedProgramIdentity("executor", "{program:fixture}", "", identities); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("resolvePinnedProgramIdentity read the executable %d times, want 1", got)
	}
	p := pinnedCLI{bin: "fixture", path: path, sha256: identities["fixture"].SHA256}
	for range 2 {
		if err := p.unchanged(); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("pinnedCLI.unchanged read the executable again: %d reads, want 1", got)
	}
}

func TestDigestCacheRereadsInsideRacyWindow(t *testing.T) {
	dir := canonicalTempDir(t)
	path, identities := digestCacheFixture(t, dir, "#!/bin/sh\necho A\n")
	reads := useDigestCacheClock(t, racyClock(t, path))
	for range 2 {
		if _, err := resolvePinnedProgramIdentity("executor", "{program:fixture}", "", identities); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads.Load(); got != 2 {
		t.Fatalf("racy-window digest was cached: %d reads, want 2", got)
	}
	// Same length, different bytes: only a re-read can see this.
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho B\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := resolvePinnedProgramIdentity("executor", "{program:fixture}", "", identities)
	if err == nil || !strings.Contains(err.Error(), "checksum changed") {
		t.Fatalf("same-length overwrite inside the racy window was not caught: %v", err)
	}
}

func TestDigestCacheFailsClosedWhenExecutableChanges(t *testing.T) {
	cases := []struct {
		name        string
		mutate      func(t *testing.T, dir, path string)
		wantResolve string
	}{
		// Overwrites use a different length: after a cached digest, a same-length write
		// inside the racy window of the test clock is covered by the racy-window test.
		{name: "in-place overwrite", wantResolve: "checksum changed", mutate: func(t *testing.T, _, path string) {
			if err := os.WriteFile(path, []byte("#!/bin/sh\necho much longer B\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "rename replacement", wantResolve: "checksum changed", mutate: func(t *testing.T, dir, path string) {
			replacement := filepath.Join(dir, "replacement")
			if err := os.WriteFile(replacement, []byte("#!/bin/sh\necho B\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "chmod non-executable", wantResolve: "not a regular executable", mutate: func(t *testing.T, _, path string) {
			if err := os.Chmod(path, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink retarget", wantResolve: "path changed", mutate: func(t *testing.T, dir, path string) {
			other := filepath.Join(dir, "other")
			if err := os.WriteFile(other, []byte("#!/bin/sh\necho much longer B\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := canonicalTempDir(t)
			path, identities := digestCacheFixture(t, dir, "#!/bin/sh\necho A\n")
			if tc.name == "symlink retarget" {
				// The pinned path is a link, so its target must be the cached file.
				target := filepath.Join(dir, "target")
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
				identities = digestCacheIdentities(t, target)
				identities["fixture"] = loopholedecl.CallBrokerProgramIdentity{Bin: "fixture", Path: path, SHA256: identities["fixture"].SHA256}
			}
			useDigestCacheClock(t, oldEnoughClock)
			p := pinnedCLI{bin: "fixture", path: path, sha256: identities["fixture"].SHA256}
			if _, err := p.checksum(); err != nil {
				t.Fatalf("caching the original digest: %v", err)
			}
			tc.mutate(t, dir, path)
			if _, err := resolvePinnedProgramIdentity("executor", "{program:fixture}", "", identities); err == nil || !strings.Contains(err.Error(), tc.wantResolve) {
				t.Fatalf("resolvePinnedProgramIdentity after %s: %v, want %q", tc.name, err, tc.wantResolve)
			}
			if err := p.unchanged(); err == nil {
				t.Fatalf("pinnedCLI.unchanged accepted a %s", tc.name)
			}
		})
	}
}

// statlessFileInfo hides the Stat_t behind FileInfo.Sys, which must force a direct hash.
type statlessFileInfo struct{ os.FileInfo }

func (statlessFileInfo) Sys() any { return nil }

func TestFileDigestCacheBypassesWithoutStatSys(t *testing.T) {
	path, _ := digestCacheFixture(t, canonicalTempDir(t), "#!/bin/sh\necho A\n")
	reads := useDigestCacheClock(t, oldEnoughClock)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := defaultFileDigestCache.sum(file, statlessFileInfo{info}); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads.Load(); got != 2 {
		t.Fatalf("digest without a stat key was cached: %d reads, want 2", got)
	}
}

func TestFileDigestCacheIsBounded(t *testing.T) {
	cache := &fileDigestCache{now: oldEnoughClock}
	for i := range 4 * digestCacheMaxEntries {
		cache.store(fileStatKey{ino: uint64(i)}, "digest")
		if len(cache.entries) > digestCacheMaxEntries {
			t.Fatalf("cache grew to %d entries after %d stores, bound is %d", len(cache.entries), i+1, digestCacheMaxEntries)
		}
	}
}

func TestPackCLIClassifierReusesDigestForUnchangedClassifier(t *testing.T) {
	classifier := fixtureClassifier(t, `printf '%s' '{"version":"yolo.call-broker-classifier/1","local":true}'`)
	reads := useDigestCacheClock(t, oldEnoughClock)
	for range 2 {
		if _, err := classifier.ClassifyCLI(context.Background(), []string{"--help"}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("selected classifier digest was read %d times across two calls, want 1", got)
	}
}
