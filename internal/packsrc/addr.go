// Package packsrc parses and resolves pack SOURCE addresses (C5).
//
// It is deliberately dependency-free on the rest of the repo: address parsing is
// pure string work worth testing in isolation, and `yolo pack` needs it without
// dragging the config loader in.
//
// Grammar, Terraform's in substance: `//` splits the repository from the in-repo
// path, and query parameters come after the subdirectory segment.
//
//	git+ssh://git@github.com/acme/mono//tools/agent-pack?ref=alice/rust-review
//	git+https://gitlab.acme.internal/eng/mono//agents/pack?ref=v2.1.0
//	file:///home/matt/code/acme-mono/tools/agent-pack
//
// `git+scheme://` (nix/pip style) rather than Terraform's `git::` — it parses
// identically and reads better.
//
// `ref` IS MANDATORY for git sources. An unpinned float is the top-ranked
// anti-pattern in the precedent survey and the specific way kustomize bases and
// chezmoi git-repo externals go wrong: the pack you audited is not the pack you get
// next week. Requiring it means a moving target has to be asked for by name
// (`?ref=main`), not acquired by omission.
package packsrc

import (
	"fmt"
	"net/url"
	"path"
	"strings"
)

// Kind distinguishes the source transports.
type Kind int

const (
	// KindFile is a local directory (file://), fetched by doing nothing.
	KindFile Kind = iota
	// KindGit is a git repository (git+ssh://, git+https://).
	KindGit
)

// Addr is a parsed, validated pack address.
type Addr struct {
	Kind Kind
	// Raw is the address exactly as written, for error messages and the lockfile's
	// record of what the user asked for.
	Raw string
	// Repo is the git clone URL with the `git+` prefix stripped and any subpath and
	// query removed. Empty for KindFile.
	Repo string
	// Path is the in-repo subdirectory (slash-separated, no leading or trailing
	// slash). Empty means the repository root. For KindFile it is the local path.
	Path string
	// Ref is the git ref: a branch, tag, or full commit SHA. It is empty only for
	// the omitted-ref form returned by ParsePackAddress, before Store.Refresh resolves
	// the remote's default branch.
	Ref string
}

// IsLocal reports whether this address needs no fetch.
func (a Addr) IsLocal() bool { return a.Kind == KindFile }

// IsFixedRef reports a source ref the explicit update contract treats as a fixed input: a full commit,
// a fully-qualified tag, or a semantic release-tag spelling. Other ref names may name a moving branch.
func IsFixedRef(ref string) bool {
	if isFullSHA(ref) || strings.HasPrefix(ref, "refs/tags/") {
		return true
	}
	_, ok := ParseVersion(strings.TrimPrefix(ref, "v"))
	return ok
}

// Parse parses and validates a pack address. Git refs are mandatory in the legacy
// address grammar; readable pack sources use ParsePackAddress for the one approved
// omitted-ref form.
//
// Every rejection names what is wrong and what to write instead: an address is
// hand-written config, so a bare "invalid" would send the user to the source.
func Parse(raw string) (Addr, error) {
	return parseAddress(raw, false)
}

// ParsePatchedSource parses a patched fork or extension source. Unlike ordinary pack
// addresses, an omitted ref is meaningful here: it selects the repository-wide latest
// stable release tag.
func ParsePatchedSource(raw string) (Addr, error) {
	return parseAddress(raw, true)
}

// ParsePackAddress parses the same source grammar as Parse but permits a git address
// with no ref. Store.Refresh resolves that omission to the remote's advertised HEAD
// once and records the branch and commit in the lockfile. Callers handling old patch
// source addresses continue to use Parse and retain its mandatory-ref behavior.
func ParsePackAddress(raw string) (Addr, error) {
	return parseAddress(raw, true)
}

