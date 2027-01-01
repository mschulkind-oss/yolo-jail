// Package packstage stages a pack's file tree for delivery into a jail (C2).
//
// It is the executor half of the `packs` feature: config resolves WHAT to stage
// (internal/config.PackEntry), this walks a pack directory and copies the selected
// files into a staging dir the CLI then mounts read-only.
//
// It lives in its own package, with no dependency on internal/config or
// internal/jailcontent, for two reasons: the tree walk is the part most worth unit
// testing in isolation (globs, symlinks, the exec-bit refusal), and keeping it
// dependency-free means it can be reused by `yolo pack lint` host-side without
// dragging the config loader in.
//
// TWO RULES, each chosen because the alternative fails quietly:
//
//  1. NO ESCAPE. A symlink pointing outside the pack root is refused rather than
//     dereferenced. A pack is fetched from someone else's repo, so `ln -s
//     ~/.ssh/id_ed25519 skills/innocuous.md` must not exfiltrate a key into a
//     mounted tree. (Skills staging DOES dereference symlinks, deliberately, because
//     its source is the user's OWN home — different source, different rule. So does a
//     LOCAL pack's staging, for the same reason: Spec.FollowSymlinks.)
//  2. CLEAR CONTENTS, NEVER THE DIR. A running jail's bind mount captured the
//     staging dir's inode; recreating it silently detaches the mount. Same invariant
//     PrepareSkills documents.
//
// # THE EXEC BIT IS CARRIED THROUGH, NOT GATED (2026-08-30)
//
// There was a third rule: a file carrying any execute bit was refused unless the user's
// `packs` entry set `allow_exec`. It is gone, key and all. It read as a trust boundary
// and was not one — `bash file.sh` never needed the bit — so it stopped nothing an
// adversary would do while failing on the honest case it kept meeting: a skill shipping
// the tool it tells the agent to run. The two channels that DO run pack code, `program
// via installer` and a `loophole`'s host daemon, were always governed by disclosure and
// approval instead, and that is now the only model here.
//
// What replaced it is narrower and aimed at the real hazard: a destination on the jail's
// PATH is refused at the MANIFEST (packdecl.appendJailPathProblems), so a pack reaches
// PATH by declaring `program` and nothing else. What a pack ships stays visible rather
// than becoming invisible — packload.FootprintOf counts the executables in the tree and
// `yolo pack footprint` prints them.
package packstage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Spec is what the executor needs to stage one pack: where the tree is, where it
// goes, and the filters.
type Spec struct {
	// Root is the pack directory on the host (already fetched).
	Root string
	// Dest is the staging directory to populate. Its CONTENTS are cleared; the dir
	// itself is preserved (rule 3).
	Dest string
	// Only and Exclude are slash-separated globs matched against each file's
	// pack-relative path, applied in that order. Empty Only means "everything".
	Only    []string
	Exclude []string
	// FollowSymlinks follows every symlink wherever it points — a linked directory is walked
	// as if it were one — instead of refusing one that leaves Root (rule 1). It exists for ONE
	// kind of pack: a LOCAL one, a directory the user named in their own user config, which the
	// one pack resolver stages this way at every notch (config.followsSymlinks,
	// docs/plans/notch-convergence.md OQ-NC9, ruled A), so a dotfile manager's symlinked tree is
	// delivered as content. A fetched or embedded pack never gets it, so rule 1 still holds for
	// the case it was written for. A dangling link and a link loop are refused either way.
	FollowSymlinks bool
	// RepoRoot is the repository the repo-relative sources resolve against. It is required when
	// RepoSources is non-empty; a pack reached without one (a bare file:// path names no repository)
	// fails closed rather than searching upward for one.
	RepoRoot string
	// RepoSources are the clean repository-relative paths a pack reads (packdecl.PlanRepoSources).
	// Each stages at <Dest>/.yolo-repo-sources/<path>, confined to RepoRoot's symlink rule.
	RepoSources []string
	// AllowPreStagedRepoSources lets Root already hold a .yolo-repo-sources directory: a local-clone
	// snapshot whose caller placed the repo-relative files there itself. Only that caller sets it; a
	// pack that carries the directory on its own is refused, so it cannot spoof a repository source.
	AllowPreStagedRepoSources bool
	// Identify records the identity of every file and directory the walk reads, so the Result's
	// FilePlan can refuse a source that was edited since. An immutable source needs none.
	Identify bool
}

