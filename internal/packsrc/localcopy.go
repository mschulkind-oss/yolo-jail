package packsrc

// localcopy.go is the LAUNCH-TIME COPY DECISION for a git pack that names a clone with `local`
// (docs/reference/local-pack-clones.md#the-copy-rule, LPC-D8..LPC-D11): which copy of the branch a
// launch runs, the clone's working tree or origin's tip, and the one line that says so.
//
//   - THE DECISION ONLY. It stages nothing. Where it says CopyWorkingTree, the working-tree staging
//     (§6.4, slice 6) reads the decision's record (SaveLocalCopyRecord, LoadLocalCopyRecord) and
//     `stagePackEntry` is its call site; until then the pack is staged from origin's tip as before, and the
//     lockfile still records that commit.
//   - ORIGIN'S TIP is the mirror's commit for the ref, from the address the pack names (LPC-D11), after the
//     launch's probe and fetch. The clone's remote only has to name the same repository (chooseCloneFrom,
//     PF-D101/PF-D104 over a one-element list).
//   - NEVER A REFUSAL (LPC-D8). An absent clone, one that is not a repository, one whose remote names
//     another repository, one on another branch, a tag, an unreadable one: each runs origin's copy and says why.
//   - READ ONLY. Every read of the clone is `git -C <clone>` with GIT_OPTIONAL_LOCKS=0 and fsmonitor off, in a
//     budget of its own (LocalCopyDeadline) so a check that spent its deadline waiting on the network still
//     reads the clone.
//   - THE PURE HALF is decideLocalCopy over localFacts; the reading half is Store.localCopyFacts.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// LocalCopyDeadline bounds the clone's local git reads for one pack: reads that a huge or wedged
// working tree could still stall, in which case the clone is not used and origin's copy runs.
const LocalCopyDeadline = 30 * time.Second

// localCopyBudget starts a budget for local clone inspection and working-tree staging.
func (s *Store) localCopyBudget() (budget, context.CancelFunc) {
	if s.localBudgetHook != nil {
		return s.localBudgetHook(s.parentCtx(), LocalCopyDeadline)
	}
	if s.newBudgetHook != nil {
		return s.newBudgetHook(s.parentCtx(), LocalCopyDeadline)
	}
	ctx, cancel := context.WithTimeout(s.parentCtx(), LocalCopyDeadline)
	return budget{ctx: ctx, d: LocalCopyDeadline}, cancel
}

// LocalCopy names the copy of a `local` pack a launch runs.
type LocalCopy string

const (
	// CopyOrigin is the pack's own mirror at origin's tip.
	CopyOrigin LocalCopy = "origin"
	// CopyWorkingTree is the clone's working tree as it is on disk.
	CopyWorkingTree LocalCopy = "working-tree"
)

// Relations a decision records. "unusable" is a clone that cannot answer (the line says why), "absent" no clone
// at the path, "unverified" a check that could not reach origin, "origin-gone" a fetch that showed origin no
// longer has the branch; the rest are the clone's branch against origin's tip.
const (
	relEqual      = "equal"
	relAhead      = "ahead"
	relBehind     = "behind"
	relDiverged   = "diverged"
	relAbsent     = "absent"
	relUnusable   = "unusable"
	relUnverified = "unverified"
	relOriginGone = "origin-gone"
	relRewritten  = "rewritten"
	relUnrelated  = "unrelated"
)

// LocalCopyDecision is one launch's answer for one `local` pack. It is also the pack's launch record
// (LoadLocalCopyRecord).
type LocalCopyDecision struct {
	Name, Ref string
	// Clone is the path `local` names, as the line prints it.
	Clone string
	// Copy is what runs.
	Copy LocalCopy
	// OriginCommit is origin's tip as the mirror holds it ("" when origin has no such branch); CloneCommit is the
	// clone's branch tip ("" when the clone did not answer).
	OriginCommit, CloneCommit string
	Relation                  string
	// Ahead is the clone's commits origin lacks, Behind origin's the clone lacks.
	Ahead, Behind int
	// Dirty is any tracked change or untracked-not-ignored file UNDER THE PACK'S DIRECTORY (a change elsewhere in
	// the repository is not the pack's); Changed counts the first, Untracked the second. Files is the pack's file
	// set, the count the line shows. LocalDirty is whether the config opted into staging dirty working-tree files
	// (`dirty = true`); when false, only the committed branch tip `refs/heads/<ref>` is staged.
	Dirty              bool
	LocalDirty         bool
	Changed, Untracked int
	Files              int
	// Verified is whether this launch's check reached origin.
	Verified bool
	// Warn is whether the line is printed as a warning.
	Warn bool
	// Line is the provenance line, without the pack's name.
	Line string
	// At is when the decision was taken, unix seconds.
	At int64
}

