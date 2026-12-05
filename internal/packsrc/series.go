package packsrc

// series.go reads a patched fork's PATCH SERIES (docs/reference/patched-forks.md §3.2, PF-D2): the
// ordered `git format-patch` files a patched fork replays onto its upstream.
//
//   - Its MEMBERS are the regular files in the `patches` directory whose names end in `.patch`,
//     in byte-wise lexical order of their names, which is `git format-patch`'s 0001-… numbering.
//     Nothing else is read: no series file, no subdirectory, no other extension.
//   - Each member is MAIL-FORMAT, as `git format-patch` writes it, because `git am` makes its
//     commits; a plain `diff -u` is refused, naming the file and the command that makes one.
//   - NO LINK ANYWHERE ON THE WAY: every component of the path from the pack root to each member
//     is checked with lstat, in a fetched pack and a local one alike. The host reads these bytes
//     with a pack's authority, and a link would make the series a read of whatever it names. The
//     reads themselves go through an os.Root of the pack, so a link swapped in after the check
//     still cannot reach outside it, and each member is lstat'd again once open and must be the
//     file the open returned, so one swapped for an in-pack link is refused too (readMember).
//   - At least one member, and the series names its BASE (`base-commit:`, which
//     `git format-patch --base` writes into the first member, or into the cover letter under
//     `--cover-letter`). An empty, missing or unreadable directory is each the fork's reason,
//     never read as "no patches".
//   - A COVER LETTER, the leading 0000-cover-letter.patch `--cover-letter` writes, is read for its
//     base and digested, never replayed; a file with no diff anywhere else is refused.
//   - READ ONCE: a caller reads the series once per act and replays from that copy, so the digest
//     it records describes the bytes it applied.
//
// The SERIES DIGEST (a term coined in the design, §3.2) is the sha256 of the JSON array of
// [name, sha256 of the file's digested bytes] pairs in series order: JSON for the reason ForkRecipe
// uses it, since no separator can be spelled inside a value. A file's DIGESTED BYTES (coined here,
// PF-D61) are its bytes less the two parts `git format-patch` writes differently for an unchanged
// patch, so exporting the same patches again is no edit (digestedBytes). The LEGACY DIGEST is the
// same array over each file's raw bytes, the digest before PF-D61, which a good build recorded then
// names until it is re-keyed (PF-D62).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
)

// MaxSeriesBytes bounds the bytes one series read takes into memory. A series is source text;
// 64 MiB is two orders of magnitude past the largest the design measured (22 members, 17 of them
// carrying built output), and a bound keeps a stray multi-gigabyte file in the directory from
// becoming a host process's memory.
const MaxSeriesBytes = 64 << 20

// Series is a patch series as one read found it.
type Series struct {
	// Dir is the series directory as the manifest names it, relative to the pack's root.
	Dir string
	// Members are the series' patches, in series order.
	Members []SeriesMember
	// Cover is the series' COVER LETTER, nil when it has none: the leading file `git format-patch
	// --cover-letter` writes (0000-cover-letter.patch), which carries no diff and, under --base, the
	// series' only `base-commit:` line. It is read for its base and never replayed (PF-D30).
	Cover *SeriesMember
	// Base is the full commit id the series' `base-commit:` line names: the cover letter's, else
	// the first member's.
	Base string
	// Digest is the series digest, over every file the read took: the cover letter, when there is
	// one, and the members, in series order.
	Digest string
	// LegacyDigest is the digest the same files had before PF-D61, over their raw bytes: what a good
	// build recorded before then names, which the re-key moves to Digest (PF-D62). Nothing records it.
	LegacyDigest string
	// PatchBranch is set when the series is a PATCH BRANCH (patchbranch.go; docs/reference/patched-forks.md §3.5): no
	// members, its Base the patch branch's merge base with the upstream and its Digest PatchBranchDigest of the
	// patch branch's commit. nil for a patch series and the empty one.
	PatchBranch *SeriesPatchBranch
}

