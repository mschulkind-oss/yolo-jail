package hostcmdcheck

import (
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// WithDerivedHints adds the HCH-D3 automatic keep_argv self-hint for the loophole's client_bin and
// call_broker.program, unless an explicit hint already names that bin, which suppresses it.
func WithDerivedHints(e CatalogEntry) CatalogEntry {
	for _, bin := range []string{e.ClientBin, e.CallProgram} {
		if bin == "" || explicitlyNames(e.Hints, bin) {
			continue
		}
		e.Hints = append(e.Hints, Hint{Commands: []string{bin}, Rewrite: RewriteKeepArgv})
	}
	return e
}

func explicitlyNames(hints []Hint, bin string) bool {
	for _, h := range hints {
		for _, c := range h.Commands {
			if c == bin {
				return true
			}
		}
	}
	return false
}

// platformOK reports whether a loophole runs on hostOS (empty platforms run everywhere).
func platformOK(platforms []string, hostOS string) bool {
	if len(platforms) == 0 {
		return true
	}
	for _, p := range platforms {
		if p == hostOS {
			return true
		}
	}
	return false
}

// hintMatches reports whether one hint answers argv. A hint with commands matches by argv[0]'s base
// name (narrowed to its subcommands when declared); arg_globs match any argument.
func hintMatches(h Hint, argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	if len(h.Commands) > 0 && commandMatches(h, argv) {
		return true
	}
	for _, g := range h.ArgGlobs {
		for _, a := range argv[1:] {
			if ok, _ := path.Match(g, a); ok {
				return true
			}
		}
	}
	return false
}

func commandMatches(h Hint, argv []string) bool {
	base := filepath.Base(argv[0])
	found := false
	for _, c := range h.Commands {
		if c == base {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	if len(h.Subcommands) == 0 {
		return true
	}
	for _, a := range argv[1:] {
		if strings.HasPrefix(a, "-") {
			continue
		}
		return containsStr(h.Subcommands, a)
	}
	return false
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// matchingHint picks the hint an entry answers argv with: an executable one if any matches, else
// an advisory one, else none.
func matchingHint(e CatalogEntry, argv []string) (Hint, bool) {
	var advisory Hint
	haveAdvisory := false
	for _, h := range e.Hints {
		if !hintMatches(h, argv) {
			continue
		}
		if h.Rewrite == RewriteAdvisory {
			if !haveAdvisory {
				advisory, haveAdvisory = h, true
			}
			continue
		}
		return h, true
	}
	return advisory, haveAdvisory
}

// sortMatches orders matches by (rank, pack, loophole), HCH-D6, so the result is deterministic.
func sortMatches(ms []Match) {
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].Rank != ms[j].Rank {
			return ms[i].Rank < ms[j].Rank
		}
		if ms[i].Pack != ms[j].Pack {
			return ms[i].Pack < ms[j].Pack
		}
		return ms[i].Loophole < ms[j].Loophole
	})
}