// localFacts is everything the decision reads, gathered with git (localCopyFacts) or written by a test.
type localFacts struct {
	Name, Ref, Repo, Path string
	// Tag is a ref that is a tag upstream: no clone answers for it.
	Tag bool
	// Absent is no directory at Path; NotUsed is why a clone that is there cannot answer, "" for one that can.
	Absent  bool
	NotUsed string
	// Remote is the clone's remote that names the repository.
	Remote string
	// OriginCommit and CloneCommit are the two tips; Ahead and Behind the clone's relation to origin's.
	OriginCommit, CloneCommit string
	Ahead, Behind             int
	// Rewritten: diverged, and the clone's tip WAS ONCE origin's (PF-D99, 2026-11-27) — origin was rewritten
	// elsewhere and the clone holds nothing unpushed.
	Rewritten bool
	// ByPatch: Rewritten rests on the patch-equivalence witness (PF-D99, 2026-12-03) — every unpushed commit has a
	// patch-equivalent on origin. Unique names the commits with none (bounded), UniqueMore the rest, and PushSafe is
	// true when every commit origin has that the clone lacks is a patch-equivalent of a clone commit.
	ByPatch    bool
	Unique     []string
	UniqueMore int
	PushSafe   bool
	// Unrelated: the clone's branch and origin's tip share NO history (git merge-base finds none), so Ahead and
	// Behind count two unrelated histories.
	Unrelated          bool
	Changed, Untracked int
	LocalDirty         bool
	// Files is the working tree's file set (workingtree.go) and Scope the in-repo directory the pack, and so the
	// dirty count and the file set, is limited to ("" for the whole repository).
	Files  int
	Scope  string
	Subdir string
	// Home is the home directory a line writes as ~ ("" writes every path out).
	Home string
	// Verified is a check that reached origin; FetchCause says why not, LastFetched when it last did.
	Verified    bool
	FetchCause  string
	LastFetched time.Time
	Now         time.Time
}

// shown is the clone's path as a line prints it: ~ for the home directory (§7).
func (f localFacts) shown() string { return TildePath(f.Path, f.Home) }

// word is the clone's path as one shell word in a command a line names. A ~ stays outside the quotes so the
// command works pasted, as §7's examples show.
func (f localFacts) word() string {
	shown := f.shown()
	if shown == "~" {
		return shown
	}
	if rest, ok := strings.CutPrefix(shown, "~/"); ok {
		return "~/" + shquote.QuoteDisplay(rest)
	}
	return shquote.QuoteDisplay(shown)
}

// fileCount is the one rule for the pack's file count (§6.4): every working-tree line ends its parenthetical
// with "; N files", so the count rides every line the same way; nothing when the set could not be read.
func (f localFacts) fileCount() string {
	if f.Files <= 0 {
		return ""
	}
	return fmt.Sprintf("; %d %s", f.Files, plural(f.Files, "file", "files"))
}

// TildePath writes path with a leading home directory as ~. Only a whole path component matches, so
// /home/me-other is not under /home/me.
func TildePath(path, home string) string {
	home = strings.TrimRight(home, "/")
	switch {
	case home == "" || path == "":
		return path
	case path == home:
		return "~"
	case strings.HasPrefix(path, home+"/"):
		return "~" + path[len(home):]
	}
	return path
}

