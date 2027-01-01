package packsrc

// refresh.go is the LAUNCH-TIME FETCH (maintainer ruling, 2026-09-25: "yes, I want
// this"). A host launch fetches and refreshes git packs itself, and THE REF DECIDES what
// moves:
//
//	never fetched (no mirror, or the ref does not resolve)  fetch and check out
//	a full 40-hex commit SHA that resolves                   never fetch — frozen
//	a tag that resolves (refs/tags/<ref>)                    never fetch — frozen
//	a branch that resolves (refs/heads/<ref>)                probed at every launch (one ls-remote);
//	                                                         fetched only when the remote moved
//	a ref git could not look up (a local rev-parse           never fetch for it; report
//	timed out or git failed)                                 the failure (FetchErr)
//
// An omitted pack ref is pinned differently: install/update resolves the advertised
// remote HEAD, records its branch and commit, and ordinary launches use that commit
// without re-reading HEAD. A source with no lockfile is refused rather than floated.
//
// Anything else that resolves (an abbreviated SHA, HEAD) never triggers a fetch, since it
// does not name itself as moving. (HEAD is symbolic, so it still follows its branch when
// the mirror is fetched for another pack; that move is disclosed like any other.)
// `yolo pack update` and `yolo pack install` (Force) fetch every pack regardless.
//
// Whether a ref resolves is asked of the mirror alone: a lookup never fetches, not even a
// commit the partial mirror lacks (gitCmd). So a pinned commit that is not there reads as
// never fetched and arrives through the fetch, and one on no branch or tag of the remote
// through a fetch of it by its id (fetchPinnedCommits).
//
// WHY A LAUNCH MAY FETCH AT ALL, when it used to be deliberately offline. The two reasons
// that kept it offline are gone: the y/N host-access approval at install was deleted by
// OQ-TP9 (docs/reference/trust-paths.md), and "a launch is offline" was never true (the nix
// build, bootstrap npm and the evergreen agent launchers all use the network). What stays
// is the reason content was frozen — a pack can run HOST code — and that is kept by the
// ref rule above and by the disclosure lines a launch prints (Outcome.Disclosure), which
// are never suppressible.
//
// A FAILED FETCH IS NOT FATAL when the ref already resolves: the cached commit is used
// and one warning names the pack and the error. With no usable local copy, resolution
// fails later exactly as it did before, by name, and its message carries the fetch error
// (fetchFailure) instead of advice to run a command that would fail the same way.
//
// A REF THE MIRROR COULD NOT BE ASKED ABOUT IS NOT A MISSING REF. When git gives no answer
// (revParse: a timeout, a corrupt mirror, a git that fails), what the ref names and whether
// it moves are unknown, so it asks for no fetch (one could move a tag it pins) and is
// reported through the same FetchErr, warned about with the cached commit or carried by
// resolution's error. Read as "no such ref", it once made a branch classify as neither tag
// nor branch, so a due refresh was skipped with nothing said.
//
// CONCURRENCY. Fetch and checkout run under an exclusive flock per mirror, and the
// lockfile's load-modify-save under an exclusive flock of its own, so two launches at
// once cannot corrupt a mirror, a tree or the lockfile. Every decision — including
// "has the remote moved" — is taken UNDER the mirror lock, so a launch that waited for
// another's fetch probes again, finds the branch reached, and does not fetch again.

import (
	"context"
	"errors"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// BranchRefreshInterval is the backoff the background retry delays wait after a failed refresh
// (backgroundadvance.go, preparationforks.go), the schedule CheckDue gives the background advance and
// the status lines, and the skill_imports resolver's refreshDue (until its slice). It no longer throttles a
// branch pack's or a patched fork's launch-time check: every launch probes the remote instead (fetchStep,
// probeMoved; docs/reference/local-pack-clones.md#LPC-D1, LPC-D6).
const BranchRefreshInterval = 3600 * time.Second

// LaunchFetchTimeout bounds each LAUNCH-TIME fetch, through the store's own Timeout: one
// budget per repository covers its clone, its fetch and the checkouts after them (a
// checkout of the partial mirror fetches blobs too), so a never-fetched pack cannot take
// three times this. Shorter than the store's 2-minute default because a launch is waiting
// on it; a timeout is a fetch failure like any other (cached copy used, or the pack
// reported unresolvable by name).
const LaunchFetchTimeout = 60 * time.Second

// LaunchStore is the pack store at dir that a LAUNCH fetches through: LaunchFetchTimeout per
// repository, and Detached, so ssh cannot stop a launch at a host-key or passphrase prompt and a
// timeout kills git's transport helper along with git (Store.Detached says why). The jail launch's
// pack refresh and fork pin take it, and so do `yolo host`'s and a fork build's fetch of a pinned
// commit.
func LaunchStore(dir string) *Store {
	return &Store{Dir: dir, Timeout: LaunchFetchTimeout, Detached: true}
}

// PackCheckDeadline is the ONE deadline of a launch's pack-check phase (docs/reference/local-pack-clones.md#LPC-D3):
// it covers every mirror's lock wait, probe and fetch together, because the mirrors are checked
// at the same time. A pack with no held copy is exempt (LaunchFetchTimeout), since nothing can stand in
// for it.
const PackCheckDeadline = 5 * time.Second

// PackCheck is the deadline a launch gives its pack-check phase. Ctx ends the phase (a test cancels it);
// Limit is the duration the warning names.
type PackCheck struct {
	Ctx   context.Context
	Limit time.Duration
}

// LockWaitTimeout is a launch's check that ended on its deadline while it waited for a mirror's lock: it
// asked the upstream nothing, and the network is not the cause.
type LockWaitTimeout struct{ Limit time.Duration }

func (e LockWaitTimeout) Error() string {
	return fmt.Sprintf("waiting for the mirror lock timed out after %s", e.Limit)
}

// NetworkNext is the next step after a launch's check that could not reach its upstream.
const NetworkNext = "Nothing to do until the network is back; `yolo pack update` checks on demand."

// LockWaitNext is the next step after a launch's check that timed out on a mirror's lock (LockWaitTimeout).
// A launch's own checks no longer wait on each other's probes, so the holder is another yolo process.
const LockWaitNext = "Another yolo process held the mirror's lock; `yolo pack update` checks on demand once it finishes."

// NewPackCheck starts the launch's phase: PackCheckDeadline from now. The caller calls cancel when the
// phase is over.
func NewPackCheck() (*PackCheck, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), PackCheckDeadline)
	return &PackCheck{Ctx: ctx, Limit: PackCheckDeadline}, cancel
}

// RefreshPack is one configured git pack to refresh: its config NAME (the lockfile key)
// and its address as written.
type RefreshPack struct {
	Name   string
	Source string
	// AllowDefaultRef opts this producer into the readable pack-source contract:
	// Refresh resolves the remote's advertised HEAD and pins its commit. Legacy
	// address callers leave it false and retain Parse's mandatory-ref semantics.
	AllowDefaultRef bool
	// PreserveDefaultPin is the install producer's hold: forced installs retain a
	// previously resolved remote-default lock. Ordinary Force callers keep the
	// existing explicit-update behavior; launch refreshes do not force.
	PreserveDefaultPin bool
	// Local is the pack's `local` key: the user's clone, absolute. Empty for none.
	Local string
	// LocalDirty opts into staging uncommitted working-tree changes from Local (default false:
	// committed branch tip `refs/heads/<ref>` only).
	LocalDirty bool
	// Subdir is the entry's `subdir`: the pack's directory below the address's, which a `local` clone's dirty
	// count and file set are limited to.
	Subdir string
}

