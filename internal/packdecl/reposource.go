package packdecl

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// RepoSourcePrefix spells a repo-relative source on `from`: `from = "//tools/demo-cli"` names
// tools/demo-cli at the repository root, where a bare `from` names a path inside the pack's own
// directory (OQ-RSM1 Option B, docs/design/pack-repo-relative-sources.md#2-pure-vs-effectful-architecture-and-one-writer-rules).
const RepoSourcePrefix = "//"

// StagedRepoSourcesDir is the reserved directory of a staged pack tree that holds every declared
// repo-relative source at `<StagedRepoSourcesDir>/<repo-rel-path>` (RSM-D3). A source pack may not
// carry an entry by this name, so a repo source cannot be spoofed by a pack's own file.
const StagedRepoSourcesDir = ".yolo-repo-sources"

// SourceRoot says which directory a contribution's `from` resolves against.
type SourceRoot int

const (
	// SourceRootPack resolves `from` against the pack root (the historical meaning of `from`).
	SourceRootPack SourceRoot = iota
	// SourceRootRepo resolves `from` against the repository root (`from = "//..."`).
	SourceRootRepo
)

// SourceSpec is a contribution's source once its spelling is read: the root it resolves against
// and the clean relative path beneath that root, with the RepoSourcePrefix removed.
type SourceSpec struct {
	Root SourceRoot
	Path string
}

// IsRepoRelativeFrom reports whether a `from` value spells a repo-relative source.
func IsRepoRelativeFrom(from string) bool { return strings.HasPrefix(from, RepoSourcePrefix) }

// SourceSpec reads the contribution's `from` spelling. A zero `from` yields the zero spec, which
// names the pack root itself.
func (c Contribution) SourceSpec() SourceSpec {
	if IsRepoRelativeFrom(c.From) {
		return SourceSpec{Root: SourceRootRepo, Path: strings.TrimPrefix(c.From, RepoSourcePrefix)}
	}
	return SourceSpec{Root: SourceRootPack, Path: c.From}
}

// StagedRelPath is where the source sits inside a staged pack tree: a repo-relative source lives
// under StagedRepoSourcesDir, and a pack-relative one is already at its own path.
func (s SourceSpec) StagedRelPath() string {
	if s.Root == SourceRootRepo {
		return path.Join(StagedRepoSourcesDir, s.Path)
	}
	return s.Path
}

// StagedSourcePath is where a `from` spelling sits inside a staged pack tree: the spelling's
// SourceSpec().StagedRelPath(). Every reader of a files or program source goes through it, so a
// `from = "//..."` is read from .yolo-repo-sources and never from the pack-relative path it names.
func StagedSourcePath(from string) string {
	return Contribution{From: from}.SourceSpec().StagedRelPath()
}

// readsRepoSource reports whether a contribution may spell its source repo-relative: an ordinary
// `files` entry (not a destination) or a program built from its pack's own tree.
func (c Contribution) readsRepoSource() bool {
	return (c.Kind == KindFiles && c.Agent == "") || (c.Kind == KindProgram && c.Via == ViaPack)
}

// PlanRepoSources returns the repo-relative paths a manifest's contributions read, sorted, with
// any path inside another declared path removed so each file is materialized at most once. A
// pack-relative `from` contributes nothing. The result is pure: it reads no file.
func PlanRepoSources(contributions []Contribution) []string {
	seen := map[string]bool{}
	for _, c := range contributions {
		if !c.readsRepoSource() {
			continue
		}
		if spec := c.SourceSpec(); spec.Root == SourceRootRepo {
			seen[spec.Path] = true
		}
	}
	sorted := make([]string, 0, len(seen))
	for p := range seen {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	var kept []string
	for _, p := range sorted {
		if !coveredByAny(p, kept) {
			kept = append(kept, p)
		}
	}
	return kept
}

// coveredByAny reports whether p is one of, or lies beneath, a path already kept. kept is sorted,
// so an ancestor always precedes its descendants.
func coveredByAny(p string, kept []string) bool {
	for _, k := range kept {
		if k == "." || p == k || strings.HasPrefix(p, k+"/") {
			return true
		}
	}
	return false
}

// repoSourceProblems validates a `from = "//..."` spelling. The caller routes only repo-relative
// spellings here, so every refusal below is about the repo-relative form itself.
func repoSourceProblems(label string, c Contribution) []string {
	if !c.readsRepoSource() {
		return []string{fmt.Sprintf("%s: a repo-relative source (%q) is taken only by a files entry or a "+
			"program delivered via %q — point from at a path inside the pack, or move the content into "+
			"the pack directory", label, c.From, ViaPack)}
	}
	rest := strings.TrimPrefix(c.From, RepoSourcePrefix)
	if rest == "" {
		return []string{fmt.Sprintf("%s: %q names no repository path after \"//\" — name one, such as \"//tools/demo-cli\"", label, c.From)}
	}
	if rest == "." {
		if c.Kind == KindFiles {
			return []string{fmt.Sprintf("%s: \"//.\" would copy the whole repository into the jail — name the file or directory to ship, such as \"//shared/rules\"", label)}
		}
		return nil
	}
	if strings.ContainsAny(rest, ":\\\x00\r\n") {
		return []string{fmt.Sprintf("%s: %q must not contain \":\", a backslash, or a control character", label, c.From)}
	}
	for _, seg := range strings.Split(rest, "/") {
		switch seg {
		case "..":
			return []string{fmt.Sprintf("%s: %q must not contain \"..\"", label, c.From)}
		case ".git", ".yolo", "node_modules", StagedRepoSourcesDir:
			return []string{fmt.Sprintf("%s: %q names %q, which is never pack content — name the source directory itself", label, c.From, seg)}
		}
	}
	if strings.HasPrefix(rest, "/") || path.Clean(rest) != rest {
		return []string{fmt.Sprintf("%s: %q must be a clean repository-relative path, such as \"//tools/demo-cli\"", label, c.From)}
	}
	return nil
}