func parseAddress(raw string, allowDefaultRef bool) (Addr, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Addr{}, fmt.Errorf("empty pack address")
	}
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return Addr{}, fmt.Errorf("pack address %q has no scheme — write "+
			"file:///abs/path or git+ssh://git@host/org/repo//subdir?ref=main", raw)
	}

	switch {
	case scheme == "file":
		return parseFile(raw, rest)
	case strings.HasPrefix(scheme, "git+"):
		return parseGit(raw, strings.TrimPrefix(scheme, "git+"), rest, allowDefaultRef)
	default:
		return Addr{}, fmt.Errorf("pack address %q: unsupported scheme %q "+
			"(expected file://, git+ssh:// or git+https://)", raw, scheme)
	}
}

// BuildSource is a git source with no ref: `git+<repository>`, then `//<subdir>` for a
// subdirectory source — the identity of a PATCHED fork's build (docs/reference/patched-forks.md §6.3,
// PF-D7), which names the repository and subdirectory and never the ref, so a hold moved from
// `?ref=main` to `?ref=v1.0.1` names the same build. It is a record, not an address: Parse refuses
// it, as it refuses any git source with no `?ref=`, so no source as written can equal it. raw as
// given when it does not parse.
func BuildSource(raw string) string {
	if n, err := ParseNpm(raw); err == nil {
		// An npm source's identity is its package, not its spec, as a git source's is its
		// repository and not its ref: a spec moved from ^1 to 1.4.2 finds the build already there.
		return n.Repo()
	}
	a, err := ParsePatchedSource(raw)
	if err != nil || a.Kind != KindGit {
		return raw
	}
	out := "git+" + a.Repo
	if a.Path != "" {
		out += "//" + a.Path
	}
	return out
}

// parseFile handles file:///abs/path. A local path carries no ref: it is whatever is
// on disk, which is the point of using one during authoring.
func parseFile(raw, rest string) (Addr, error) {
	// A query on a file:// address is almost certainly a copy-paste of a git address
	// and would be silently ignored, so name it.
	if path, q, hasQ := strings.Cut(rest, "?"); hasQ {
		return Addr{}, fmt.Errorf("pack address %q: file:// takes no query parameters "+
			"(got %q). file:// is a directory, read as it is on disk. To name a revision of a local "+
			"repository (a patch branch's ?ref=), write git+file://%s?%s, or a path relative to the pack "+
			"(../..?%s). For a directory, drop the query: %s",
			raw, q, path, q, q, "file://"+path)
	}
	path := "/" + strings.TrimPrefix(rest, "/")
	if strings.Contains(rest, "//") {
		return Addr{}, fmt.Errorf("pack address %q: file:// has no repo/subdir split, "+
			"so `//` is not meaningful — write the full path", raw)
	}
	if err := checkNoDotDot(path, "path"); err != nil {
		return Addr{}, fmt.Errorf("pack address %q: %w", raw, err)
	}
	return Addr{Kind: KindFile, Raw: raw, Path: strings.TrimRight(path, "/")}, nil
}