// RefreshOptions tunes one Refresh call.
type RefreshOptions struct {
	// Force fetches every pack, whatever its ref and stamp — `yolo pack install` and
	// `yolo pack update`, the explicit acts. A launch leaves it false.
	Force bool
	// LockPath is the lockfile to record resolutions in. Empty records nothing.
	LockPath string
	// EditLock, when non-nil, runs inside the same locked load-modify-save as the
	// recording, after it — install uses it to record local packs and prune.
	EditLock func(*Lock)
	// Now is the clock for stamps. Nil means time.Now.
	Now func() time.Time
	// Waiting, when non-nil, is told when this call is about to block on a lock another
	// process holds, so a pause reads as serialisation rather than as a hang. It may be called from
	// several goroutines, one per mirror, but never at the same time.
	Waiting func(string)
	// Check, when non-nil, is a LAUNCH's pack-check phase: a mirror whose every pack has a held copy
	// is checked under Check's one deadline (its lock wait, probe and fetch), and a check that does
	// not finish runs the held copy with a warning (Outcome.Warning). A mirror with a pack that has
	// no held copy keeps the store's own budget. Nil is every explicit act, which has no deadline.
	Check *PackCheck
	// Tail, when non-nil, opens one stream per mirror in the launch's progress line (tail.go): the
	// mirror's probe, clone, fetch and checkout write what git says there while they run, under
	// the repository's short name. Nil shows nothing.
	Tail TailOpener
	// Perf is the optional timing collector for sub-spans inside Refresh and refreshMirror.
	// Nil-safe: every span method on a nil *perf.Log is a no-op.
	Perf *perf.Log
	// Throttle, when positive and Force is false, skips probing a branch whose stamp is younger
	// than Throttle so repeated launches do not hit the network on every start (YOLO-JAIL-50).
	Throttle time.Duration
}

// Outcome is what Refresh did for one pack.
type Outcome struct {
	Name string
	Ref  string
	// Commit is the full SHA the pack resolved to; empty when it did not resolve.
	Commit string
	// Prev is the commit this pack was at before: its lockfile entry's, else what the
	// mirror resolved the ref to before any fetch. Empty when there was none.
	Prev string
	// Locked is true when Prev came from the pack's lockfile entry, i.e. the lockfile
	// recorded a commit for this name before this call.
	Locked bool
	// Fetched is true when a fetch ran and succeeded for this pack's mirror.
	Fetched bool
	// First is true when this pack is DELIVERED for the first time: there was no usable
	// local copy before this call, or (with a lockfile) the lockfile had no entry for this
	// pack's repository and subdirectory. The second case is a monorepo's second subpath,
	// or a pack whose address moved: its content arrives without any fetch.
	First bool
	// FetchErr is a refresh that failed: a fetch, or the local read of the ref that decides
	// whether to fetch (classifyRef), which git could not answer. With Commit set, the
	// cached copy is in use.
	FetchErr error
	// Err is why the pack is unusable (bad address, unresolvable ref, failed checkout).
	Err error
	// Checked is true when this outcome is a launch's pack check (RefreshOptions.Check), whose failure
	// reads as the design's §4.3 warning rather than an explicit act's.
	Checked bool
	// Local is the launch's copy decision for a pack with a `local` clone; nil for any other.
	Local *LocalCopyDecision
}

// Disclosure is the line a launch prints for this outcome, or "" when nothing moved.
// Never suppressible (AGENTS.md, "A LAUNCH HAS NO QUIET MODE"): a pack can run host code,
// so content arriving or moving is always said.
func (o Outcome) Disclosure() string {
	if o.Commit == "" || o.Err != nil {
		return ""
	}
	if o.Local != nil && o.Local.Copy == CopyWorkingTree {
		return "" // the clone runs, not the commit: the local line is the disclosure, and the pin did not move
	}
	if o.First {
		return fmt.Sprintf("Fetched pack %s: %s → %s", o.Name, o.Ref, shortCommit(o.Commit))
	}
	if o.Prev != "" && o.Prev != o.Commit {
		return fmt.Sprintf("Updated pack %s: %s %s → %s", o.Name, o.Ref,
			shortCommit(o.Prev), shortCommit(o.Commit))
	}
	return ""
}

// Warning is the one line for a fetch that failed while a cached copy stayed usable, or
// "" otherwise. A pack with no usable copy is not warned about here: resolution fails
// for it later, by name, carrying the same error.
func (o Outcome) Warning() string {
	if o.FetchErr == nil || o.Commit == "" {
		return ""
	}
	if o.Local != nil && o.Local.Copy == CopyWorkingTree {
		return "" // the local line says the check failed and that the clone runs; "running the held" would not be true
	}
	if o.Checked {
		next := NetworkNext
		if errors.As(o.FetchErr, new(LockWaitTimeout)) {
			next = LockWaitNext
		}
		return fmt.Sprintf("pack %s: could not check origin %s (%s) — running the held %s. %s",
			o.Name, o.Ref, checkCause(o.FetchErr), shortCommit(o.Commit), next)
	}
	return fmt.Sprintf("pack %s: yolo could not update %s, so it is using the copy it already has (%s).\n"+
		"  Git said: %s\n"+
		"  Check your network and your access to the repository, then run `yolo pack install` to try again.",
		o.Name, o.Ref, shortCommit(o.Commit), gitWords(o.FetchErr))
}

var gitTimedOut = regexp.MustCompile(`git (\S+) (?:did not finish within|timed out after) ([0-9.a-zµ]+)`)

// checkCause is why a check gave no answer, in the warning's words: "ls-remote timed out after 5s"
// for a run the deadline killed, else the error's first line.
func checkCause(err error) string { return CheckCause(err.Error()) }

// CheckCause is checkCause for an error already recorded as text (CheckFound.FetchErr).
func CheckCause(msg string) string {
	if m := gitTimedOut.FindStringSubmatch(msg); m != nil {
		return m[1] + " timed out after " + m[2]
	}
	return oneLine(errors.New(msg))
}

// Refresh brings every git pack in packs up to the ref rule above, checks each resolved
// commit out, and records {name, source, commit, ref} in the lockfile. Local packs and
// unparseable addresses are the caller's to filter; one that slips through is reported
// in its Outcome and touches nothing.
//
// It NEVER PRUNES the lockfile and never touches an entry it did not process: pruning is
// install's (EditLock), and a launch describes only the packs it resolved.
//
// The returned error is about the LOCKFILE only; every per-pack failure is in its
// Outcome, so one bad pack cannot hide what happened to the others.
func (s *Store) Refresh(packs []RefreshPack, opts RefreshOptions) ([]Outcome, error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	needDefaultPin := false
	for _, pack := range packs {
		if pack.AllowDefaultRef && opts.Force && pack.PreserveDefaultPin {
			needDefaultPin = true
			break
		}
	}
	var previous *Lock
	if opts.LockPath != "" && (!opts.Force || needDefaultPin) {
		sp := opts.Perf.Span("refresh.load_lock")
		var err error
		previous, err = LoadLock(opts.LockPath)
		sp.End()
		if err != nil {
			return nil, err
		}
	}
	outcomes := make([]Outcome, len(packs))
	var items []refreshItem
	addrs := make([]Addr, len(packs))
	for i, p := range packs {
		outcomes[i].Name = p.Name
		parse := Parse
		if p.AllowDefaultRef {
			parse = ParsePackAddress
		}
		a, err := parse(p.Source)
		if err != nil {
			outcomes[i].Err = err
			continue
		}
		if a.Kind == KindGit && a.Ref == "" && !p.AllowDefaultRef {
			outcomes[i].Err = fmt.Errorf("pack %s needs a ?ref= in its address. Add a tag, commit or branch, such as ?ref=main", p.Name)
			continue
		}
		if a.Kind == KindGit && a.Ref == "" && opts.LockPath == "" {
			outcomes[i].Err = fmt.Errorf("pack %s omits ?ref= but this refresh has no lockfile to pin the remote default branch in. That is a yolo bug: report it at %s. Until it is fixed, write an explicit ?ref= on the pack's address", p.Name, IssuesURL)
			continue
		}
		if a.Kind == KindGit && a.Ref == "" && previous != nil && (!opts.Force || p.PreserveDefaultPin) {
			if locked, ok := previous.Get(p.Name); ok && locked.Source == p.Source &&
				locked.Ref != "" && locked.Commit != "" {
				// An omitted ref is a commit pin, not a floating branch. Normal launches
				// use the exact locked commit and never ask the remote whether HEAD moved.
				a.Ref = locked.Commit
				outcomes[i].Ref = locked.Ref
			}
		}
		addrs[i] = a
		if outcomes[i].Ref == "" {
			outcomes[i].Ref = a.Ref
		}
		if a.IsLocal() {
			outcomes[i].Err = fmt.Errorf("pack %s is local (%s): there is nothing to fetch", p.Name, a.Path)
			continue
		}
		item := refreshItem{idx: i, addr: a}
		if a.Kind == KindGit && p.Local != "" {
			item.name, item.local, item.localDirty, item.subdir = p.Name, p.Local, p.LocalDirty, p.Subdir
		}
		items = append(items, item)
	}
	s.refreshGrouped(items, outcomes, opts.Force, opts.Throttle, now(), opts.Waiting, opts.Check, opts.Tail, opts.Perf)
	for i := range outcomes {
		if outcomes[i].Local != nil {
			s.recordLocalCopy(&outcomes[i])
		}
	}
	if opts.Check != nil {
		for i := range outcomes {
			outcomes[i].Checked = true
		}
	}
	if opts.LockPath == "" {
		return outcomes, nil
	}
	if previous != nil && opts.EditLock == nil && lockUnchanged(previous, outcomes, packs, addrs) {
		applyLockReadOnly(previous, outcomes, addrs)
		return outcomes, nil
	}
	lwSp := opts.Perf.Span("refresh.lockfile_write")
	err := WithLock(s.Dir, opts.LockPath, opts.Waiting, func(l *Lock) (bool, error) {
		changed := false
		for i := range outcomes {
			o := &outcomes[i]
			prev, had := l.Get(o.Name)
			// The lock describes THIS pack's content only when it names the same repository
			// and subdirectory; the ref may differ, and a ref edit is exactly the move the
			// Updated line reports.
			same := had && prev.Commit != "" && sameContent(prev.Source, addrs[i])
			if same {
				o.Prev, o.Locked = prev.Commit, true
			}
			if o.Commit == "" || o.Err != nil {
				continue
			}
			if o.Local != nil && o.Local.Copy == CopyWorkingTree {
				// THE LOCKFILE PINS ONLY ORIGIN'S COPY (LPC-D14): the clone's bytes are no commit, so the pin
				// stays where it was and the launch record says what ran.
				continue
			}
			if !s.TreeComplete(addrs[i], o.Commit) {
				// A lockfile pin names a commit whose checkout is on disk; a commit whose tree is not
				// complete keeps the pin it had.
				o.Err = fmt.Errorf("the checkout of %s is not complete; the lockfile keeps its previous commit", shortCommit(o.Commit))
				continue
			}
			if !same {
				o.First = true
			}
			entry := LockEntry{Name: o.Name, Source: packs[i].Source, Commit: o.Commit, Ref: o.Ref}
			if !had || prev != entry {
				l.Set(entry)
				changed = true
			}
		}
		if opts.EditLock != nil {
			opts.EditLock(l)
			changed = true
		}
		return changed, nil
	})
	lwSp.End()
	return outcomes, err
}