// Unresolved reports whether the series is a patch branch no check has resolved on this machine yet
// (UnresolvedPatchBranchSeries): no commit, no base, nothing to walk.
func (s *Series) Unresolved() bool { return s.PatchBranch != nil && s.PatchBranch.Commit == "" }

// Replays reports whether a walk has anything to apply: a member, or a patch branch. False for the EMPTY
// SERIES alone (an unmodified extension), which every entry fits as it stands.
func (s *Series) Replays() bool { return s.Len() > 0 || s.PatchBranch != nil }

// Describe is the series as a fork's line names it: "N patches (series S)", or
// "patch branch <ref>@<commit> of <repo>" for a patch branch.
func (s *Series) Describe() string {
	if s.PatchBranch != nil {
		if s.PatchBranch.Commit == "" {
			return "patch branch " + s.PatchBranch.Source + " (not fetched yet)"
		}
		return "patch branch " + s.PatchBranch.Label() + " of " + s.PatchBranch.Repo
	}
	n := s.Len()
	word := "patches"
	if n == 1 {
		word = "patch"
	}
	return fmt.Sprintf("%d %s (series %s)", n, word, s.ShortDigest())
}

// SeriesMember is one patch of a series, with the bytes the read took.
type SeriesMember struct {
	Name string
	Data []byte
	// Sum is the sha256, in hex, of Data's digested bytes (digestedBytes): what the series digest
	// takes of the file.
	Sum string
}

// Len is the number of patches, for a line that counts them.
func (s *Series) Len() int { return len(s.Members) }

// ShortDigest is the digest as a line names it.
func (s *Series) ShortDigest() string { return shortCommit(s.Digest) }

// SeriesError is why a series cannot be read, as one line naming the file and the fix for its
// cause (§8.1's third row): the fork's reason, never a refused launch.
type SeriesError struct {
	// Path is the pack-relative path the problem is at: the directory, a component on the way to
	// it, or a member.
	Path string
	// Problem says what is wrong, Fix what repairs it.
	Problem, Fix string
	// Err is the underlying error, when there is one.
	Err error
}

func (e *SeriesError) Error() string {
	msg := "patch series " + e.Path + ": " + e.Problem
	if e.Fix != "" {
		msg += " — " + e.Fix
	}
	return msg
}

func (e *SeriesError) Unwrap() error { return e.Err }

// ReadSeries reads a patched fork's series in the directory rel of the pack rooted at packRoot.
func ReadSeries(packRoot, rel string) (*Series, error) { return readSeries(packRoot, rel, forkSeries) }

// ReadTreeSeries is ReadSeries for a patched extension's series (pi-extensions.md PPX-D37): the
// same read, whose errors name an extension's remedies. An extension has no unpatched form a pack
// can declare in its place, so an empty series names the export alone.
func ReadTreeSeries(packRoot, rel string) (*Series, error) {
	return readSeries(packRoot, rel, extensionSeries)
}

// seriesSubject is what owns a series, as its read's errors name it.
type seriesSubject struct {
	// noun is "fork" or "extension", as in "the fork's \"patches\"".
	noun string
	// unpatched is the remedy an empty series names after the export, for a subject that has an
	// unpatched form to declare instead; "" for none.
	unpatched string
}

var (
	forkSeries = seriesSubject{noun: "fork", unpatched: "; to build the upstream unpatched, declare " +
		"a plain fork instead (drop \"patches\")"}
	extensionSeries = seriesSubject{noun: "extension"}
)