// repoSourcesDir is the reserved directory of a staged tree holding the repo-relative sources. It
// mirrors packdecl.StagedRepoSourcesDir; this package takes no internal imports.
const repoSourcesDir = ".yolo-repo-sources"

// manifestNames are the pack manifests a pack root may carry (packdecl.ManifestNames, mirrored here
// for the same no-internal-imports reason as repoSourcesDir). A manifest is what names repo-relative
// sources, so its survival through the filters decides whether any are staged (RSM-D2).
var manifestNames = []string{"pack.toml", "pack.jsonc", "pack.json"}

// errStagingAborted is what a walk returns once a copy worker has failed. The worker's error is the
// one reported, so this is only the walk's way of stopping.
var errStagingAborted = errors.New("staging aborted after an earlier error")

// Result reports what a Stage call did, for `yolo pack ls`/`lint` and for the
// no-silent-caps rule: a pack whose filters excluded everything is a likely
// authoring mistake, and the caller can only say so if it knows the counts.
type Result struct {
	// Staged is the pack-relative path of every file copied, sorted.
	Staged []string
	// Excluded is the pack-relative path of every file a filter rejected, sorted.
	// Reported rather than dropped so `only`/`exclude` typos are diagnosable.
	Excluded []string
	// Skipped is the pack-relative path of every dependency tree the walk did not enter (a
	// `node_modules` directory at any depth), sorted. Reported so a skip is never silent:
	// `yolo pack lint` names each one.
	Skipped []string
	// plan is how to copy Staged again without walking the source (FilePlan).
	plan *FilePlan
}

// Plan is the recorded file list of the walk that made r, nil for a Result no walk here made.
func (r *Result) Plan() *FilePlan {
	if r == nil {
		return nil
	}
	return r.plan
}

// SkippedNote is the one line naming the dependency trees the walk did not enter, or "" when it
// skipped none: a skip is disclosed, never silent.
func (r *Result) SkippedNote() string {
	if r == nil || len(r.Skipped) == 0 {
		return ""
	}
	return "skipped dependency tree(s), which are never pack content: " + strings.Join(r.Skipped, ", ")
}

// Stage copies the selected files from spec.Root into spec.Dest.
//
// Returns an error on a refused file (an escaping symlink) rather than skipping it:
// that is a trust problem the user must see, and under the A12 fatal-generator policy
// the caller turns it into a halt.
//
// The exec bit is CARRIED, not refused — copyFile preserves 0o111. It was in the
// refusal list above until a pack needed to ship a program. The embedded path carries it
// too, through packs/executables.txt (packload.EmbeddedExecutablesFile), so both routes
// deliver one tree identically (docs/reference/pack-system.md#the-exec-bit).
func Stage(spec Spec) (*Result, error) { return walk(spec, true) }

// Check applies Stage's rules to spec.Root — the no-escape refusal and the only/exclude
// filters — and copies NOTHING: spec.Dest is ignored, and the Result names what Stage would
// have staged and excluded.
//
// It exists for the reader that needs Stage's VERDICT without its copy: a caller loading only
// a pack's declaration from an unfiltered tree (config.ResolvePack's declaration mode, which
// the host footer calls on every status-line redraw). Such a caller reads the tree in place,
// and without this it read a pack every launch refuses, because the launch's refusal of an
// escaping symlink lives only in the copy. One walk serves both, so the two cannot disagree
// about which file is refused.
func Check(spec Spec) (*Result, error) { return walk(spec, false) }