// decideLocalCopy is the §6.3 rule, pure. It never errors: every input has an answer.
func decideLocalCopy(f localFacts) LocalCopyDecision {
	d := LocalCopyDecision{
		Name: f.Name, Ref: f.Ref, Clone: f.Path, OriginCommit: f.OriginCommit, CloneCommit: f.CloneCommit,
		Ahead: f.Ahead, Behind: f.Behind, Changed: f.Changed, Untracked: f.Untracked, Files: f.Files,
		Dirty: f.Changed+f.Untracked > 0, LocalDirty: f.LocalDirty, Verified: f.Verified, At: f.Now.Unix(),
	}
	remote := f.Remote
	if remote == "" {
		remote = "origin"
	}
	git := func(args ...string) string {
		return "git -C " + f.word() + " " + shquote.JoinDisplay(args)
	}
	origin := func(rel, why string, warn bool) LocalCopyDecision {
		d.Copy, d.Relation, d.Warn = CopyOrigin, rel, warn
		d.Line = "origin " + f.Ref + " " + shortCommit(f.OriginCommit) + " (" + why + ")"
		return d
	}
	working := func(rel string, warn bool, line string) LocalCopyDecision {
		d.Copy, d.Relation, d.Warn, d.Line = CopyWorkingTree, rel, warn, line
		return d
	}
	modeLabel := "committed branch tip " + f.Ref
	if f.LocalDirty {
		modeLabel = "working tree, dirty = true"
	}
	uncommitted := ""
	if n := f.Changed + f.Untracked; n > 0 {
		uncommitted = fmt.Sprintf("%d uncommitted %s", n, plural(n, "file", "files"))
		if f.Untracked > 0 {
			uncommitted += fmt.Sprintf(" (%d untracked)", f.Untracked)
		}
		if f.LocalDirty {
			uncommitted += " included (dirty = true)"
		} else {
			uncommitted += " ignored (dirty = false; set dirty = true to include)"
		}
	}
	describe := func(parts ...string) string {
		out := []string{modeLabel}
		for _, p := range append(parts, uncommitted) {
			if p != "" {
				out = append(out, p)
			}
		}
		return "local " + f.shown() + " (" + strings.Join(out, ", ") + f.fileCount() + ")"
	}
	modeDesc := modeLabel
	if uncommitted != "" {
		modeDesc += ", " + uncommitted
	}
	push := func(args ...string) string {
		return git(append([]string{"push"}, append(args, "--", remote, f.Ref)...)...)
	}

	switch {
	case f.Tag:
		return origin(relUnusable, "clone "+f.shown()+" not used: "+f.Ref+" is a tag upstream — name the branch the pack follows", true)
	case f.Absent:
		return origin(relAbsent, "no local clone at "+f.shown()+" — git clone "+f.Repo+" "+f.word(), false)
	case f.NotUsed != "":
		return origin(relUnusable, "clone "+f.shown()+" not used: "+f.NotUsed, true)
	case f.OriginCommit == "":
		// Origin has no such branch (a fetch that succeeded and shows it gone), or the held copy is missing and
		// the check could not say: the clone's work is all there is.
		if !f.Verified {
			return working(relUnverified, true, unverifiedLine(f, describe))
		}
		return working(relOriginGone, true, describe("not on origin — "+push()+" restores it"))
	case !f.Verified:
		return working(relUnverified, true, unverifiedLine(f, describe))
	case f.CloneCommit == f.OriginCommit:
		return working(relEqual, false, describe("equal to origin"))
	case f.Ahead > 0 && f.Behind > 0 && f.Rewritten:
		reset := git("reset", "--hard", remote+"/"+f.Ref)
		witness := "its tip was once origin's tip and origin was rewritten, so nothing in it is unpushed"
		if f.ByPatch {
			witness = "every commit in it has a patch-equivalent on origin and origin was rewritten, so nothing in it is unpushed"
		}
		if f.LocalDirty && d.Dirty {
			return working(relRewritten, true, describe("origin was rewritten, so the clone is stale: "+witness)+" — to move your changes onto origin: "+git("stash")+", "+reset+", "+git("stash", "pop"))
		}
		ignored := ""
		if uncommitted != "" {
			ignored = "; " + uncommitted
		}
		return origin(relRewritten, "clone "+f.shown()+" is stale: "+witness+ignored+" — "+reset, true)
	case f.Ahead > 0 && f.Behind > 0 && f.Unrelated:
		// NO SHARED HISTORY (LPC-D18): origin's history was replaced, so the counts compare two unrelated
		// histories and a push would overwrite origin. Reported, not resolved: the clone still runs.
		return working(relUnrelated, true, fmt.Sprintf("%s shares no history with origin — origin's history was replaced, "+
			"so the clone is stale and a push would overwrite origin; get origin's: mv %s %s.old && git clone %s %s, "+
			"or %s && %s (git pull refuses unrelated histories)",
			describe(), f.word(), f.word(), f.Repo, f.word(),
			git("fetch", "--", remote, f.Ref), git("reset", "--hard", remote+"/"+f.Ref)))
	case f.Ahead > 0 && f.Behind > 0 && f.PushSafe:
		return working(relDiverged, true, fmt.Sprintf("local %s (%s%s) has diverged from origin: %d unpushed, %d behind, "+
			"each of the %d a patch-equivalent of an unpushed commit — if you rebased: %s; if origin is the newer side: %s",
			f.shown(), modeDesc, f.fileCount(), f.Ahead, f.Behind, f.Behind, push("--force-with-lease"), git("reset", "--hard", remote+"/"+f.Ref)))
	case f.Ahead > 0 && f.Behind > 0:
		// A GENUINE DIVERGENCE: each side holds work the other lacks, so no force-push is offered.
		unique := ""
		if len(f.Unique) > 0 {
			unique = " — only in the clone: " + uniqueWords(f.Unique, f.UniqueMore)
		}
		return working(relDiverged, true, fmt.Sprintf("local %s (%s%s) has diverged from origin: %d unpushed, %d behind%s — "+
			"rebase the clone onto origin, or, if origin is the newer side: %s",
			f.shown(), modeDesc, f.fileCount(), f.Ahead, f.Behind, unique, git("reset", "--hard", remote+"/"+f.Ref)))
	case f.Ahead > 0:
		return working(relAhead, false, describe(fmt.Sprintf("%d unpushed %s", f.Ahead, plural(f.Ahead, "commit", "commits"))))
	case f.LocalDirty && d.Dirty:
		return working(relBehind, true, fmt.Sprintf("local %s (%s%s) is behind origin by %d and has uncommitted changes — %s",
			f.shown(), modeDesc, f.fileCount(), f.Behind, git("pull")))
	case d.Dirty:
		return origin(relBehind, fmt.Sprintf("clone is %d behind origin (%s) — %s", f.Behind, uncommitted, git("pull")), false)
	}
	return origin(relBehind, fmt.Sprintf("clone is %d behind origin and clean — %s", f.Behind, git("pull")), false)
}