func readSeries(packRoot, rel string, who seriesSubject) (*Series, error) {
	if rel == "" || rel == "." || strings.HasPrefix(rel, "/") || path.Clean(rel) != rel ||
		rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, &SeriesError{Path: rel, Problem: "is not a clean path inside the pack",
			Fix: "name a directory relative to the pack's root, e.g. \"patches\""}
	}
	root, err := os.OpenRoot(packRoot)
	if err != nil {
		return nil, &SeriesError{Path: rel, Problem: "the pack's root cannot be opened (" + err.Error() + ")",
			Fix: "check the pack directory's permissions", Err: err}
	}
	defer root.Close()

	// Every component on the way, lstat'd: a link anywhere is refused, as is a component that is
	// not a directory.
	segs := strings.Split(rel, "/")
	for i := range segs {
		at := strings.Join(segs[:i+1], "/")
		fi, err := root.Lstat(at)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if at == rel {
				return nil, &SeriesError{Path: rel, Problem: "the directory does not exist",
					Fix: "correct the " + who.noun + "'s \"patches\" or create the directory", Err: err}
			}
			return nil, &SeriesError{Path: at, Problem: "does not exist, so the series directory " +
				rel + " cannot either", Fix: "correct the " + who.noun + "'s \"patches\" or create the directory", Err: err}
		case err != nil:
			return nil, &SeriesError{Path: at, Problem: "cannot be read (" + err.Error() + ")",
				Fix: "check the path's permissions", Err: err}
		case fi.Mode()&fs.ModeSymlink != 0:
			return nil, &SeriesError{Path: at, Problem: "is a symbolic link, and a series is read " +
				"from the pack itself, never through a link", Fix: "put a regular directory in its place"}
		case !fi.IsDir():
			return nil, &SeriesError{Path: at, Problem: "is not a directory",
				Fix: "correct the " + who.noun + "'s \"patches\" to name the series directory"}
		}
	}
	dir, err := root.Open(rel)
	if err != nil {
		return nil, &SeriesError{Path: rel, Problem: "the directory cannot be read (" + err.Error() + ")",
			Fix: "check its permissions", Err: err}
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return nil, &SeriesError{Path: rel, Problem: "the directory cannot be listed (" + err.Error() + ")",
			Fix: "check its permissions", Err: err}
	}
	var names []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".patch") {
			continue
		}
		at := rel + "/" + e.Name()
		switch t := e.Type(); {
		case t&fs.ModeSymlink != 0:
			return nil, &SeriesError{Path: at, Problem: "is a symbolic link, and a series is read from " +
				"the pack itself, never through a link", Fix: "put the patch file itself in its place"}
		case !t.IsRegular():
			return nil, &SeriesError{Path: at, Problem: "is not a regular file",
				Fix: "a series member is a patch file; rename or remove this one"}
		}
		names = append(names, e.Name())
	}
	if len(names) == 0 {
		return nil, &SeriesError{Path: rel, Problem: "holds no .patch file, and a patched " + who.noun +
			" applies at least one", Fix: "export the series into it with `git format-patch --base=<upstream " +
			"commit> -o " + rel + " <upstream commit>..HEAD`" + who.unpatched}
	}
	sort.Strings(names) // byte-wise, which is format-patch's 0001-… order
	s := &Series{Dir: rel}
	total := 0
	var read []SeriesMember // every file taken, the cover letter included, for the digest
	for i, name := range names {
		at := rel + "/" + name
		data, err := readMember(root, at, MaxSeriesBytes-total, who.noun)
		if err != nil {
			return nil, err
		}
		total += len(data)
		if !mailFormat(data) {
			return nil, &SeriesError{Path: at, Problem: "is not a mail-format patch (the first line of " +
				"`git format-patch` output is \"From <commit> Mon Sep 17 00:00:00 2001\"), and `git am` " +
				"makes the series' commits", Fix: "export the commit with `git format-patch` rather " +
				"than `diff -u` or `git diff`"}
		}
		sum := sha256.Sum256(digestedBytes(data))
		m := SeriesMember{Name: name, Data: data, Sum: hex.EncodeToString(sum[:])}
		read = append(read, m)
		if !strings.Contains(string(data), "\ndiff --git ") {
			if i == 0 && isCoverLetterName(name) {
				// THE COVER LETTER: `--cover-letter --base` writes the series' base here and in no
				// patch, so it is read for that, and is not a member.
				s.Cover = &m
				continue
			}
			return nil, &SeriesError{Path: at, Problem: "carries no diff (an empty commit, or a cover letter " +
				"that is not the series' first file), so it makes no commit to replay",
				Fix: "remove it from the series directory"}
		}
		s.Members = append(s.Members, m)
	}
	if len(s.Members) == 0 {
		return nil, &SeriesError{Path: rel, Problem: "holds a cover letter and no patch, and a patched " + who.noun + " " +
			"applies at least one", Fix: "export the series into it with `git format-patch --base=<upstream " +
			"commit> -o " + rel + " <upstream commit>..HEAD`"}
	}
	first := s.Members[0]
	base, ok := baseCommit(first.Data)
	if s.Cover != nil {
		coverBase, coverOK := baseCommit(s.Cover.Data)
		switch {
		case coverOK && ok && coverBase != base:
			return nil, &SeriesError{Path: rel + "/" + s.Cover.Name, Problem: "names the base " + coverBase +
				" and " + first.Name + " names " + base + ", and a series has one base", Fix: "re-export " +
				"the series with `git format-patch --base=<upstream commit>`"}
		case coverOK:
			base, ok = coverBase, true
		}
	}
	if !ok {
		return nil, &SeriesError{Path: rel + "/" + first.Name, Problem: "names no base commit (the " +
			"\"base-commit:\" line), and the series is replayed from its base", Fix: "re-export the " +
			"series with `git format-patch --base=<upstream commit>`"}
	}
	s.Base = base
	s.Digest = SeriesDigest(read)
	s.LegacyDigest = legacySeriesDigest(read)
	return s, nil
}

