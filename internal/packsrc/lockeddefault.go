package packsrc

import "fmt"

// ResolvePackDefault resolves an omitted-ref readable pack only through its durable
// lock pin. A delivered pack tree is the fallback when the host lock is unavailable,
// as in a nested jail; it never guesses the remote or mirror HEAD.
func (s *Store) ResolvePackDefault(addr Addr, name, stagedName, source, lockPath string, readOnly bool) (*Resolved, error) {
	if addr.Kind != KindGit || addr.Ref != "" {
		return nil, fmt.Errorf("pack %s: yolo could not resolve this pack's default branch. This is a yolo bug; please report it with this line", name)
	}
	lock, err := LoadLock(lockPath)
	if err != nil {
		if delivered, ok := s.stagedPackDir(stagedName); ok {
			return &Resolved{Root: delivered, StagedFrom: delivered}, nil
		}
		return nil, fmt.Errorf("pack %s: yolo could not read the pin it saved for the default branch (%w). Run `yolo pack install`, or add ?ref=<branch> to the pack's address", name, err)
	}
	pin, ok := lock.Get(name)
	if !ok {
		// A pack whose handle was renamed since its pin was written (a source key renamed, before
		// the next launch moves its records): the pin is found by where the pack lives
		// (docs/reference/pack-system.md#pack-identity), so a rename never reads as an unpinned pack.
		pin, ok = lock.BySource(source)
	}
	// A pin written for another source is no pin for this one: the state an absent pin is, which
	// `yolo pack install` repairs.
	if !ok || pin.Source != source {
		if delivered, ok := s.stagedPackDir(stagedName); ok {
			return &Resolved{Root: delivered, StagedFrom: delivered}, nil
		}
		return nil, fmt.Errorf("pack %s has no ?ref=, and yolo has not saved which commit of the default branch to use. Run `yolo pack install` to save one, or add ?ref=<branch> to the address (%w)", name, ErrDefaultRefUnavailable)
	}
	if pin.Ref == "" || !isFullSHA(pin.Commit) {
		if delivered, ok := s.stagedPackDir(stagedName); ok {
			return &Resolved{Root: delivered, StagedFrom: delivered}, nil
		}
		return nil, fmt.Errorf("pack %s: the commit yolo saved for the default branch is unusable. Run `yolo pack install` to save a new one, or add ?ref=<branch> to the address", name)
	}
	lockedAddress, err := ParsePackAddress(pin.Source)
	if err != nil || lockedAddress.Ref != "" || lockedAddress.Repo != addr.Repo || lockedAddress.Path != addr.Path {
		if delivered, ok := s.stagedPackDir(stagedName); ok {
			return &Resolved{Root: delivered, StagedFrom: delivered}, nil
		}
		return nil, fmt.Errorf("pack %s: the commit yolo saved for the default branch is for a different address. Run `yolo pack install` to save a new one, or add ?ref=<branch> to the address", name)
	}
	addr.Ref = pin.Commit
	if readOnly {
		return s.ResolveExisting(addr, stagedName)
	}
	return s.Resolve(addr, stagedName)
}