// walk is Stage and Check's one body; write says whether files land in spec.Dest.
func walk(spec Spec, write bool) (*Result, error) {
	rootAbs, err := filepath.Abs(spec.Root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(rootAbs)
	if err != nil {
		return nil, fmt.Errorf("pack root %s: %w", spec.Root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("pack root %s is not a directory", spec.Root)
	}
	if write {
		if err := os.MkdirAll(spec.Dest, 0o755); err != nil {
			return nil, err
		}
		if err := clearContents(spec.Dest); err != nil {
			return nil, err
		}
	}

	rootResolved, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootResolved = rootAbs
	}

	res := &Result{plan: &FilePlan{identified: spec.Identify, taken: time.Now()}}
	w := walker{
		spec:         spec,
		write:        write,
		rootAbs:      rootAbs,
		rootResolved: rootResolved,
		res:          res,
		following:    map[string]bool{},
		createdDirs:  map[string]bool{},
	}
	// The repository's os.Root (repoSources) must outlive the copy workers, which read through it
	// until the pool has finished; this defer runs after that.
	defer func() {
		if w.root != nil {
			w.root.Close()
		}
	}()
	if write {
		w.pool = newCopyPool()
	}

	walkErr := w.dir(rootAbs, "")
	if walkErr == nil && manifestSurvives(rootAbs, res) {
		walkErr = w.repoSources()
	}
	if write {
		// A worker's error is the cause of any abort the walk saw, so it is reported first.
		if err := w.pool.finish(); err != nil {
			return nil, err
		}
	}
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Strings(res.Staged)
	sort.Strings(res.Excluded)
	sort.Strings(res.Skipped)
	res.plan.result = Result{Staged: res.Staged, Excluded: res.Excluded, Skipped: res.Skipped}
	return res, nil
}

// copyPool is the workers that copy a staging's files while its caller lists them.
type copyPool struct {
	jobs      chan copyJob
	abortCh   chan struct{}
	wg        sync.WaitGroup
	abortOnce sync.Once
	firstErr  error
}

func newCopyPool() *copyPool {
	p := &copyPool{jobs: make(chan copyJob, 256), abortCh: make(chan struct{})}
	for range min(max(runtime.GOMAXPROCS(0), 4), 16) {
		p.wg.Add(1)
		go p.work()
	}
	return p
}

func (p *copyPool) work() {
	defer p.wg.Done()
	buf := make([]byte, 32*1024)
	for job := range p.jobs {
		if p.aborted() {
			return
		}
		var err error
		if job.root != nil {
			err = copyFromRoot(job.root, job.src, job.dst, job.mode, buf)
		} else {
			err = copyFileWithBuf(job.src, job.dst, job.mode, buf)
		}
		if err != nil {
			p.abortOnce.Do(func() {
				p.firstErr = fmt.Errorf("staging %s: %w", job.rel, err)
				close(p.abortCh)
			})
			return
		}
	}
}

func (p *copyPool) aborted() bool {
	select {
	case <-p.abortCh:
		return true
	default:
		return false
	}
}

// add queues job, and reports false once a worker has failed.
func (p *copyPool) add(job copyJob) bool {
	select {
	case p.jobs <- job:
		return true
	case <-p.abortCh:
		return false
	}
}

// finish waits for every queued copy and returns the first worker's error. Call it once.
func (p *copyPool) finish() error {
	close(p.jobs)
	p.wg.Wait()
	return p.firstErr
}

type copyJob struct {
	// src is the file to copy: a path, or, when root is set, a path relative to root (a repository
	// source read through its os.Root, which confines the read to the repository).
	src  string
	root *os.Root
	dst  string
	rel  string
	mode os.FileMode
}

// walker is one walk's state: the spec, where it copies to, and — when spec.FollowSymlinks —
// the real directories a followed link is currently inside, which is what stops a link loop.
type walker struct {
	spec         Spec
	write        bool
	rootAbs      string
	rootResolved string
	// destRoot is the staged directory a walk copies under: "" for the pack, repoSourcesDir for
	// the repo-relative sources.
	destRoot    string
	res         *Result
	following   map[string]bool
	createdDirs map[string]bool
	pool        *copyPool
	// root is the repository's os.Root for a FollowSymlinks == false repo-relative walk (repoSources).
	root *os.Root
}

func (w *walker) aborted() bool {
	return w.pool != nil && w.pool.aborted()
}

func (w *walker) ensureDir(dir string) error {
	if w.createdDirs[dir] {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	w.createdDirs[dir] = true
	return nil
}

// dir walks the directory at path, whose pack-relative name is prefix ("" for the root).
func (w *walker) dir(path, prefix string) error {
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if w.aborted() {
			return filepath.SkipAll
		}
		sub, err := filepath.Rel(path, p)
		if err != nil {
			return err
		}
		if sub == "." {
			return w.sawDir(p, d.Info)
		}
		rel := filepath.ToSlash(sub)
		if prefix != "" {
			rel = prefix + "/" + rel
		}

		isDir := d.IsDir()
		isSymlink := d.Type()&fs.ModeSymlink != 0

		if w.destRoot == "" && rel == repoSourcesDir && !w.spec.AllowPreStagedRepoSources {
			return fmt.Errorf("%s is reserved for repository sources staged at launch — remove the %s entry from the pack",
				repoSourcesDir, repoSourcesDir)
		}
		// Skip the pack's own VCS metadata: it is never content, and copying it
		// would put a whole second .git tree inside the jail. A .git SYMLINK is skipped
		// unfollowed, like the directory: it is never content either, and an escaping one must
		// not refuse the pack (RSM-D4).
		if (isDir || isSymlink) && (rel == ".git" || strings.HasSuffix(rel, "/.git")) {
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}
		// Skip yolo-jail's own workspace state directory: a local pack repo that is also
		// developed inside a jail carries .yolo/setups/... (often with jail-internal symlinks
		// that dangle on the host). It is never pack content.
		if d.Name() == ".yolo" && (isDir || isSymlink) {
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}
		// A dependency tree is never pack content: a package manager's virtual store carries
		// pruned and escaping links a checkout never meant to ship, and one such link aborted
		// the whole walk (requests #29). It is skipped WITHOUT being read, so a link inside it is
		// never followed, and named in Result.Skipped. A link NAMED node_modules is skipped
		// unfollowed too (pnpm workspaces link one in).
		if d.Name() == "node_modules" && (isDir || isSymlink) {
			w.res.Skipped = append(w.res.Skipped, rel)
			if isDir {
				return filepath.SkipDir
			}
			return nil
		}
		if isDir {
			// Directories are created lazily, per staged file.
			return w.sawDir(p, d.Info)
		}
		// A pipe, socket, or device is never pack content, and reading one can block the whole
		// walk (a FIFO's open waits for a writer). It is refused before anything reads it.
		if !isSymlink && !d.Type().IsRegular() {
			return specialFileError(rel)
		}

		if isSymlink {
			resolved, err := w.link(p, rel)
			if err != nil || resolved == nil {
				return err
			}
			return w.file(p, rel, resolved)
		}
		if !matches(w.filterPath(rel), w.spec.Only, w.spec.Exclude) {
			w.res.Excluded = append(w.res.Excluded, rel)
			return nil
		}
		var info os.FileInfo
		if w.write || w.spec.Identify {
			if info, err = d.Info(); err != nil {
				return err
			}
		}
		return w.stageFile(p, rel, info)
	})
}