// legacySeriesDigest is the series digest as yolo computed it before PF-D61: over each file's raw
// bytes, the mbox first line and the signature included.
func legacySeriesDigest(read []SeriesMember) string {
	raw := make([]SeriesMember, len(read))
	for i, m := range read {
		sum := sha256.Sum256(m.Data)
		raw[i] = SeriesMember{Name: m.Name, Sum: hex.EncodeToString(sum[:])}
	}
	return SeriesDigest(raw)
}

// gitSignatureSep opens the signature `git format-patch` appends to each file it writes: the line
// "-- ", then the signature, the git version by default, then a blank line.
var gitSignatureSep = []byte("\n-- \n")

// digestedBytes is what the series digest takes of a series file (PF-D61): its bytes less the two
// parts `git format-patch` writes differently for an unchanged patch — the mbox
// "From <commit> Mon Sep 17 00:00:00 2001" first line, which names the commit the patch was exported
// from and so moves with every rebase or amend; and the signature trailer
// "-- \n<git version>\n\n", which moves with the exporter's git. The trailer is taken out only
// where it is git's own: it ends the file, and its one line opens with a digit, as every git
// version does. No line of a diff opens with a digit, so a hunk whose last line removes the line
// "- " (and so reads "-- ") is never taken for one; a custom `--signature` stays in.
func digestedBytes(data []byte) []byte {
	if mailFormat(data) {
		_, rest, _ := bytes.Cut(data, []byte("\n"))
		data = rest
	}
	i := bytes.LastIndex(data, gitSignatureSep)
	if i < 0 {
		return data
	}
	line, tail, ok := bytes.Cut(data[i+len(gitSignatureSep):], []byte("\n"))
	if ok && len(line) > 0 && line[0] >= '0' && line[0] <= '9' && (len(tail) == 0 || string(tail) == "\n") {
		return data[:i+1]
	}
	return data
}