// parseGit handles git+<transport>://host/repo[//subdir]?ref=...
func parseGit(raw, transport, rest string, allowDefaultRef bool) (Addr, error) {
	// `file` is accepted as a GIT transport (git+file:///path/to/repo.git), distinct
	// from a plain file:// directory: it clones a local repository, so a ref means
	// something. It is what makes this path testable against real git without a
	// network, and it is genuinely useful for a repo on a shared mount.
	switch transport {
	case "ssh", "https", "http", "file":
	default:
		return Addr{}, fmt.Errorf("pack address %q: unsupported git transport %q "+
			"(expected git+ssh://, git+https:// or git+file://)", raw, transport)
	}

	body, query, _ := strings.Cut(rest, "?")

	// `//` splits repo from in-repo path. Split on the LAST occurrence so a
	// transport that legitimately contains `//` cannot confuse it — in practice the
	// body never does, but being explicit costs nothing.
	repoPart, subPath := body, ""
	if i := strings.Index(body, "//"); i >= 0 {
		repoPart, subPath = body[:i], strings.Trim(body[i+2:], "/")
	}
	repoPart = strings.TrimRight(repoPart, "/")
	if repoPart == "" {
		return Addr{}, fmt.Errorf("pack address %q: missing host/repository", raw)
	}
	if err := checkNoDotDot(subPath, "subdirectory"); err != nil {
		return Addr{}, fmt.Errorf("pack address %q: %w", raw, err)
	}
	// One spelling per directory: `tools//pack`, `./tools/pack` and `tools/pack` name one
	// subdirectory, and the store hands this value to git as a literal pathspec and hashes
	// it into a tree's name (Store.treeDir), neither of which normalizes it. `//.` is the
	// repository root. Safe to clean because `..` was refused above.
	if subPath != "" {
		if subPath = path.Clean(subPath); subPath == "." {
			subPath = ""
		}
	}

	ref, err := refFromQuery(raw, query, allowDefaultRef)
	if err != nil {
		return Addr{}, err
	}

	// Normalize before this value is ever compared or used as a cache key: a
	// trailing .git and a redundant trailing slash name the SAME repository, and two
	// spellings of one repo would otherwise fetch and store twice.
	repoURL := transport + "://" + strings.TrimSuffix(repoPart, ".git")
	if transport == "file" {
		// A file transport is a literal local path: `.git` commonly names the bare
		// repository itself and must not be stripped into a different path.
		repoURL = "file://" + "/" + strings.TrimLeft(repoPart, "/")
	}
	if _, err := url.Parse(repoURL); err != nil {
		return Addr{}, fmt.Errorf("pack address %q: not a valid URL: %w", raw, err)
	}
	return Addr{Kind: KindGit, Raw: raw, Repo: repoURL, Path: subPath, Ref: ref}, nil
}

// refFromQuery extracts a ref, allowing it to be omitted only for readable pack addresses.
func refFromQuery(raw, query string, allowDefault bool) (string, error) {
	if query == "" {
		if allowDefault {
			return "", nil
		}
		return "", fmt.Errorf("pack address %q has no ?ref=. Add a tag or commit (?ref=v1.2.0), "+
			"or a branch to follow (?ref=main)", raw)
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return "", fmt.Errorf("pack address %q: bad query %q: %w", raw, query, err)
	}
	for key := range values {
		if key != "ref" {
			return "", fmt.Errorf("pack address %q: unknown query parameter %q "+
				"(only ?ref= is supported)", raw, key)
		}
	}
	ref := strings.TrimSpace(values.Get("ref"))
	if ref == "" {
		return "", fmt.Errorf("pack address %q: empty ?ref= — a git pack must be pinned", raw)
	}
	if err := checkNoDotDot(ref, "ref"); err != nil {
		return "", fmt.Errorf("pack address %q: %w", raw, err)
	}
	// A ref is interpolated into git argv. Refuse anything that could be read as an
	// option rather than a ref; git itself would reject most of these, but failing
	// here names the problem instead of surfacing a git usage error.
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("pack address %q: ref %q must not start with '-'", raw, ref)
	}
	return ref, nil
}

// checkNoDotDot rejects a `..` path segment.
//
// For the subdirectory this is a traversal guard: `//..%2f..` must not reach outside
// the pack. For the REF it guards a different thing — git's `a..b` range syntax —
// which would turn a ref into a revision range and check out something the address
// does not name.
func checkNoDotDot(s, what string) error {
	if s == "" {
		return nil
	}
	if s == ".." || strings.Contains(s, "..") {
		return fmt.Errorf("%s %q must not contain '..'", what, s)
	}
	return nil
}

// CacheKey is the stable identity of a fetched source: repo + ref + subpath. Used
// for the on-disk store layout and for lockfile comparison, which is why Parse
// normalizes before this is built.
func (a Addr) CacheKey() string {
	if a.IsLocal() {
		return "file:" + a.Path
	}
	return a.Repo + "@" + a.Ref + "//" + a.Path
}