// link decides what a symlink at path stages as: the FileInfo of the file it names, or nil when
// it names a directory (walked here when followed, skipped otherwise), or an error refusing it.
func (w *walker) link(path, rel string) (os.FileInfo, error) {
	if w.spec.FollowSymlinks {
		// Followed wherever it points, and a linked directory is walked as if it were one: the
		// tree a dotfile manager deploys (rcm, stow, chezmoi), which is what reading the pack in
		// place gave the host notch before it staged (Spec.FollowSymlinks says who asks).
		resolved, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("pack file %s is a symlink that resolves to nothing: %w", rel, err)
		}
		if !resolved.IsDir() {
			if !resolved.Mode().IsRegular() {
				return nil, specialFileError(rel)
			}
			return resolved, nil
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("pack file %s: %w", rel, err)
		}
		if w.following[real] {
			return nil, fmt.Errorf("pack file %s is a symlink loop (it leads back into %s)", rel, real)
		}
		if err := w.sawDir(path, func() (os.FileInfo, error) { return resolved, nil }); err != nil {
			return nil, err
		}
		w.following[real] = true
		defer delete(w.following, real)
		return nil, w.dir(real, rel)
	}
	// Rule 1: a symlink is inspected, never followed blindly.
	ok, terr := targetInsideResolvedRoot(w.rootResolved, path)
	if terr != nil {
		return nil, fmt.Errorf("pack file %s: %w", rel, terr)
	}
	if !ok {
		return nil, fmt.Errorf("pack file %s is a symlink pointing outside the pack "+
			"(refusing: a pack comes from someone else's repo, so an escaping "+
			"symlink could stage a host secret into the jail)", rel)
	}
	// An in-pack symlink is resolved so the staged tree is plain files —
	// the jail must not depend on the pack's internal link layout.
	resolved, rerr := os.Stat(path)
	if rerr != nil {
		return nil, fmt.Errorf("pack file %s: %w", rel, rerr)
	}
	if resolved.IsDir() {
		return nil, nil
	}
	if !resolved.Mode().IsRegular() {
		return nil, specialFileError(rel)
	}
	return resolved, nil
}