// EmptySeries is the series an UNMODIFIED EXTENSION carries (docs/reference/pi-extension-store-builds.md
// §4.2, XB-D1, XB-D4): no member, no base, no directory, and the digest of no files, which is a fixed
// value no series ReadSeries returns can have (every one holds a member), so a patched and an
// unmodified build of one commit never share a recipe. Its replay onto an entry is that entry's tree
// (WalkSeries).
func EmptySeries() *Series { return &Series{Digest: SeriesDigest(nil)} }

// isCoverLetterName reports whether a series file is named as `git format-patch --cover-letter`
// names its cover letter: 0000-cover-letter.patch, under -v<n> v<n>-0000-cover-letter.patch.
func isCoverLetterName(name string) bool {
	return strings.HasSuffix(name, "0000-cover-letter.patch")
}

// SeriesDigest is the series digest of the files a read took (a cover letter first, when there is
// one, then the members): the sha256 of the JSON array of [name, content sha256] pairs, in order.
func SeriesDigest(members []SeriesMember) string {
	pairs := make([][2]string, len(members))
	for i, m := range members {
		pairs[i] = [2]string{m.Name, m.Sum}
	}
	canonical, _ := json.Marshal(pairs)
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// readMember reads one member through the pack's root, taking at most budget bytes, and refuses
// anything that is not a regular file once opened and a member that became a link since the
// listing.
//
// THE LINK CHECK IS AFTER THE OPEN. os.Root follows a symbolic link that stays inside the root
// whatever O_NOFOLLOW says (measured, go 1.26.7: a root holding the link a.patch -> b.txt opens
// and reads b.txt), so the open alone would read a member swapped for an in-pack link after the
// lstat walk. The name is lstat'd once the file is open, and must still be a regular file and the
// very file the open returned (os.SameFile); a swap either way is refused. The root still keeps
// every read inside the pack.
func readMember(root *os.Root, at string, budget int, noun string) ([]byte, error) {
	f, err := root.OpenFile(at, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, &SeriesError{Path: at, Problem: "cannot be read (" + err.Error() + ")",
			Fix: "check its permissions, and that it is a regular file rather than a link", Err: err}
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, &SeriesError{Path: at, Problem: "is not a regular file",
			Fix: "a series member is a patch file; rename or remove this one", Err: err}
	}
	if li, err := root.Lstat(at); err != nil || li.Mode()&fs.ModeSymlink != 0 || !os.SameFile(fi, li) {
		return nil, &SeriesError{Path: at, Problem: "is a symbolic link, or changed while the series was " +
			"read, and a series is read from the pack itself, never through a link",
			Fix: "put the patch file itself in its place, and read the series again", Err: err}
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(budget)+1))
	if err != nil {
		return nil, &SeriesError{Path: at, Problem: "cannot be read (" + err.Error() + ")",
			Fix: "check its permissions", Err: err}
	}
	if len(data) > budget {
		return nil, &SeriesError{Path: at, Problem: fmt.Sprintf("takes the series past %d MiB, the "+
			"most one read takes", MaxSeriesBytes>>20), Fix: "a series is source text: keep built " +
			"output out of it, and let the " + noun + "'s `build` make it"}
	}
	return data, nil
}

// mailFormat reports whether data opens the way `git format-patch` output does: the mbox
// "From <commit id> " line.
func mailFormat(data []byte) bool {
	line, _, _ := strings.Cut(string(data[:min(len(data), 200)]), "\n")
	rest, ok := strings.CutPrefix(line, "From ")
	if !ok {
		return false
	}
	id, _, ok := strings.Cut(rest, " ")
	return ok && isHexID(id)
}

// baseCommit finds the `base-commit: <id>` line `git format-patch --base` writes.
func baseCommit(data []byte) (string, bool) {
	for _, line := range strings.Split(string(data), "\n") {
		if id, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "base-commit: "); ok {
			id = strings.TrimSpace(id)
			if isHexID(id) {
				return strings.ToLower(id), true
			}
		}
	}
	return "", false
}

// isHexID reports whether s is a full object id: 40 hex digits (SHA-1) or 64 (SHA-256).
func isHexID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}
