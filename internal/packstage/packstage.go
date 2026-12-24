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
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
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
}

// repoSourcesDir is the reserved directory of a staged tree holding the repo-relative sources. It
// mirrors packdecl.StagedRepoSourcesDir; this package takes no internal imports.
const repoSourcesDir = ".yolo-repo-sources"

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

	res := &Result{}
	w := walker{
		spec:         spec,
		write:        write,
		rootAbs:      rootAbs,
		rootResolved: rootResolved,
		res:          res,
		following:    map[string]bool{},
		createdDirs:  map[string]bool{},
	}

	var (
		wg        sync.WaitGroup
		abortOnce sync.Once
		errOnce   sync.Once
		firstErr  error
	)
	if write {
		w.jobs = make(chan copyJob, 256)
		w.abortCh = make(chan struct{})
		recordErr := func(err error) {
			errOnce.Do(func() {
				firstErr = err
				abortOnce.Do(func() { close(w.abortCh) })
			})
		}
		workers := runtime.GOMAXPROCS(0)
		if workers < 4 {
			workers = 4
		} else if workers > 16 {
			workers = 16
		}
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 32*1024)
				for job := range w.jobs {
					if w.aborted() {
						return
					}
					if err := copyFileWithBuf(job.src, job.dst, job.mode, buf); err != nil {
						recordErr(fmt.Errorf("staging %s: %w", job.rel, err))
						return
					}
				}
			}()
		}
	}

	walkErr := w.dir(rootAbs, "")
	if walkErr == nil {
		walkErr = w.repoSources()
	}
	if write {
		close(w.jobs)
		wg.Wait()
	}
	if walkErr != nil {
		return nil, walkErr
	}
	if firstErr != nil {
		return nil, firstErr
	}
	sort.Strings(res.Staged)
	sort.Strings(res.Excluded)
	sort.Strings(res.Skipped)
	return res, nil
}

type copyJob struct {
	src  string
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
	jobs        chan copyJob
	abortCh     chan struct{}
}

func (w *walker) aborted() bool {
	if w.abortCh == nil {
		return false
	}
	select {
	case <-w.abortCh:
		return true
	default:
		return false
	}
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
			return nil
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
		// would put a whole second .git tree inside the jail.
		if isDir && (rel == ".git" || strings.HasSuffix(rel, "/.git")) {
			return filepath.SkipDir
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
			return nil // directories are created lazily, per staged file
		}

		if isSymlink {
			resolved, err := w.link(p, rel)
			if err != nil || resolved == nil {
				return err
			}
			return w.file(p, rel, resolved.Mode())
		}
		if !matches(rel, w.spec.Only, w.spec.Exclude) {
			w.res.Excluded = append(w.res.Excluded, rel)
			return nil
		}
		var mode os.FileMode
		if w.write {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			mode = fi.Mode()
		}
		return w.stageFile(p, rel, mode)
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
			return resolved, nil
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("pack file %s: %w", rel, err)
		}
		if w.following[real] {
			return nil, fmt.Errorf("pack file %s is a symlink loop (it leads back into %s)", rel, real)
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
	return resolved, nil
}

// file stages one regular file (a followed link's target included) at rel, or records it
// excluded.
func (w *walker) file(path, rel string, mode os.FileMode) error {
	if !matches(rel, w.spec.Only, w.spec.Exclude) {
		w.res.Excluded = append(w.res.Excluded, rel)
		return nil
	}
	return w.stageFile(path, rel, mode)
}

func (w *walker) stageFile(path, rel string, mode os.FileMode) error {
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
		select {
		case w.jobs <- copyJob{src: path, dst: dst, rel: rel, mode: mode}:
		case <-w.abortCh:
			return filepath.SkipAll
		}
	}
	w.res.Staged = append(w.res.Staged, stagedRel)
	return nil
}

// repoSources stages each repo-relative source (RSM-D3/RSM-D4). A source is read from RepoRoot at its
// path and staged under repoSourcesDir; its symlinks are confined to RepoRoot unless spec.FollowSymlinks,
// and a missing source is an error, never a skip. Its only/exclude filters see the repository-relative path.
func (w *walker) repoSources() error {
	if len(w.spec.RepoSources) == 0 {
		return nil
	}
	if w.spec.RepoRoot == "" {
		return fmt.Errorf("repo-relative source %s has no repository to read from: name the repository "+
			"with source and subdir (a bare file:// path names no repository)", w.spec.RepoSources[0])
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
	w.destRoot = repoSourcesDir
	defer func() { w.destRoot = "" }()
	for _, p := range w.spec.RepoSources {
		abs := filepath.Join(rootAbs, filepath.FromSlash(p))
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return fmt.Errorf("repo-relative source %s is missing from the repository %s: %w", p, rootAbs, err)
		}
		if !w.spec.FollowSymlinks {
			ok, err := targetInsideResolvedRoot(rootResolved, abs)
			if err != nil {
				return fmt.Errorf("repo-relative source %s: %w", p, err)
			}
			if !ok {
				return fmt.Errorf("repo-relative source %s is a symlink pointing outside the repository "+
					"(refusing: an escaping symlink could stage a host secret into the jail)", p)
			}
		}
		fi, err := os.Stat(real)
		if err != nil {
			return fmt.Errorf("repo-relative source %s: %w", p, err)
		}
		if fi.IsDir() {
			err = w.dir(real, p)
		} else {
			err = w.file(real, p, fi.Mode())
		}
		if err != nil {
			return err
		}
	}
	return nil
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
	mode := os.FileMode(0o644)
	if srcMode.Perm()&0o111 != 0 {
		mode = 0o755
	}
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