// specialFileError refuses a pipe, socket, or device at rel. Such an entry is not content, and it is
// refused in both Stage and Check, so a pack that carries one fails the same way at every notch.
func specialFileError(rel string) error {
	return fmt.Errorf("%s is a special file (a pipe, socket, or device), not a regular file: refusing, "+
		"since it is never pack content", rel)
}

// manifestSurvives reports whether the filters kept a manifest in the pack root (RSM-D2). A root with no
// manifest keeps its repo-relative sources; a root whose manifest the only/exclude filters dropped stages
// none, because the manifest is what names them.
func manifestSurvives(rootAbs string, res *Result) bool {
	present := false
	for _, name := range manifestNames {
		fi, err := os.Stat(filepath.Join(rootAbs, name))
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		present = true
		if slices.Contains(res.Staged, name) {
			return true
		}
	}
	return !present
}

// filterPath is the path the only/exclude globs match for a file at rel. A file under a pre-staged
// .yolo-repo-sources/ subtree matches by its repository-relative path, the path the launch that staged
// it matched (RSM-D3): a nested launch's filters then select the same files the first launch did, and
// a pack-relative glob never has to name the reserved directory.
func (w *walker) filterPath(rel string) string {
	if w.spec.AllowPreStagedRepoSources && strings.HasPrefix(rel, repoSourcesDir+"/") {
		return strings.TrimPrefix(rel, repoSourcesDir+"/")
	}
	return rel
}

// file stages one regular file (a followed link's target included) at rel, or records it
// excluded.
func (w *walker) file(path, rel string, info os.FileInfo) error {
	if !matches(w.filterPath(rel), w.spec.Only, w.spec.Exclude) {
		w.res.Excluded = append(w.res.Excluded, rel)
		return nil
	}
	return w.stageFile(path, rel, info)
}

// stageFile's info may be nil in a walk that neither writes nor identifies.
func (w *walker) stageFile(path, rel string, info os.FileInfo) error {
	stagedRel := rel
	if w.destRoot != "" {
		stagedRel = w.destRoot + "/" + rel
	}
	// The exec bit rides through — copyFileWithBuf below preserves it — and that IS the
	// feature: a skill that tells an agent to run references/check.sh must be able to
	// ship references/check.sh runnable. See the package doc for the gate this replaced
	// and why it was the wrong instrument.
	if w.write {
		dst := filepath.Join(w.spec.Dest, filepath.FromSlash(stagedRel))
		if err := w.ensureDir(filepath.Dir(dst)); err != nil {
			return fmt.Errorf("staging %s: %w", rel, err)
		}
		if !w.pool.add(copyJob{src: path, dst: dst, rel: rel, mode: info.Mode()}) {
			return filepath.SkipAll
		}
	}
	w.res.Staged = append(w.res.Staged, stagedRel)
	w.sawFile(plannedFile{rel: stagedRel, src: path, info: info})
	return nil
}