func lockUnchanged(l *Lock, outcomes []Outcome, packs []RefreshPack, addrs []Addr) bool {
	for i := range outcomes {
		o := &outcomes[i]
		if o.Commit == "" || o.Err != nil {
			continue
		}
		if o.Local != nil && o.Local.Copy == CopyWorkingTree {
			continue
		}
		prev, had := l.Get(o.Name)
		entry := LockEntry{Name: o.Name, Source: packs[i].Source, Commit: o.Commit, Ref: o.Ref}
		if !had || prev != entry {
			return false
		}
	}
	return true
}

func applyLockReadOnly(l *Lock, outcomes []Outcome, addrs []Addr) {
	for i := range outcomes {
		o := &outcomes[i]
		prev, had := l.Get(o.Name)
		same := had && prev.Commit != "" && sameContent(prev.Source, addrs[i])
		if same {
			o.Prev, o.Locked = prev.Commit, true
		}
		if o.Commit == "" || o.Err != nil {
			continue
		}
		if o.Local != nil && o.Local.Copy == CopyWorkingTree {
			continue
		}
		if !same {
			o.First = true
		}
	}
}

// sameContent reports whether a lockfile source names the same repository and subdirectory
// as a, whatever its ref.
func sameContent(lockedSource string, a Addr) bool {
	la, err := ParsePackAddress(lockedSource)
	return err == nil && !la.IsLocal() && la.Repo == a.Repo && la.Path == a.Path
}

// refreshItem is one pack of a mirror group: its index in the caller's list and its
// parsed address.
type refreshItem struct {
	idx  int
	addr Addr
	// name and local are the pack's handle and its `local` clone (RefreshPack.Local): set only for a git pack
	// that names one, which the launch check then decides a copy for (localcopy.go).
	name, local string
	localDirty  bool
	// subdir is RefreshPack.Subdir.
	subdir string
}

// refreshGrouped runs refreshMirror for items GROUPED BY MIRROR, in first-appearance order:
// every pack on one repository is decided under one hold of that mirror's lock, so N packs
// from a monorepo cost at most one fetch, and a fetch one pack needs cannot move another
// pack's frozen ref behind its back (refreshMirror). Each item's idx indexes outcomes. A
// fork's pin (forkpin.go) runs the same rule through it.
//
// THE MIRRORS RUN AT THE SAME TIME (LPC-D3), one goroutine each with no cap. Each writes only its own
// items' outcomes, and waiting is serialized so a progress line is never torn. A nil check is no
// deadline: the store's own budget per mirror, as an explicit act has.
func (s *Store) refreshGrouped(items []refreshItem, outcomes []Outcome, force bool, throttle time.Duration, now time.Time,
	waiting func(string), check *PackCheck, tail TailOpener, perfLog *perf.Log) {
	var order []string
	groups := map[string][]refreshItem{}
	for _, it := range items {
		if _, seen := groups[it.addr.Repo]; !seen {
			order = append(order, it.addr.Repo)
		}
		groups[it.addr.Repo] = append(groups[it.addr.Repo], it)
	}
	if waiting != nil {
		var mu sync.Mutex
		inner := waiting
		waiting = func(msg string) {
			mu.Lock()
			defer mu.Unlock()
			inner(msg)
		}
	}
	var wg sync.WaitGroup
	for _, repo := range order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.refreshMirror(repo, groups[repo], outcomes, force, throttle, now, waiting, check, tail, perfLog)
		}()
	}
	wg.Wait()
}

// heldCopy reports whether every item's ref already resolves in repo's mirror: a copy that can run when
// a check does not finish. Read with no network and no lock; a ref git cannot be asked about is not held.
func (s *Store) heldCopy(repo string, items []refreshItem) bool {
	mirror := s.mirrorPath(repo)
	if !mirrorExists(mirror) {
		return false
	}
	for _, it := range items {
		if it.addr.Ref == "" {
			return false
		}
		if _, _, local, err := s.classifyRef(mirror, it.addr.Ref); err != nil || local == "" {
			return false
		}
	}
	return true
}

// runHeld answers a mirror whose check never got its lock with its held copies, for each item whose
// tree is already complete (so no git runs under no lock), and err for any other.
func (s *Store) runHeld(repo string, items []refreshItem, outcomes []Outcome, err error) {
	mirror := s.mirrorPath(repo)
	for _, it := range items {
		o := &outcomes[it.idx]
		_, _, local, cerr := s.classifyRef(mirror, it.addr.Ref)
		if cerr != nil || local == "" {
			o.Err = err
			continue
		}
		if _, serr := os.Stat(filepath.Join(s.treeDir(it.addr, local), treeCompleteMarker)); serr != nil {
			o.Err = err
			continue
		}
		o.Prev, o.Commit, o.FetchErr = local, local, err
		s.recordDecided(it.addr, local)
		if it.local != "" {
			o.Local = s.localCopyFor(it, local, err, time.Now())
		}
	}
}

// remoteListing is what one ls-remote said about a repository's branches, kept so the launch's probe of
// them (probeBranches) reads it instead of asking the remote again.
type remoteListing struct {
	asked map[string]bool // the full branch names the request covered, listed or not
	out   string          // git's output
	err   error           // why the request gave no answer
}

// covers reports whether the request asked about every one of names.
func (l *remoteListing) covers(names map[string]string) bool {
	if l == nil {
		return false
	}
	for name := range names {
		if !l.asked[name] {
			return false
		}
	}
	return true
}

