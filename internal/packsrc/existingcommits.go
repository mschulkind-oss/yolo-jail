package packsrc

import ()

// ExistingCommits answers, for each address, the commit a read-only reader would use: the one
// storeCommit resolves, with the same candidates in the same order (the ref as written, then
// refs/heads/<ref>, then refs/tags/<ref>). It runs ONE batched rev-parse per mirror, so a stamp
// over many fetched packs costs one git call per mirror. An entry is "" when its mirror is absent,
// the ref is unknown or the address is local or has no ref. It never fetches.
func (s *Store) ExistingCommits(addrs []Addr) ([]string, error) {
	out := make([]string, len(addrs))
	type batch struct {
		idx  []int
		revs []string
	}
	byMirror := map[string]*batch{}
	var order []string
	for i, a := range addrs {
		if a.IsLocal() || a.Repo == "" || a.Ref == "" {
			continue
		}
		if c := s.decidedCommit(a); c != "" {
			out[i] = c
			continue
		}
		mirror := s.mirrorPath(a.Repo)
		if !mirrorExists(mirror) {
			continue
		}
		b := byMirror[mirror]
		if b == nil {
			b = &batch{}
			byMirror[mirror] = b
			order = append(order, mirror)
		}
		b.idx = append(b.idx, i)
		b.revs = append(b.revs, a.Ref, "refs/heads/"+a.Ref, "refs/tags/"+a.Ref)
	}
	for _, mirror := range order {
		b := byMirror[mirror]
		shas, err := s.revParseBatch(mirror, b.revs)
		if err != nil {
			return nil, err
		}
		for k, i := range b.idx {
			for _, sha := range shas[3*k : 3*k+3] {
				if sha != "" {
					out[i] = sha
					break
				}
			}
		}
	}
	return out, nil
}

// MarkCheckoutUsed records that a fetched checkout of a at commit was used by a launch, refreshing
// its last-used stamp the way a resolve hit does. It runs no git command, and it does nothing for
// a checkout that is not complete.
func (s *Store) MarkCheckoutUsed(a Addr, commit string) {
	if commit == "" || a.Repo == "" || !s.TreeComplete(a, commit) {
		return
	}
	s.touchTreeMeta(s.treeDir(a, commit), a)
}