// repoSources stages each repo-relative source (RSM-D3/RSM-D4). A source is read from RepoRoot at its
// path and staged under repoSourcesDir. Its only/exclude filters see the repository-relative path.
//
// FollowSymlinks == false reads the repository through an os.Root (os.OpenRoot), so every lookup and
// read is confined to the repository by the kernel's descriptor-relative resolution: an escaping link
// is refused, a directory symlink is refused rather than traversed, and an in-repository file link is
// copied as a plain file. FollowSymlinks == true is the configured local pack rule (OQ-NC9 / NC-D60):
// links are dereferenced wherever they point, and a dangling link, a loop, or a special file still fails.
func (w *walker) repoSources() error {
	if len(w.spec.RepoSources) == 0 {
		return nil
	}
	// Refused before any filesystem access and under either FollowSymlinks setting: the name-based
	// skips in dir only see entries BELOW a declared path, so naming a reserved directory directly
	// would otherwise stage it (RSM-D4).
	for _, p := range w.spec.RepoSources {
		if seg := reservedRepoSourceSegment(p); seg != "" {
			return fmt.Errorf("repo-relative source %s names the reserved %s segment, which is never staged "+
				"(RSM-D4): remove it from the pack's from = \"//...\" declaration", p, seg)
		}
	}
	if w.spec.RepoRoot == "" {
		return fmt.Errorf(`repo-relative source %s has no repository to read from: name the repository in TOML `+
			`as { local = "<repo>", subdir = "<pack-subdir>" } or { pack = "<handle>", subdir = "<pack-subdir>" } `+
			`(a bare file:// path names no repository)`, w.spec.RepoSources[0])
	}
	rootAbs, err := filepath.Abs(w.spec.RepoRoot)
	if err != nil {
		return err
	}
	rootResolved, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return fmt.Errorf("repository root %s: %w", w.spec.RepoRoot, err)
	}
	w.rootResolved = rootResolved
	w.res.plan.repoRoot = rootResolved
	w.destRoot = repoSourcesDir
	defer func() { w.destRoot = "" }()

	if w.spec.FollowSymlinks {
		for _, p := range w.spec.RepoSources {
			if err := w.followedRepoSource(rootAbs, p); err != nil {
				return err
			}
		}
		return nil
	}

	root, err := os.OpenRoot(rootResolved)
	if err != nil {
		return fmt.Errorf("repository root %s: %w", w.spec.RepoRoot, err)
	}
	w.root = root
	for _, p := range w.spec.RepoSources {
		if err := w.repoSource(root, p); err != nil {
			return err
		}
	}
	return nil
}

// followedRepoSource stages one repo-relative source under FollowSymlinks == true: its path is resolved
// (a link to a file or a directory is followed), then walked as the pack walk walks a followed tree.
func (w *walker) followedRepoSource(rootAbs, p string) error {
	real, err := filepath.EvalSymlinks(filepath.Join(rootAbs, filepath.FromSlash(p)))
	if err != nil {
		return fmt.Errorf("repo-relative source %s is missing from the repository %s: %w", p, rootAbs, err)
	}
	fi, err := os.Stat(real)
	if err != nil {
		return fmt.Errorf("repo-relative source %s: %w", p, err)
	}
	if fi.IsDir() {
		if err := w.declaredDir(p); err != nil {
			return err
		}
		return w.dir(real, p)
	}
	if !fi.Mode().IsRegular() {
		return specialFileError(p)
	}
	return w.file(real, p, fi)
}

// repoSource stages one repo-relative source under FollowSymlinks == false, reading only through root.
func (w *walker) repoSource(root *os.Root, p string) error {
	lfi, err := root.Lstat(filepath.FromSlash(p))
	if err != nil {
		return fmt.Errorf("repo-relative source %s is missing from the repository %s: %w", p, w.spec.RepoRoot, err)
	}
	if lfi.IsDir() {
		if err := w.declaredDir(p); err != nil {
			return err
		}
		return w.repoTree(root, p)
	}
	return w.repoEntry(root, p, lfi)
}

// declaredDir creates a declared repo-relative directory's staged counterpart even when it holds no
// file, so an empty source is delivered as the empty directory it is (RSM-D3). An exclude filter that
// names the directory leaves it absent.
func (w *walker) declaredDir(p string) error {
	if !matches(p, w.spec.Only, w.spec.Exclude) {
		return nil
	}
	if w.res.plan != nil {
		w.res.plan.emptyDirs = append(w.res.plan.emptyDirs, repoSourcesDir+"/"+p)
	}
	if !w.write {
		return nil
	}
	return w.ensureDir(filepath.Join(w.spec.Dest, repoSourcesDir, filepath.FromSlash(p)))
}

// repoTree stages the files under the repository directory rel, reading through root. A .git, .yolo, or
// node_modules entry is skipped by name exactly as the pack walk skips it, and a directory symlink or
// escaping symlink anywhere in the tree is a hard refusal from repoEntry.
func (w *walker) repoTree(root *os.Root, rel string) error {
	dir, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return fmt.Errorf("repo-relative source %s: %w", rel, err)
	}
	err = w.sawDir(filepath.Join(w.rootResolved, filepath.FromSlash(rel)), dir.Stat)
	var entries []fs.DirEntry
	if err == nil {
		entries, err = dir.ReadDir(-1)
	}
	dir.Close()
	if err != nil {
		return fmt.Errorf("repo-relative source %s: %w", rel, err)
	}
	for _, e := range entries {
		name := e.Name()
		child := rel + "/" + name
		isLink := e.Type()&fs.ModeSymlink != 0
		switch {
		case (name == ".git" || name == ".yolo") && (e.IsDir() || isLink):
			continue
		case name == "node_modules" && (e.IsDir() || isLink):
			w.res.Skipped = append(w.res.Skipped, child)
			continue
		}
		lfi, err := root.Lstat(filepath.FromSlash(child))
		if err != nil {
			return fmt.Errorf("repo-relative source %s: %w", child, err)
		}
		if err := w.repoEntry(root, child, lfi); err != nil {
			return err
		}
	}
	return nil
}