// remoteDefaultBranch asks repo's remote which branch its HEAD names and, in the same ls-remote, where
// that branch and the branches also names (full ref names) are. The listing is returned whatever the
// error: a remote that names no default branch has still said where the others are.
func (s *Store) remoteDefaultBranch(b budget, repo string, also ...string) (string, *remoteListing, error) {
	listing := &remoteListing{asked: map[string]bool{}}
	for _, name := range also {
		listing.asked[name] = true
	}
	out, err := s.runOutsideRepo(b, append([]string{"ls-remote", "--symref", "--", repo, "HEAD"}, also...)...)
	if err != nil {
		listing.err = err
		return "", listing, fmt.Errorf("yolo could not read the default branch of %s (%w). Add ?ref=<branch> (or a tag or commit) to the pack's address", repo, err)
	}
	listing.out = out
	var target, head string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "ref:" && fields[2] == "HEAD" {
			target = fields[1]
		}
		if len(fields) == 2 && fields[1] == "HEAD" && isFullSHA(fields[0]) {
			head = fields[0]
		}
	}
	if head == "" || !strings.HasPrefix(target, "refs/heads/") {
		return "", listing, fmt.Errorf("%s does not name a default branch. Add ?ref=<branch> (or a tag or commit) to the pack's address", repo)
	}
	if _, err := refFromQuery("remote default branch", "ref="+url.QueryEscape(target), false); err != nil {
		return "", listing, fmt.Errorf("remote %s advertised an invalid default branch %q: %w", repo, strings.TrimPrefix(target, "refs/heads/"), err)
	}
	// HEAD's commit is the commit of the branch it names.
	listing.asked[target] = true
	listing.out += "\n" + head + "\t" + target + "\n"
	return target, listing, nil
}

