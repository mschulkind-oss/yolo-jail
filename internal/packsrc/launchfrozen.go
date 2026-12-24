package packsrc

// launchfrozen.go is the launch's O(1) fast path for FROZEN git packs
// (docs/design/warm-and-attach-launch-speed.md P6). A pack pinned to a full commit SHA never
// fetches (refresh.go's ref rule), so when the last launch's refresh of every such pack succeeded
// and nothing it depends on has changed, a launch has nothing to ask git.
//
// The stamp at stamps/launch-frozen.json holds a digest of the packs' names and sources and of
// the lockfile's bytes. It is trusted only while that digest matches, each pack's mirror and
// complete tree are on disk, and every pack is a full lowercase SHA with no `local` clone. A
// branch or tag pack never takes this path: a branch is probed at every launch (LPC-D1), so one
// such pack makes the whole refresh run as it always has. Any doubt is a miss, and a miss is the
// ordinary refresh.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	launchFrozenFormat = "yolo-launch-frozen/v1"
	launchFrozenStamp  = "launch-frozen.json"
)

// launchFrozenRecord is the stamp's content.
type launchFrozenRecord struct {
	Format string `json:"format"`
	Key    string `json:"key"`
}

// frozenAddrs returns the address of every pack when every one of them is frozen (see the file
// comment), else ok is false. A pack with no packs is never frozen: there is nothing to skip.
func frozenAddrs(packs []RefreshPack) (addrs []Addr, ok bool) {
	if len(packs) == 0 {
		return nil, false
	}
	for _, p := range packs {
		if p.Local != "" {
			return nil, false
		}
		parse := Parse
		if p.AllowDefaultRef {
			parse = ParsePackAddress
		}
		a, err := parse(p.Source)
		if err != nil || a.Kind != KindGit || !isFullSHA(a.Ref) || a.Ref != strings.ToLower(a.Ref) {
			return nil, false
		}
		addrs = append(addrs, a)
	}
	return addrs, true
}

// launchFrozenKey digests what a frozen refresh depends on: each pack's name and source, and the
// lockfile's bytes (a missing lockfile is empty).
func launchFrozenKey(packs []RefreshPack, lockPath string) (string, error) {
	lock, err := os.ReadFile(lockPath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintln(h, launchFrozenFormat)
	for _, p := range packs {
		fmt.Fprintf(h, "%s\x00%s\x00%t\n", p.Name, p.Source, p.AllowDefaultRef)
	}
	h.Write(lock)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) launchFrozenStampPath() string {
	return filepath.Join(s.Dir, "stamps", launchFrozenStamp)
}

// LaunchFrozenHeld reports whether a launch's refresh of packs can be skipped because the last one
// left every pack frozen and held. It reads the stamp and stats each pack's mirror and tree; it runs
// no git. On a hit it records each pack's commit as decided, as Refresh would, so the resolution
// that follows reads the same commit without asking the mirror.
func (s *Store) LaunchFrozenHeld(packs []RefreshPack, lockPath string) bool {
	addrs, ok := frozenAddrs(packs)
	if !ok {
		return false
	}
	for _, a := range addrs {
		if !mirrorExists(s.mirrorPath(a.Repo)) {
			return false
		}
		if _, err := os.Stat(filepath.Join(s.treeDir(a, a.Ref), treeCompleteMarker)); err != nil {
			return false
		}
	}
	key, err := launchFrozenKey(packs, lockPath)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(s.launchFrozenStampPath())
	if err != nil {
		return false
	}
	var rec launchFrozenRecord
	if json.Unmarshal(data, &rec) != nil || rec.Format != launchFrozenFormat || rec.Key != key {
		return false
	}
	for _, a := range addrs {
		s.recordDecided(a, a.Ref)
	}
	return true
}

// RecordLaunchFrozen writes the stamp after a refresh of packs that succeeded for every pack
// it covers. Anything less (an error, a pack that did not resolve or has a cached-copy warning, a
// `local` clone, a branch) removes the stamp, so the next launch refreshes. Best-effort: a stamp that
// cannot be written costs one ordinary refresh next launch, never a failed launch.
func (s *Store) RecordLaunchFrozen(packs []RefreshPack, lockPath string, outcomes []Outcome, refreshErr error) {
	p := s.launchFrozenStampPath()
	addrs, ok := frozenAddrs(packs)
	if !ok || refreshErr != nil || len(outcomes) != len(packs) {
		_ = os.Remove(p)
		return
	}
	for i, o := range outcomes {
		if o.Commit != addrs[i].Ref || o.Err != nil || o.FetchErr != nil || o.Local != nil {
			_ = os.Remove(p)
			return
		}
	}
	key, err := launchFrozenKey(packs, lockPath)
	if err != nil {
		_ = os.Remove(p)
		return
	}
	data, err := json.Marshal(launchFrozenRecord{Format: launchFrozenFormat, Key: key})
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}