// unverifiedLine is the line of a clone run because origin could not be checked.
func unverifiedLine(f localFacts, describe func(...string) string) string {
	last := "never fetched"
	if !f.LastFetched.IsZero() {
		last = "last fetched " + agoWords(f.Now.Sub(f.LastFetched))
	}
	cause := f.FetchCause
	if cause == "" {
		cause = "origin could not be checked"
	}
	return describe("not verified: "+cause+", "+last) + " — yolo pack update when online"
}

// LocalLine is the pack's provenance line for the launch, and whether it prints as a warning; "" for a pack
// with no `local`.
func (o Outcome) LocalLine() (string, bool) {
	if o.Local == nil || o.Local.Line == "" {
		return "", false
	}
	return o.Name + "  " + o.Local.Line, o.Local.Warn
}

// localCopyFor is the launch's decision for one `local` item: it reads the clone and decides. originCommit is
// the mirror's commit for the ref ("" when origin lacks the branch), and fetchErr why the check
// could not reach origin (nil when it did).
func (s *Store) localCopyFor(it refreshItem, originCommit string, fetchErr error, now time.Time) *LocalCopyDecision {
	b, cancel := s.localCopyBudget()
	defer cancel()
	f := localFacts{
		Name: it.name, Ref: strings.TrimPrefix(it.addr.Ref, "refs/heads/"), Repo: it.addr.Repo, Path: it.local,
		OriginCommit: originCommit, Verified: fetchErr == nil, Now: now, LocalDirty: it.localDirty,
		Scope: scopeOf(it.addr.Path, it.subdir), Subdir: it.subdir, Home: s.getenv("HOME"),
	}
	if fetchErr != nil {
		f.FetchCause = checkCause(fetchErr)
	}
	if secs := s.stampAt(it.addr); secs > 0 {
		f.LastFetched = time.Unix(secs, 0)
	}
	// A tag or a full commit is no branch, whatever the pack wrote: config cannot know a short name is a tag
	// upstream, the mirror can.
	if kind, _, _, err := s.classifyRef(s.mirrorPath(it.addr.Repo), it.addr.Ref); err == nil && (kind == refTag || kind == refCommit) {
		f.Tag = true
	} else {
		s.readLocalClone(b, it.addr, &f)
	}
	if f.Verified && originCommit != "" {
		s.recordSeenTip(it.addr.Repo, f.Ref, originCommit) // the tips origin showed, for wasRemoteTip
	}
	d := decideLocalCopy(f)
	return &d
}