// branchesToProbe is the full names of the branches items name that the launch may have to ask the
// remote about, read without starting git. A name that turns out to be no held branch costs nothing:
// the remote is asked about it in a request that runs anyway.
func branchesToProbe(mirror string, items []refreshItem) []string {
	var names []string
	for _, it := range items {
		ref := it.addr.Ref
		if ref == "" || maybePinnedRef(mirror, ref) {
			continue
		}
		name := "refs/heads/" + strings.TrimPrefix(ref, "refs/heads/")
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// refreshMirror is Refresh for every pack on one repository, under that mirror's lock.
//
// THE DECISION IS TAKEN UNDER THE LOCK, from what the mirror and the remote say NOW: a
// launch that waited for another's fetch sees the mirror that fetch brought up and does not
// fetch again for a branch it already reached.
//
// A FROZEN REF STAYS FROZEN WHEN ITS MIRROR IS FETCHED FOR ANOTHER PACK. The fetch
// force-updates (and prunes) tags, which is what lets `yolo pack install`/`update` move to
// a re-pointed tag, so a launch-time fetch a branch pack needed would otherwise move a tag
// pack sharing its repository — and the next launch, finding the tag resolved, would
// never fetch and stage the new content. So a non-forced fetch puts EVERY tag it moved or
// pruned back where it was (restoreTags), not only the tags of the packs in this call: a
// tag pack of another workspace, or one this config dropped for a while, shares the
// mirror too. A tag the fetch ADDED stays, since nothing was pinned to it. A full SHA
// needs nothing: a commit id cannot be re-pointed.
//
// THE WHOLE MIRROR SHARES ONE BUDGET (the store's Timeout): its clone, its fetch and every
// checkout after them.
//
// ITS FETCH IS fetchStep, shared with a patched fork's check (patchcheck.go), which takes the
// same ref rule and fetch and NO CHECKOUT: everything below the fetch step is resolution and
// the materialize, which a check must not run (each would leave a tree no reaper reads).
func (s *Store) refreshMirror(repo string, items []refreshItem, outcomes []Outcome, force bool, throttle time.Duration,
	now time.Time, waiting func(string), check *PackCheck, tail TailOpener, perfLog *perf.Log) {
	if t := tail.Open(RepoLabel(repo)); t != nil {
		defer t.Close()
		s = s.WithTail(t)
		s.Say("checking " + repo)
	}
	mirror := s.mirrorPath(repo)
	// When !force and every item on the mirror is a held pinned tag or full commit SHA
	// whose local commit already has a complete materialized tree and no local clone,
	// resolve directly without acquiring the mirror lock or re-running classifyRef.
	// Otherwise, reuse the same classifyRef pass to decide whether the launch can answer
	// from what it holds under the phase's deadline.
	held := false
	if !force && mirrorExists(mirror) {
		allHeld := true
		allPinned := len(items) > 0
		for _, it := range items {
			if it.addr.Ref == "" || it.local != "" || !maybePinnedRef(mirror, it.addr.Ref) {
				allPinned = false
				break
			}
		}
		if allPinned || check != nil {
			locals := make([]string, len(items))
			for i, it := range items {
				if it.addr.Ref == "" {
					allHeld = false
					allPinned = false
					break
				}
				kind, _, local, err := s.classifyRef(mirror, it.addr.Ref)
				if err != nil || local == "" {
					allHeld = false
					allPinned = false
					break
				}
				locals[i] = local
				if it.local != "" || (kind != refTag && kind != refCommit) {
					allPinned = false
					if check == nil {
						break
					}
					continue
				}
				if _, serr := os.Stat(filepath.Join(s.treeDir(it.addr, local), treeCompleteMarker)); serr != nil {
					allPinned = false
					if check == nil {
						break
					}
				}
			}
			if allPinned {
				for i, it := range items {
					o := &outcomes[it.idx]
					o.Prev = locals[i]
					o.Commit = locals[i]
					s.recordDecided(it.addr, locals[i])
				}
				return
			}
			held = check != nil && allHeld
		}
	}
	lockStore := s
	if held {
		c := *s
		c.Ctx = check.Ctx
		lockStore = &c
	}
	lockSp := perfLog.Span("refresh.mirror_lock")
	unlock, err := lockStore.lockMirror(repo, waiting)
	lockSp.End()
	if err != nil && held {
		if check.Ctx.Err() != nil {
			err = LockWaitTimeout{Limit: check.Limit}
		}
		s.runHeld(repo, items, outcomes, err)
		return
	}
	if err != nil {
		for _, it := range items {
			outcomes[it.idx].Err = err
		}
		return
	}
	defer unlock()
	b, cancel := s.newBudget()
	defer cancel()

	// Resolve each unpinned source from the remote's advertised symbolic HEAD while
	// holding the mirror lock. No conventional branch name is assumed. Once written,
	// the lock's commit prevents later launches from re-reading HEAD until Force/update.
	// The remote is asked once for the repository, however many of its packs omit their ref, and the
	// same request asks about the branches its other packs name, so the probe below asks nothing more.
	resolved := items
	var listing *remoteListing
	if slices.ContainsFunc(items, func(it refreshItem) bool { return it.addr.Ref == "" }) {
		var also []string
		if !force && mirrorExists(mirror) { // otherwise a fetch runs and nothing is probed
			also = branchesToProbe(mirror, items)
		}
		var defaultRef string
		var defaultErr error
		defaultRef, listing, defaultErr = s.remoteDefaultBranch(b, repo, also...)
		resolved = make([]refreshItem, 0, len(items))
		for _, item := range items {
			if item.addr.Ref == "" {
				if defaultErr != nil {
					outcomes[item.idx].Err = defaultErr
					continue
				}
				item.addr.Ref = defaultRef
				outcomes[item.idx].Ref = strings.TrimPrefix(defaultRef, "refs/heads/")
			}
			resolved = append(resolved, item)
		}
	}
	items = resolved
	if len(items) == 0 {
		return
	}

	addrs := make([]Addr, len(items))
	for i, it := range items {
		addrs[i] = it.addr
	}
	// The deadline bounds the probe and the fetch only: what follows a fetch that finished, and the
	// checkout of the copy that runs, are under the store's own budget b.
	fb := b
	if held {
		fb = budget{ctx: check.Ctx, d: check.Limit}
	}
	fetchSp := perfLog.Span("refresh.fetch_step")
	step := s.fetchStep(fb, repo, addrs, fetchMode{always: force, throttle: throttle, listing: listing}, now)
	fetchSp.End()
	before := step.before
	for i, it := range items {
		o := &outcomes[it.idx]
		o.Prev = before[i].local
		// Unknown is not "no local copy": the lockfile, when there is one, says whether the
		// pack was delivered before.
		o.First = before[i].local == "" && before[i].err == nil
	}
	fetched, needFetch, fetchErr := step.fetched, step.needFetch, step.fetchErr

	matSp := perfLog.Span("refresh.materialize")
	commits := make([]string, len(items)) // what each pack resolved to; "" for one that did not
	for i, it := range items {
		o := &outcomes[it.idx]
		o.Fetched = fetched
		switch {
		case fetched:
			// The fetch another pack of the mirror needed refreshed this one too, and the
			// resolution below reads its ref afresh.
		case needFetch:
			// A failed fetch is the refresh failure of every pack on the mirror, one git could
			// not be asked about included.
			o.FetchErr = fetchErr
		case before[i].err != nil:
			o.FetchErr = before[i].err
		case step.probeErr != nil:
			o.FetchErr = step.probeErr
		}
		commit := before[i].local
		switch {
		case fetched:
			// The fetch is the truth now, for every ref including one it removed.
			c, rerr := s.resolveCommit(mirror, it.addr)
			if rerr != nil {
				if _, _, held, cerr := s.classifyRef(mirror, it.addr.Ref); it.local != "" && cerr == nil && held == "" {
					// The fetch showed origin no longer has the branch: the clone's work is all there is.
					o.Local = s.localCopyFor(it, "", nil, now)
				}
				o.Err = rerr
				continue
			}
			commit = c
		case commit == "":
			// Nothing local and nothing fetched: unresolvable, and the error names the fetch
			// failure (recorded above) so resolution later says the same thing.
			if !mirrorExists(mirror) {
				o.Err = s.neverFetched(it.addr)
				continue
			}
			// The mirror exists now although it did not resolve the ref before: a clone
			// that succeeded ahead of a fetch that failed, or a ref git could not be asked
			// about. What the mirror holds is the cached copy, used with the failure warned
			// about like any other; a mirror git still cannot read is resolveCommit's error.
			c, rerr := s.resolveCommit(mirror, it.addr)
			if rerr != nil {
				o.Err = rerr
				continue
			}
			commit = c
		}
		if it.local != "" {
			// THE COPY DECISION (localcopy.go, LPC-D8..LPC-D11), taken after the probe and fetch from what the
			// mirror holds now. It stages nothing; the record it leaves is what the working-tree staging reads.
			origin := commit
			if step.absent[before[i].name] && o.FetchErr == nil {
				origin = "" // the probe reached origin and it no longer lists the branch: the mirror's copy is stale
			}
			o.Local = s.localCopyFor(it, origin, o.FetchErr, now)
		}
		commits[i] = commit
	}
	s.materializeTogether(b, repo, addrs, commits)
	for i, it := range items {
		if commits[i] == "" {
			continue
		}
		o := &outcomes[it.idx]
		if _, err := s.materialize(b, it.addr, commits[i]); err != nil {
			o.Err = err
			continue
		}
		o.Commit = commits[i]
		s.recordDecided(it.addr, commits[i])
	}
	matSp.End()
}

// refPre is what the mirror said about one ref BEFORE any fetch.
type refPre struct {
	kind  refKind
	name  string // the full ref name for a tag or branch
	local string // the commit the ref resolved to before any fetch
	err   error  // git could not be asked what the ref names: kind and local are unknown
}

// fetchMode is how fetchStep decides and runs its fetch.
type fetchMode struct {
	// always fetches whatever the refs and the stamps say: `yolo pack install`/`update` for a
	// pack, and an explicit act's check of a patched fork.
	always bool
	// keepTags puts back every tag the fetch moved or pruned even when always is set. A pack's
	// forced fetch leaves them moved, which is how install moves to a re-pointed tag; a patched
	// fork's check never follows a re-pointed tag (PF-D4), forced or not.
	keepTags bool
	// replaceTags lets an omitted-ref release source treat the remote tag namespace as moving
	// rather than preserving old tag targets for exact ?ref=tag pins.
	replaceTags bool
	// probeTags makes the launch's probe ask for refs/tags/* too, so a tag the mirror does not hold yet
	// counts as the remote having moved. A patched fork's check follows release tags, which a branch tip
	// alone does not show (a re-pointed tag is not a move: PF-D4). A pack's own fetch leaves it off.
	probeTags bool
	// sourced defers the pair stamp until required explicit blob completion, and
	// propagates this address's required pin-fetch failure without changing the
	// ordinary best-effort pin/stamp contract. Only the sourced adapter sets it.
	sourced bool
	// remoteTracking fetches the repository's remote-tracking refs too (refs/remotes/*), which a patch
	// branch's ?ref= may name (resolvePatchBranchRef). A pack's own fetch leaves them out.
	remoteTracking bool
	// throttle, when positive and !always, skips probing a branch whose stamp is younger than throttle.
	throttle time.Duration
	// listing is what the remote already said under this hold of the mirror's lock, which answers the
	// probe when it covers every branch the probe would ask about. nil asks the remote.
	listing *remoteListing
}

// fetchStepResult is what fetchStep found and did.
type fetchStepResult struct {
	before    []refPre
	needFetch bool
	fetched   bool
	fetchErr  error
	// probeErr is why the launch's probe of the remote gave no answer (probeMoved). No fetch ran on its
	// account: the held copy answers, and the caller reports it as the refresh failure.
	probeErr error
	// absent is the full names of the held branches the probe's remote did not list (probeBranches).
	absent map[string]bool
	// probed reports that the launch's probe of the remote ran (whether or not it answered): a check that
	// reached the remote may be coalesced on the host (HLC-D1).
	probed bool
}

// fetchStep is THE PER-MIRROR STEP'S FETCH (the design's term, forked-programs-as-packs.md
// FP-D18), split from refreshMirror above its resolution and checkout so a patched fork's check
// can take it with no checkout (docs/reference/patched-forks.md §4.3). The caller holds the
// mirror's lock and owns the budget.
//
// Each address's ref is classified with no network (classifyRef), and a fetch runs when one has
// no local copy, a branch's probe finds the remote moved, or mode.always — never on
// account of a ref git could not be asked about. A good fetch stamps every address and puts
// moved tags back (refreshMirror says why), and fetches the full commits the addresses pin that
// no branch or tag brought; a failed one is recorded for resolution's message.
func (s *Store) fetchStep(b budget, repo string, addrs []Addr, mode fetchMode, now time.Time) fetchStepResult {
	mirror := s.mirrorPath(repo)
	r := fetchStepResult{before: make([]refPre, len(addrs)), needFetch: mode.always}
	existed := mirrorExists(mirror)
	var branches []int // addresses whose held branch the probe asks the remote about
	for i, a := range addrs {
		if existed {
			p := &r.before[i]
			p.kind, p.name, p.local, p.err = s.classifyRef(mirror, a.Ref)
		}
		switch {
		case r.before[i].err != nil:
			// NO FETCH ON ITS ACCOUNT: whether the ref moves is exactly what could not be read,
			// and a fetch for a ref that may be a pinned tag is what the ref rule forbids. The
			// failure is reported by the caller; the next launch asks again (no stamp was written).
		case r.before[i].local == "" && (a.Ref != "" || !existed):
			r.needFetch = true
		case r.before[i].kind == refBranch:
			branches = append(branches, i)
		}
	}
	if !r.needFetch && len(branches) > 0 && !mode.always && !mode.sourced && mode.throttle > 0 {
		var due []int
		for _, i := range branches {
			if !s.stampFresh(addrs[i], now, mode.throttle) {
				due = append(due, i)
			}
		}
		branches = due
	}
	probeReleaseTags := mode.probeTags && len(addrs) > 0 && addrs[0].Ref == ""
	if !r.needFetch && (len(branches) > 0 || probeReleaseTags) {
		// Probe the remote with one ls-remote; only a moved branch or newly seen release tag fetches.
		moved, absent, err := s.probeBranches(b, repo, r.before, branches, mode.probeTags, mode.replaceTags, mode.listing)
		r.probeErr, r.absent = err, absent
		r.probed = true
		r.needFetch = moved
		if err == nil && !moved && !mode.sourced && mode.throttle > 0 {
			for _, i := range branches {
				if !absent[r.before[i].name] {
					s.writeStamp(addrs[i], now)
				}
			}
		}
	}
	if !r.needFetch {
		return r
	}
	restore := (!mode.always || mode.keepTags) && !mode.replaceTags
	var tags map[string]string
	var tagsErr error
	if existed && restore {
		tags, tagsErr = s.tagSnapshot(mirror)
	}
	// A fetch whose moved tags go back runs with gc off (fetchMirror says why), forced or not.
	r.fetchErr = s.fetchMirror(b, addrs[0], !restore, mode.remoteTracking)
	if r.fetchErr != nil {
		s.recordFetchFailure(repo, r.fetchErr)
		return r
	}
	r.fetched = true
	s.markFetched(repo)
	// Every ref on the mirror is current after a good fetch, so each address's ref is stamped
	// from the same one.
	if !mode.sourced {
		for _, a := range addrs {
			s.writeStamp(a, now)
		}
	}
	switch {
	case !restore:
	case tagsErr == nil && tags != nil:
		s.restoreTags(mirror, tags)
	default:
		// No snapshot: at least the tags these addresses are pinned to go back.
		for i := range addrs {
			if r.before[i].kind == refTag {
				s.restoreRef(mirror, r.before[i].name, r.before[i].local)
			}
		}
	}
	// A commit an address pins that is on no branch or tag, which that fetch did not bring.
	s.fetchPinnedCommits(b, mirror, addrs)
	// Then the compaction the fetch's own maintenance no longer does, still under the lock.
	s.autoGC(mirror)
	if mode.sourced {
		for _, a := range addrs {
			if err, failed := pinnedFetchFailures.Load(s.decidedKey(a)); failed {
				r.fetchErr = fmt.Errorf("required sourced pin %s could not be fetched: %w", a.Ref, err.(error))
				break
			}
		}
	}
	return r
}

// probeMoved asks repo's remote where the branches named by before[idx] are, with one ls-remote of
// exactly those refs, and reports whether any is at a commit other than the one the mirror holds. A
// branch the remote no longer lists is not moved: the mirror's copy stays the held one. An error is a
// probe that got no answer (unreachable, timed out), which is never a reason to fetch.
//
// With tags, refs/tags/* is asked too and a tag NAME the mirror lacks counts as moved; a tag the mirror
// holds at another object does not (a patched fork never follows a re-pointed tag).
func (s *Store) probeMoved(b budget, repo string, before []refPre, idx []int, tags bool) (bool, error) {
	moved, _, err := s.probeBranches(b, repo, before, idx, tags, false, nil)
	return moved, err
}

// probeBranches is probeMoved that also says which watched branches the remote did not list at all (by full
// ref name): not a move, but what a `local` pack's decision reads as "origin deleted the branch" (localcopy.go).
// replaceTags compares the complete remote tag namespace; omitted-ref release sources use it so additions,
// deletions, and re-pointed tags invalidate the local view. Other checks preserve exact held tag pins.
// A listing that covers the watched branches is read instead of asking the remote; it never answers for tags.
func (s *Store) probeBranches(b budget, repo string, before []refPre, idx []int, tags, replaceTags bool, listing *remoteListing) (bool, map[string]bool, error) {
	args := []string{"ls-remote", "--", repo}
	held := map[string]string{}
	for _, i := range idx {
		args = append(args, before[i].name)
		held[before[i].name] = before[i].local
	}
	var heldTags map[string]string
	if tags {
		args = append(args, "refs/tags/*")
		// An unreadable mirror's tags answer nothing, so every remote tag reads as new: a fetch, the safe side.
		heldTags, _ = s.tagSnapshot(s.mirrorPath(repo))
	}
	var out string
	var err error
	if !tags && listing.covers(held) {
		out, err = listing.out, listing.err
	} else {
		out, err = s.runOutsideRepo(b, args...)
	}
	if err != nil {
		return false, nil, fmt.Errorf("could not check %s: %w", repo, err)
	}
	moved := false
	seenTags := map[string]bool{}
	absent := map[string]bool{}
	for name := range held {
		absent[name] = true
	}
	for _, line := range strings.Split(out, "\n") {
		sha, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		if want, watched := held[name]; watched {
			delete(absent, name)
			if sha != want {
				moved = true
			}
		}
		if tags && strings.HasPrefix(name, "refs/tags/") && !strings.HasSuffix(name, "^{}") {
			seenTags[name] = true
			held, isHeld := heldTags[name]
			if !isHeld || (replaceTags && held != sha) {
				moved = true
			}
		}
	}
	if replaceTags {
		for name := range heldTags {
			if !seenTags[name] {
				moved = true
			}
		}
	}
	return moved, absent, nil
}

// tagSnapshot is every tag in the mirror and the object it names (a tag object for an
// annotated tag, so a restore keeps it annotated).
func (s *Store) tagSnapshot(mirror string) (map[string]string, error) {
	out, err := s.run(mirror, "for-each-ref", "--format=%(objectname) %(refname)", "refs/tags")
	if err != nil {
		return nil, err
	}
	tags := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if obj, ref, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			tags[ref] = obj
		}
	}
	return tags, nil
}

