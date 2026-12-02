package tapprograms

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LiveDigestsFile is written beside a pack tree's `.live` marker (or a macos-user session record)
// listing every tap-store digest delivered to that jail (PT-D6).
const LiveDigestsFile = "tap-programs.live"

// WriteLiveDigests records the unique sorted digests in `<dir>/tap-programs.live`.
func WriteLiveDigests(dir string, digests []string) error {
	seen := make(map[string]bool, len(digests))
	var uniq []string
	for _, d := range digests {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		uniq = append(uniq, d)
	}
	if len(uniq) == 0 {
		return nil
	}
	sort.Strings(uniq)
	body := strings.Join(uniq, "\n") + "\n"
	return os.WriteFile(filepath.Join(dir, LiveDigestsFile), []byte(body), 0o644)
}

// ReadLiveDigests reads the digests recorded in `<dir>/tap-programs.live`, returning nil when absent.
func ReadLiveDigests(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, LiveDigestsFile))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if d := strings.TrimSpace(line); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// ReapResult summarizes one retention pass over the tap store.
type ReapResult struct {
	Declined bool
	Removed  []string
	Kept     []string
}

// Reap removes unreferenced blob directories from `<storeDir>/blobs` (PT-D6).
//
// Tri-state rule (AGENTS.md): when runtimeKnown is false (the caller could not ask the runtime
// which jails are still running), Reap declines and deletes nothing.
// When runtimeKnown is true, it keeps:
//   - the current and previous digest of every Record under `<storeDir>/records/`;
//   - every digest present in liveDigests.
func Reap(storeDir string, liveDigests map[string]bool, runtimeKnown bool) (ReapResult, error) {
	if !runtimeKnown {
		return ReapResult{Declined: true}, nil
	}
	keep := make(map[string]bool, len(liveDigests))
	for d, ok := range liveDigests {
		if ok && d != "" {
			keep[d] = true
		}
	}

	recEntries, err := os.ReadDir(recordsDir(storeDir))
	if err != nil && !os.IsNotExist(err) {
		return ReapResult{}, err
	}
	for _, e := range recEntries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(recordsDir(storeDir), e.Name()))
		if rerr != nil {
			continue
		}
		var rec Record
		if json.Unmarshal(raw, &rec) == nil {
			if rec.Digest != "" {
				keep[rec.Digest] = true
			}
			if rec.PreviousDigest != "" {
				keep[rec.PreviousDigest] = true
			}
		}
	}

	blobEntries, err := os.ReadDir(blobsDir(storeDir))
	if os.IsNotExist(err) {
		return ReapResult{}, nil
	}
	if err != nil {
		return ReapResult{}, err
	}

	var res ReapResult
	for _, e := range blobEntries {
		if !e.IsDir() {
			continue
		}
		digest := e.Name()
		if keep[digest] {
			res.Kept = append(res.Kept, digest)
			continue
		}
		if err := os.RemoveAll(filepath.Join(blobsDir(storeDir), digest)); err != nil {
			return res, err
		}
		res.Removed = append(res.Removed, digest)
	}
	sort.Strings(res.Kept)
	sort.Strings(res.Removed)
	return res, nil
}