// cloneReader is a read-only git run against the clone: -C, never --git-dir, because this is a work tree,
// which the store's own runs (bare mirrors) do not read.
func (s *Store) cloneReader(b budget, path string) func(args ...string) (string, error) {
	return func(args ...string) (string, error) {
		return s.runEnv(b, "", []string{"GIT_OPTIONAL_LOCKS=0"}, append([]string{"-C", path, "-c", "core.fsmonitor=false"}, args...)...)
	}
}

// inspectClone fills f with what the clone alone says (§6.2), or why it cannot answer: no directory, no
// repository, no remote naming the pack's repository, no tracking ref, HEAD off the branch. It reports whether
// the clone answered. It reads no origin.
func (s *Store) inspectClone(b budget, a Addr, f *localFacts) bool {
	fi, err := os.Stat(f.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		f.Absent = true
		return false
	case err != nil:
		f.NotUsed = "it cannot be read (" + oneLine(err) + ") — fix its permissions, or remove local"
		return false
	case !fi.IsDir():
		f.NotUsed = "it is not a directory — git clone " + a.Repo + " <path>, or remove local"
		return false
	}
	read := s.cloneReader(b, f.Path)
	top, err := read("rev-parse", "--show-toplevel")
	if top = strings.TrimSpace(top); err != nil || top == "" {
		f.NotUsed = "it is not a git clone — git clone " + a.Repo + " " + f.word() + ", or remove local"
		return false
	}
	clone := LocalClone{Dir: filepath.Clean(top)}
	if out, err := read("config", "--get-regexp", `^remote\..*\.url$`); err == nil {
		for _, line := range strings.Split(out, "\n") {
			key, url, ok := strings.Cut(strings.TrimSpace(line), " ")
			if ok {
				name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
				clone.Remotes = append(clone.Remotes, CloneRemote{Name: name, URL: strings.TrimSpace(url)})
			}
		}
	}
	ch := s.chooseCloneFrom(Addr{Kind: KindGit, Repo: a.Repo, Ref: f.Ref}, []LocalClone{clone})
	switch {
	case ch.match == nil && ch.why != "":
		// The reason names the clone by its path; a line shows it as ~ (§7).
		f.NotUsed = strings.ReplaceAll(strings.ReplaceAll(ch.why, f.Path, f.word()), clone.Dir, f.word())
		return false
	case ch.match == nil:
		f.NotUsed = "no remote of the clone names " + a.Repo + " — fix the remote, or the pack's git url"
		return false
	}
	f.Remote = ch.match.Remote.Name
	head, err := read("symbolic-ref", "-q", "HEAD")
	if head = strings.TrimSpace(head); head != "refs/heads/"+f.Ref {
		on := "no branch (a detached HEAD)"
		if err == nil {
			on = "branch " + strings.TrimPrefix(head, "refs/heads/")
		}
		f.NotUsed = "it is on " + on + ", not " + f.Ref + " — git -C " + f.word() + " switch " + shquote.QuoteDisplay(f.Ref)
		return false
	}
	return true
}

// readLocalClone fills f with what the clone says, or why it cannot answer, and, for one that answers, its
// branch against origin's tip and its working tree's state.
func (s *Store) readLocalClone(b budget, a Addr, f *localFacts) {
	if !s.inspectClone(b, a, f) {
		return
	}
	read := s.cloneReader(b, f.Path)
	tip, err := read("rev-parse", "--verify", "--quiet", "refs/heads/"+f.Ref+"^{commit}")
	if f.CloneCommit = strings.TrimSpace(tip); err != nil || f.CloneCommit == "" {
		f.NotUsed = "its branch " + f.Ref + " has no commit yet"
		return
	}
	if f.OriginCommit != "" && f.OriginCommit != f.CloneCommit {
		common, err := read("rev-parse", "--path-format=absolute", "--git-common-dir")
		if err == nil {
			f.Ahead, f.Behind, f.Unrelated, err = s.aheadBehind(b, strings.TrimSpace(common), a.Repo, f.CloneCommit, f.OriginCommit)
		}
		if err != nil {
			f.NotUsed = "it could not be compared with origin (" + oneLine(err) + ")"
			return
		}
		f.Rewritten = f.Verified && f.Ahead > 0 && f.Behind > 0 && s.wasRemoteTip(f.Path, f.Remote, a.Repo, f.Ref, f.CloneCommit)
		if f.Verified && f.Ahead > 0 && f.Behind > 0 && !f.Rewritten && !f.Unrelated {
			// NEVER ORIGIN'S TIP, but maybe a stale pre-rebase copy: the patch-equivalence witness.
			pe := s.patchEquivalence(b, strings.TrimSpace(common), a.Repo, f.CloneCommit, f.OriginCommit)
			if pe.LocalCovered {
				f.Rewritten, f.ByPatch = true, true
			}
			f.Unique, f.UniqueMore, f.PushSafe = pe.Unique, pe.UniqueMore, pe.RemoteCovered
		}
	}
	// Dirty is the PACK's: limited to its directory, as the staged file set is.
	statusArgs := []string{"status", "--porcelain=v1", "-z", "--untracked-files=normal"}
	if f.Scope != "" {
		statusArgs = append(statusArgs, "--", ":(literal)"+f.Scope)
	}
	status, err := read(statusArgs...)
	if err != nil {
		f.NotUsed = "its status could not be read (" + oneLine(err) + ")"
		return
	}
	f.Changed, f.Untracked = countStatus(status)
	// The file count is the staged file set's; a count that cannot be read leaves the line without one.
	if f.LocalDirty {
		if plan, perr := s.planWorkingTree(b, f.Path, a.Path, f.Subdir, nil); perr == nil {
			f.Files = len(plan.files)
		}
	} else {
		if plan, perr := s.planCommittedTree(b, f.Path, a.Path, f.Subdir, f.Ref, false, nil); perr == nil {
			f.Files = len(plan.files)
		}
	}
}