// restoreTags puts every tag of a snapshot that a fetch moved or pruned back at the object it
// named, in one update-ref. Best-effort: a tag that cannot be restored resolves to whatever
// the fetch left, and a pack's commit change is then disclosed like any other.
func (s *Store) restoreTags(mirror string, before map[string]string) {
	after, err := s.tagSnapshot(mirror)
	if err != nil {
		return
	}
	var in strings.Builder
	for ref, obj := range before {
		if after[ref] != obj {
			fmt.Fprintf(&in, "update %s %s\n", ref, obj)
		}
	}
	if in.Len() == 0 {
		return
	}
	b, cancel := s.newBudget()
	defer cancel()
	cmd := s.gitCmd(b.ctx, mirror, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(in.String())
	_ = cmd.Run()
}

// restoreRef points a ref back at the commit it named before a fetch moved or pruned it.
// Best-effort: a ref that cannot be restored resolves to whatever the fetch left, and the
// commit change is then disclosed like any other.
func (s *Store) restoreRef(mirror, ref, commit string) {
	if ref == "" || commit == "" {
		return
	}
	if cur, err := s.revParse(mirror, ref); err == nil && cur == commit {
		return
	}
	_, _ = s.run(mirror, "update-ref", ref, commit)
}

// refKind is what a ref names in a mirror, which is what decides whether it moves.
type refKind int

const (
	refUnresolved refKind = iota
	refCommit             // a full SHA
	refTag                // refs/tags/<ref>
	refBranch             // refs/heads/<ref>
	refOther              // resolves some other way (abbreviated SHA, HEAD): never fetched for
)

// classifyRef says what ref names in the mirror, the full ref name for a tag or branch,
// and the commit it resolves to, with no network (revParse fetches nothing, a commit the
// partial mirror lacks included). A TAG IS CHECKED BEFORE A BRANCH
// because that is git's own precedence for a bare name, and so the commit resolveCommit
// picks for the ref as written.
//
// refUnresolved with a nil error is git's answer that the mirror holds no such commit. An
// error is a lookup git did not answer (revParse), naming it; the lookups after it are not
// asked, since a later candidate cannot answer for an earlier one (a branch lookup that
// succeeds says nothing about a tag lookup that timed out).
//
// EVERY LOOKUP IN ONE GIT START (revParseBatch), where one start per candidate made a bare
// branch name two and an unresolved name three; a batch that does not answer is asked again
// one lookup at a time, so a failure reads as it always did.
// maybePinnedRef reports without starting git whether ref could resolve to a
// full commit SHA or a tag in mirror. Skipping classifyRef before lockMirror
// when this is false keeps branch refreshes to one git cat-file start.
func maybePinnedRef(mirror, ref string) bool {
	if isFullSHA(ref) {
		return true
	}
	if strings.HasPrefix(ref, "refs/heads/") {
		return false
	}
	tagRef := ref
	if !strings.HasPrefix(tagRef, "refs/tags/") {
		tagRef = "refs/tags/" + ref
	}
	if _, err := os.Stat(filepath.Join(mirror, filepath.FromSlash(tagRef))); err == nil {
		return true
	}
	data, err := os.ReadFile(filepath.Join(mirror, "packed-refs"))
	if err != nil {
		return false
	}
	suffix := " " + tagRef
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasSuffix(line, suffix) && len(line) > len(suffix) && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "^") {
			return true
		}
	}
	return false
}

