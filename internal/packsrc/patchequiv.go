package packsrc

// patchequiv.go is the PATCH-EQUIVALENCE WITNESS (PF-D99, amended 2026-12-03, OQ-R34): the second witness, beside
// wasRemoteTip, that a diverged local branch is a stale pre-rebase copy of the remote's. A rebase rewrites every
// commit but keeps its change, so each local-only commit has a `git patch-id --stable` equivalent among the
// remote-only ones. It reuses replay.go's patchIDs/patchID, never a second implementation of the id.

import (
	"fmt"
	"strings"
)

// patchEquivBound caps the commits the witness reads on either side; a divergence longer than this gives no
// witness (neither covered), so the local branch builds with the warning, as it always did.
const patchEquivBound = 400

// uniqueShown is how many unique local commits a line names.
const uniqueShown = 5

// patchEquiv is how a diverged pair's two sides relate by patch.
type patchEquiv struct {
	// LocalCovered: every local-only commit has a patch-equivalent among the remote-only commits (nothing local is
	// unique, so the remote holds all the local work).
	LocalCovered bool
	// RemoteCovered: every remote-only commit has a patch-equivalent among the local-only commits (the local branch
	// holds all the remote's work, so a push loses none of it).
	RemoteCovered bool
	// Unique are the local-only commits with no equivalent on the remote, "<short sha> <subject>", at most
	// uniqueShown of them; UniqueMore counts the rest.
	Unique     []string
	UniqueMore int
}

// patchEquivalence compares a diverged pair's local-only and remote-only commits by stable patch-id, in a scratch
// repository borrowing the same mirrors aheadBehind does. Any failure gives the zero value: no witness.
func (s *Store) patchEquivalence(b budget, mirror, remoteRepo, local, remote string) patchEquiv {
	mirrors := []string{mirror}
	if remoteRepo != "" {
		mirrors = append(mirrors, s.mirrorPath(remoteRepo))
	}
	sc, err := newScratchOf(s.git(), b, mirrors...)
	if err != nil {
		return patchEquiv{}
	}
	defer sc.remove()
	subjects := map[string]string{}
	list := func(args ...string) []string {
		out, err := sc.git("", append([]string{"log", "--format=%H %s"}, args...)...)
		if err != nil {
			return nil
		}
		var shas []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if sha, subject, _ := strings.Cut(line, " "); sha != "" {
				shas = append(shas, sha)
				subjects[sha] = subject
			}
		}
		return shas
	}
	localOnly, remoteOnly := list(local, "^"+remote), list(remote, "^"+local)
	if len(localOnly) == 0 || len(remoteOnly) == 0 || len(localOnly) > patchEquivBound || len(remoteOnly) > patchEquivBound {
		return patchEquiv{}
	}
	all := append(append([]string{}, localOnly...), remoteOnly...)
	ids, ok := sc.patchIDs(all)
	if !ok {
		ids = map[string]string{}
		for _, c := range all {
			ids[c] = sc.patchID(c)
		}
	}
	side := func(commits []string) map[string]bool {
		set := map[string]bool{}
		for _, c := range commits {
			if id := ids[c]; id != "" {
				set[id] = true
			}
		}
		return set
	}
	localIDs, remoteIDs := side(localOnly), side(remoteOnly)
	pe := patchEquiv{LocalCovered: true, RemoteCovered: true}
	for _, c := range localOnly {
		if id := ids[c]; id == "" || !remoteIDs[id] {
			pe.LocalCovered = false
			if len(pe.Unique) < uniqueShown {
				pe.Unique = append(pe.Unique, shortCommit(c)+" "+subjects[c])
			} else {
				pe.UniqueMore++
			}
		}
	}
	for _, c := range remoteOnly {
		if id := ids[c]; id == "" || !localIDs[id] {
			pe.RemoteCovered = false
			break
		}
	}
	return pe
}

// uniqueWords names the unique local commits for a line: "a1b2c3d4 subject, e5f6… and 2 more".
func uniqueWords(unique []string, more int) string {
	out := strings.Join(unique, "; ")
	if more > 0 {
		out += fmt.Sprintf("; and %d more", more)
	}
	return out
}