// repoEntry stages one repository entry rel, whose Lstat is info. A directory is walked; a symlink
// is resolved through root (a dangling, escaping, or looping link is refused, a directory link is refused,
// a file link is copied); any other non-regular entry is a special file and is refused.
func (w *walker) repoEntry(root *os.Root, rel string, info fs.FileInfo) error {
	switch {
	case info.IsDir():
		return w.repoTree(root, rel)
	case info.Mode()&fs.ModeSymlink != 0:
		// The link is resolved in full, as the pack walk resolves one, so a chain of links cannot hide an
		// escape. os.Root refuses an absolute target even when it lands inside the repository, so the
		// resolved path is then re-expressed relative to the repository and read through root: that read is
		// confined by the kernel, which also covers a link swapped in after this check.
		real, err := filepath.EvalSymlinks(filepath.Join(w.rootResolved, filepath.FromSlash(rel)))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("repo-relative source %s is a symlink that resolves to nothing (a dangling link)", rel)
			}
			return fmt.Errorf("repo-relative source %s is a symlink that cannot be resolved (a symlink loop): %w", rel, err)
		}
		inside, err := relInside(w.rootResolved, real)
		if err != nil {
			return fmt.Errorf("repo-relative source %s: %w", rel, err)
		}
		if !inside {
			return fmt.Errorf("repo-relative source %s is a symlink pointing outside the repository "+
				"(refusing: an escaping symlink could stage a host secret into the jail)", rel)
		}
		target, err := root.Stat(slashRel(w.rootResolved, real))
		if err != nil {
			return fmt.Errorf("repo-relative source %s: %w", rel, err)
		}
		if target.IsDir() {
			return fmt.Errorf("repo-relative source %s is a directory symlink (refusing: a directory link is "+
				"neither traversed nor skipped; name the real directory instead)", rel)
		}
		return w.repoFile(root, rel, slashRel(w.rootResolved, real), target)
	default:
		return w.repoFile(root, rel, rel, info)
	}
}

// relInside reports whether path lies within root, and returns the path relative to root when it does.
// Both are absolute and resolved by the caller.
func relInside(root, path string) (bool, error) {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return false, err
	}
	return r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)), nil
}

// slashRel is path relative to root, in the slash form os.Root and the staged tree use. It is only called
// after relInside has confirmed path lies within root.
func slashRel(root, path string) string {
	r, _ := filepath.Rel(root, path)
	return filepath.ToSlash(r)
}

// repoFile stages one repository file: rel is its repository-relative name (what the filters and the staged
// tree see), and from is the path under root it is read from (rel itself, or a link's resolved target). The
// special-file refusal and the filters apply to rel.
func (w *walker) repoFile(root *os.Root, rel, from string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return specialFileError(rel)
	}
	if !matches(rel, w.spec.Only, w.spec.Exclude) {
		w.res.Excluded = append(w.res.Excluded, rel)
		return nil
	}
	stagedRel := repoSourcesDir + "/" + rel
	if w.write {
		dst := filepath.Join(w.spec.Dest, filepath.FromSlash(stagedRel))
		if err := w.ensureDir(filepath.Dir(dst)); err != nil {
			return fmt.Errorf("staging %s: %w", rel, err)
		}
		if !w.pool.add(copyJob{root: root, src: from, dst: dst, rel: rel, mode: info.Mode()}) {
			return errStagingAborted
		}
	}
	w.res.Staged = append(w.res.Staged, stagedRel)
	w.sawFile(plannedFile{rel: stagedRel, src: from, inRepo: true, info: info})
	return nil
}