func (s *Store) classifyRef(mirror, ref string) (refKind, string, string, error) {
	kind, name, sha, _, err := s.classifyRefAnd(mirror, ref)
	return kind, name, sha, err
}

// classifyRefAnd is classifyRef that resolves each of also too, as revParse would, in the same
// git start: a caller holding the mirror's lock that asks for another commit right after the ref
// (findCandidates, the series' base) reads both from one state of the mirror in one run. An error
// is an answer for none of them.
func (s *Store) classifyRefAnd(mirror, ref string, also ...string) (refKind, string, string, []string, error) {
	type lookup struct {
		kind refKind
		rev  string
		name string // what the kind records as the full ref name
	}
	var lookups []lookup
	switch {
	case isFullSHA(ref):
		lookups = []lookup{{refCommit, ref, ""}}
	case strings.HasPrefix(ref, "refs/tags/"):
		lookups = []lookup{{refTag, ref, ref}}
	case strings.HasPrefix(ref, "refs/heads/"):
		lookups = []lookup{{refBranch, ref, ref}}
	default:
		lookups = []lookup{
			{refTag, "refs/tags/" + ref, "refs/tags/" + ref},
			{refBranch, "refs/heads/" + ref, "refs/heads/" + ref},
			{refOther, ref, ""},
		}
	}
	revs := make([]string, 0, len(lookups)+len(also))
	for _, l := range lookups {
		revs = append(revs, l.rev)
	}
	shas, err := s.revParseBatch(mirror, append(revs, also...))
	switch {
	case err == nil:
		extra := shas[len(lookups):]
		for i, l := range lookups {
			if shas[i] != "" {
				return l.kind, l.name, shas[i], extra, nil
			}
		}
		return refUnresolved, "", "", extra, nil
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		// Out of time: asking again one by one would only wait it out again, so the error names
		// every lookup the run was asking, one of which git did not answer in time.
		return refUnresolved, "", "", nil, fmt.Errorf("reading %s in yolo's local copy of the repository: %w",
			strings.Join(revs[:len(lookups)], " or "), err)
	}
	// THE BATCH DID NOT ANSWER (a rev it cannot take, or a failure of git's): the lookups one at a
	// time, as they always ran, so whatever failed is named, and fails, as it always did. also is
	// left unanswered (nil), for the caller to ask with its own words.
	for _, l := range lookups {
		sha, err := s.revParse(mirror, l.rev)
		if err != nil {
			return refUnresolved, "", "", nil, fmt.Errorf("reading %s in yolo's local copy of the repository: %w", l.rev, err)
		}
		if sha != "" {
			return l.kind, l.name, sha, nil, nil
		}
	}
	return refUnresolved, "", "", nil, nil
}

// isFullSHA reports whether ref is a full 40-hex commit id.
func isFullSHA(ref string) bool {
	if len(ref) != 40 {
		return false
	}
	for _, r := range ref {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// stampPath is where the last successful fetch of a mirror for one ref is recorded.
// The ref goes through mirrorSlug too: a branch name can contain '/', and a hashed slug
// cannot collide or escape the directory.
func (s *Store) stampPath(a Addr) string {
	return filepath.Join(s.Dir, "stamps", mirrorSlug(a.Repo), mirrorSlug(a.Ref))
}

// writeStamp records a successful fetch. Best-effort: a stamp that cannot be written
// costs one extra fetch next launch, never a failed launch.
func (s *Store) writeStamp(a Addr, at time.Time) {
	p := s.stampPath(a)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(at.Unix(), 10)+"\n"), 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func (s *Store) stampFresh(a Addr, now time.Time, throttle time.Duration) bool {
	if throttle <= 0 {
		return false
	}
	data, err := os.ReadFile(s.stampPath(a))
	if err != nil {
		return false
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || ts <= 0 {
		return false
	}
	age := now.Sub(time.Unix(ts, 0))
	return age >= 0 && age < throttle
}

// fetchFailures is this PROCESS's record of the last failed fetch per store+repo, so the
// resolution that runs after a launch's Refresh can name the error. In memory on purpose:
// it describes this launch's attempt, and a file would outlive the network condition it
// describes. (The other half — a fetch that SUCCEEDED — is the ref's stamp, on disk,
// because a later process such as `yolo check` needs it too: fetchedRef.)
var fetchFailures sync.Map

func (s *Store) failureKey(repo string) string { return s.Dir + "\x00" + repo }

func (s *Store) recordFetchFailure(repo string, err error) {
	fetchFailures.Store(s.failureKey(repo), err)
}

// markFetched records a successful fetch of repo, which clears any failure recorded for it.
func (s *Store) markFetched(repo string) { fetchFailures.Delete(s.failureKey(repo)) }

// decidedCommits is this PROCESS's record of the commit its Refresh (or Sync) resolved each
// store+repo+ref to, which resolution then uses instead of re-reading the shared mirror
// (Resolve says why). In memory for the same reason as fetchFailures: it is a fact about
// this launch, and the lockfile is the durable record.
var decidedCommits sync.Map

func (s *Store) decidedKey(a Addr) string { return s.Dir + "\x00" + a.Repo + "\x00" + a.Ref }

func (s *Store) recordDecided(a Addr, commit string) { decidedCommits.Store(s.decidedKey(a), commit) }

func (s *Store) decidedCommit(a Addr) string {
	if v, ok := decidedCommits.Load(s.decidedKey(a)); ok {
		return v.(string)
	}
	return ""
}

func (s *Store) fetchFailure(repo string) error {
	if v, ok := fetchFailures.Load(s.failureKey(repo)); ok {
		return v.(error)
	}
	return nil
}

// pinnedFetchFailures is this PROCESS's record of a failed fetch of a pinned commit by its id
// (fetchPinnedCommits), per store+repo+ref, so resolution can name it. In memory for the
// reason fetchFailures is.
var pinnedFetchFailures sync.Map

func (s *Store) pinnedFetchFailure(a Addr) error {
	if v, ok := pinnedFetchFailures.Load(s.decidedKey(a)); ok {
		return v.(error)
	}
	return nil
}

// lockMirror takes the exclusive flock for one repository's mirror and returns its
// release. Fetch and checkout both run under it.
//
// Once the exclusive mirror flock is held, no other yolo process is running git inside
// this bare mirror, so any git *.lock file left behind (e.g. HEAD.lock after a SIGKILL or
// ENOSPC) is provably stale and removed before git runs.
func (s *Store) lockMirror(repo string, waiting func(string)) (func(), error) {
	unlock, err := s.flock(filepath.Join(s.Dir, "locks", mirrorSlug(repo)+".lock"), "yolo's local copy of "+repo, waiting)
	if err != nil {
		return nil, err
	}
	cleanStaleMirrorLocks(s.mirrorPath(repo))
	return unlock, nil
}

// cleanStaleMirrorLocks removes leftover git lock files from a bare mirror directory while
// the caller holds the mirror's exclusive flock. Only regular files (never symlinks) matching
// known top-level bare-mirror locks or refs/**/*.lock are removed; missing dirs are ignored.
func cleanStaleMirrorLocks(mirrorDir string) {
	if mirrorDir == "" {
		return
	}
	for _, name := range []string{"HEAD.lock", "config.lock", "packed-refs.lock", "FETCH_HEAD.lock", "shallow.lock"} {
		removeRegularFile(filepath.Join(mirrorDir, name))
	}
	refsDir := filepath.Join(mirrorDir, "refs")
	_ = filepath.WalkDir(refsDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".lock") && d.Type().IsRegular() {
			removeRegularFile(p)
		}
		return nil
	})
}

func removeRegularFile(path string) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	_ = os.Remove(path)
}