// countStatus counts a `status --porcelain=v1 -z` answer's tracked changes and untracked files. A rename or
// copy entry carries its source path as one more field, which is not an entry.
func countStatus(out string) (changed, untracked int) {
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		e := fields[i]
		if len(e) < 3 {
			continue
		}
		switch {
		case e[:2] == "??":
			untracked++
		case e[:2] == "!!":
		default:
			changed++
			if e[0] == 'R' || e[0] == 'C' || e[1] == 'R' || e[1] == 'C' {
				i++
			}
		}
	}
	return changed, untracked
}

// localCopyRecordPath is the pack's launch record, beside the check records. The name is a handle, so it is
// slugged like a mirror's.
func (s *Store) localCopyRecordPath(name string) string {
	return filepath.Join(s.Dir, "checks", "local-"+mirrorSlug(name)+".json")
}

// SaveLocalCopyRecord writes d as its pack's launch record (LPC-D14), atomically: a reader sees the whole
// previous decision or the whole new one. The launch check is its one writer.
func (s *Store) SaveLocalCopyRecord(d LocalCopyDecision) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	path := s.localCopyRecordPath(d.Name)
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".local-copy-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// LoadLocalCopyRecord reads the pack's launch record; nil with no error for a pack never decided.
func (s *Store) LoadLocalCopyRecord(name string) (*LocalCopyDecision, error) {
	data, err := os.ReadFile(s.localCopyRecordPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d LocalCopyDecision
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("the launch record of pack %s is unreadable (%w) — the next launch rewrites it", name, err)
	}
	return &d, nil
}

// StatusLine is the record's line as `yolo pack status` shows it: the last launch's decision, said to be the
// last launch's, since the clone may have moved since (§8).
func (d LocalCopyDecision) StatusLine(now time.Time) string {
	return d.Line + " — decided at the last launch, " + agoWords(now.Sub(time.Unix(d.At, 0))) +
		"; the next launch decides again"
}

// LocalCloneState is what a clone says on its own, with no network and no origin to compare against (§8):
// the conditions of §6.2 that the clone alone decides.
type LocalCloneState struct {
	// Absent is no directory at the path: the pack runs origin's copy, which is not a fault.
	Absent bool
	// NotUsed is why a clone that is there cannot answer, with the next step; "" for a usable one.
	NotUsed string
	// Remote is the clone's remote that names the pack's repository, when one does.
	Remote string
}

// InspectLocalClone reads the clone at local for the git pack a, as the launch would, up to and including
// the branch HEAD is on. It runs only read-only git against the clone, in LocalCopyDeadline, and writes
// nothing: no record, no mirror, no clone state. It is what `yolo check` and `yolo config check` report.
func (s *Store) InspectLocalClone(a Addr, local string) LocalCloneState {
	b, cancel := s.localCopyBudget()
	defer cancel()
	f := localFacts{Ref: strings.TrimPrefix(a.Ref, "refs/heads/"), Repo: a.Repo, Path: local, Home: s.getenv("HOME")}
	s.inspectClone(b, a, &f)
	return LocalCloneState{Absent: f.Absent, NotUsed: f.NotUsed, Remote: f.Remote}
}