// reservedRepoSourceSegment returns the first segment of a declared repo-relative path that is never
// staged (.git, .yolo, node_modules, or the staged-tree directory itself), or "" when none is. Every
// segment counts, not only the first, so `tools/.git` is refused as well as `.git`.
func reservedRepoSourceSegment(p string) string {
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case ".git", ".yolo", "node_modules", repoSourcesDir:
			return seg
		}
	}
	return ""
}

// matches applies the only/exclude globs to a pack-relative path.
//
// A glob matches if it matches the whole path OR any leading directory prefix of
// it, so `only: ["skills/rust-*"]` takes the entire rust-* skill DIRECTORY rather
// than only files literally named that. That is what a user means, and the literal
// reading would silently stage nothing.
func matches(rel string, only, exclude []string) bool {
	if len(only) > 0 && !matchAny(rel, only) {
		return false
	}
	return !matchAny(rel, exclude)
}

// Matches reports whether a pack-relative path survives the filters used by Stage and Check.
func Matches(rel string, only, exclude []string) bool {
	return matches(rel, only, exclude)
}

func matchAny(rel string, globs []string) bool {
	for _, g := range globs {
		g = strings.Trim(g, "/")
		if globMatch(g, rel) {
			return true
		}
		// Prefix match: the glob names a directory containing rel.
		parts := strings.Split(rel, "/")
		for i := 1; i < len(parts); i++ {
			if globMatch(g, strings.Join(parts[:i], "/")) {
				return true
			}
		}
	}
	return false
}

// globMatch is filepath.Match with a malformed pattern treated as no-match rather
// than as an error, so one bad glob cannot fail an entire stage. `yolo pack lint`
// is where a bad pattern gets reported.
func globMatch(pattern, name string) bool {
	ok, err := filepath.Match(pattern, name)
	return err == nil && ok
}

// targetInsideRoot reports whether a symlink at path resolves inside root. Uses
// EvalSymlinks so a chain of links cannot smuggle an escape past a single check.
func targetInsideRoot(root, path string) (bool, error) {
	rootResolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		rootResolved = root
	}
	return targetInsideResolvedRoot(rootResolved, path)
}

func targetInsideResolvedRoot(rootResolved, path string) (bool, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		// A dangling link stages nothing useful and is very likely a mistake; treat
		// it as outside rather than guessing.
		return false, nil
	}
	rel, err := filepath.Rel(rootResolved, resolved)
	if err != nil {
		return false, err
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// clearContents removes every entry INSIDE dir, leaving dir itself intact (rule 3).
func clearContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies src to dst, creating parent dirs, at 0o644 — or 0o755 when srcMode
// carries an execute bit.
//
// This USED to force 0o644 unconditionally, on the reasoning that "a staged pack file is
// content, so the exec bit never rides along." That is what made a pack unable to ship a
// working script through any channel: a skill telling an agent to run its own tool
// delivered a tool nothing could run. Carrying the bit is the feature, and it is the whole
// of what replaced the retired admission gate (see the package doc).
//
// Only the 0o111 bits come from the source; the read/write bits stay 0o644, so a
// group-writable file in someone else's repo does not widen the staged copy.
func copyFileWithBuf(src, dst string, srcMode os.FileMode, buf []byte) error {
	mode := stagedMode(srcMode)
	if cloned, err := tryClonePath(src, dst, mode); cloned {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if !tryCloneOpenFiles(in, out) {
		if _, err := io.CopyBuffer(out, in, buf); err != nil {
			out.Close()
			return err
		}
	}
	// Chmod explicitly: O_CREATE's mode is masked by umask, and an existing dst (a
	// re-stage into a dir whose contents were cleared, or a same-name file) keeps its old
	// mode entirely. Neither path reliably lands the exec bit without this.
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// stagedMode is the mode a staged file lands with: 0o755 when the source carries an execute bit, 0o644
// otherwise. Only the execute bit comes from the source (see copyFileWithBuf).
func stagedMode(srcMode os.FileMode) os.FileMode {
	if srcMode.Perm()&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

// copyFromRoot copies the repository file rel (read through root, so the read stays inside the
// repository) to dst with the mode copyFileWithBuf would give it.
func copyFromRoot(root *os.Root, rel, dst string, srcMode os.FileMode, buf []byte) error {
	in, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return err
	}
	defer in.Close()
	mode := stagedMode(srcMode)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.CopyBuffer(out, in, buf); err != nil {
		out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