// TryLockMirrorBySlug attempts a non-blocking exclusive flock on the mirror lock
// for repoSlug under packsDir. Returns ErrLockHeld if another holder owns it.
func TryLockMirrorBySlug(packsDir, repoSlug string) (func(), error) {
	return flockTryMode(filepath.Join(packsDir, "locks", repoSlug+".lock"), "mirror "+repoSlug, syscall.LOCK_EX)
}

// rlockMirror takes a shared flock for one repository's mirror and returns its
// release. Concurrent read-only mirror inspections in the same or separate
// processes share it without blocking each other.
func (s *Store) rlockMirror(repo string, waiting func(string)) (func(), error) {
	return s.flockMode(filepath.Join(s.Dir, "locks", mirrorSlug(repo)+".lock"), "yolo's local copy of "+repo, syscall.LOCK_SH, waiting)
}

// flock is flockPath, or under NoWait its try (flockTry).
func (s *Store) flock(path, what string, waiting func(string)) (func(), error) {
	return s.flockMode(path, what, syscall.LOCK_EX, waiting)
}

func (s *Store) flockMode(path, what string, how int, waiting func(string)) (func(), error) {
	if s.NoWait {
		return flockTryMode(path, what, how)
	}
	ctx := s.parentCtx()
	if ctx != nil && ctx.Done() != nil {
		return flockPathContextMode(ctx, path, what, how, waiting)
	}
	return flockPathMode(path, what, how, waiting)
}

func flockPathContext(ctx context.Context, path, what string, waiting func(string)) (func(), error) {
	return flockPathContextMode(ctx, path, what, syscall.LOCK_EX, waiting)
}

func flockPathContextMode(ctx context.Context, path, what string, how int, waiting func(string)) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	fd := int(f.Fd())
	if err := syscall.Flock(fd, how|syscall.LOCK_NB); err == nil {
		return heldHere(path, func() {
			_ = syscall.Flock(fd, syscall.LOCK_UN)
			_ = f.Close()
		}), nil
	} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		f.Close()
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	notice := newWaitNotice(path, what, waiting)
	notice.start()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-ticker.C:
			notice.tick()
			if err := syscall.Flock(fd, how|syscall.LOCK_NB); err == nil {
				if ctx.Err() != nil {
					_ = syscall.Flock(fd, syscall.LOCK_UN)
					f.Close()
					return nil, ctx.Err()
				}
				return heldHere(path, func() {
					_ = syscall.Flock(fd, syscall.LOCK_UN)
					_ = f.Close()
				}), nil
			} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
				f.Close()
				return nil, fmt.Errorf("locking %s: %w", path, err)
			}
		}
	}
}

// locksHeldHere counts, per lock path, the flocks THIS PROCESS holds through flockPath, flockPathContext and
// flockTry. A flock excludes a second open file even in the same process, so a wait may be on a sibling
// here rather than on another yolo process, and the waiting line says which (waitLine).
var locksHeldHere = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// heldHere records path as held by this process until the returned release, which runs release first.
func heldHere(path string, release func()) func() {
	locksHeldHere.Lock()
	locksHeldHere.n[path]++
	locksHeldHere.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			release()
			locksHeldHere.Lock()
			if locksHeldHere.n[path]--; locksHeldHere.n[path] <= 0 {
				delete(locksHeldHere.n, path)
			}
			locksHeldHere.Unlock()
		})
	}
}

// sameProcessWaitNoticeAfter is how long a wait on a sibling in THIS process runs before it is
// announced on a default view. Such waits are internal serialization, normally brief, and say nothing
// the user can act on; --verbose (YOLO_VERBOSE) announces them at once. A wait on another yolo
// process is always announced at once.
var sameProcessWaitNoticeAfter = 2 * time.Second

// waitNotice decides when a lock wait's line is passed to the caller's waiting func.
type waitNotice struct {
	line    string
	waiting func(string)
	quiet   bool // same-process holder, default view: announce only once slow
	began   time.Time
	said    bool
}

func newWaitNotice(path, what string, waiting func(string)) *waitNotice {
	locksHeldHere.Lock()
	here := locksHeldHere.n[path] > 0
	locksHeldHere.Unlock()
	n := &waitNotice{line: waitLine(path, what), waiting: waiting, began: time.Now()}
	n.quiet = here && os.Getenv(paths.VerboseEnv) == "" && sameProcessWaitNoticeAfter > 0
	return n
}

// start announces the wait now unless it is a quiet one.
func (n *waitNotice) start() {
	if !n.quiet {
		n.say()
	}
}

// tick announces a quiet wait once it has outlasted the threshold.
func (n *waitNotice) tick() {
	if n.quiet && time.Since(n.began) >= sameProcessWaitNoticeAfter {
		n.say()
	}
}

func (n *waitNotice) say() {
	if n.said || n.waiting == nil {
		return
	}
	n.said = true
	n.waiting(n.line)
}

// waitLine is the line a wait for path's lock (what) says: who holds it, as far as this process can tell.
func waitLine(path, what string) string {
	locksHeldHere.Lock()
	here := locksHeldHere.n[path] > 0
	locksHeldHere.Unlock()
	if here {
		return fmt.Sprintf("waiting for other work in this same yolo process to release %s", what)
	}
	return fmt.Sprintf("waiting for another yolo process to release %s", what)
}

// WithLock is the lockfile's load-modify-save under an exclusive flock kept in the pack
// store (storeDir/locks), so two processes recording at once cannot lose each other's
// entries. fn reports whether it changed anything; nothing is written when it did not,
// so a launch that moved nothing leaves the file (and its mtime) alone.
func WithLock(storeDir, lockPath string, waiting func(string), fn func(*Lock) (bool, error)) error {
	unlock, err := flockPath(filepath.Join(storeDir, "locks", "lockfile-"+mirrorSlug(lockPath)+".lock"),
		"the pack lockfile "+lockPath, waiting)
	if err != nil {
		return err
	}
	defer unlock()
	l, err := LoadLock(lockPath)
	if err != nil {
		return err
	}
	changed, err := fn(l)
	if err != nil || !changed {
		return err
	}
	return l.Save(lockPath)
}

// flockTryMode opens path and tries its flock once with how (LOCK_EX or LOCK_SH). Any held
// conflicting lock, including a sibling's in this process, fails at once with ErrLockHeld;
// no process mutex may turn this into a wait.
func flockTryMode(path, what string, how int) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	fd := int(f.Fd())
	if err := syscall.Flock(fd, how|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("%s is %w", what, ErrLockHeld)
		}
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	return heldHere(path, func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = f.Close()
	}), nil
}

// flockPath opens path and takes an exclusive flock on it, NON-BLOCKING FIRST so a
// caller can be told it is about to wait (what), then blocking.
func flockPath(path, what string, waiting func(string)) (func(), error) {
	return flockPathMode(path, what, syscall.LOCK_EX, waiting)
}

func flockPathMode(path, what string, how int, waiting func(string)) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	fd := int(f.Fd())
	if err := syscall.Flock(fd, how|syscall.LOCK_NB); err != nil {
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			f.Close()
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		notice := newWaitNotice(path, what, waiting)
		if notice.quiet {
			// A same-process wait is polled so its line can wait for the slow threshold.
			for {
				time.Sleep(20 * time.Millisecond)
				notice.tick()
				err := syscall.Flock(fd, how|syscall.LOCK_NB)
				if err == nil {
					break
				}
				if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
					f.Close()
					return nil, fmt.Errorf("locking %s: %w", path, err)
				}
			}
		} else {
			notice.start()
			if err := flockRetry(fd, how); err != nil {
				f.Close()
				return nil, fmt.Errorf("locking %s: %w", path, err)
			}
		}
	}
	return heldHere(path, func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = f.Close()
	}), nil
}

// flockRetry is a blocking flock that retries an interrupted wait.
func flockRetry(fd, how int) error {
	for {
		err := syscall.Flock(fd, how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// oneLine folds a multi-line error (git's own output follows its exit status) onto one
// line, for a warning or a resolution error that is printed as a single line. git's
// "Cloning into …" progress line is dropped: it names a store path and diagnoses nothing.
func oneLine(err error) string {
	var kept []string
	for _, line := range strings.Split(err.Error(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Cloning into ") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(strings.Fields(strings.Join(kept, " ")), " ")
}

// shortCommit abbreviates a commit for a disclosure line.
func shortCommit(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
