package packsrc

// workingtree.go is the WORKING-TREE STAGING of a `local` pack (docs/reference/local-pack-clones.md#what-is-staged,
// LPC-D12..LPC-D14): when the launch's decision (localcopy.go) says the clone runs, the bytes the
// pack stages from are the clone's files as they are on disk.
//
//   - THE FILE SET is what git would add (LPC-D12): `git ls-files` tracked plus untracked-not-ignored, limited
//     to the pack's directory, never `.git`, never a gitlink (a submodule, which the origin copy does not
//     carry either). A tracked file deleted on disk is absent. Read once, here, at staging.
//   - LINKS ARE COPIED AS LINKS when they stay inside the pack, and a link that leaves it is not followed:
//     the clone is a FETCHED pack's content, not a `file://` pack's (LPC-D13), so the same pack stages the same
//     way whichever copy supplies it. Staging falls to origin's held copy and says which link (§6.5).
//   - THE COPY IS A SNAPSHOT in a directory the caller supplies (config.ResolvePack: the process pack tree), so
//     the staged tree is stable for the launch and the ordinary stager (packstage) runs over it as over any
//     fetched tree: its own no-escape rule is a second line, not the first.
//   - THE RECORD IS THE ONLY INPUT (LPC-D14): the launch check's record says whether the clone runs; nothing
//     here decides a copy. A record that is missing, unreadable or for another clone or branch is origin's.
//   - READ ONLY toward the clone: `git -C <clone>` with GIT_OPTIONAL_LOCKS=0 and fsmonitor off.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/reflink"
)

// WorkingTreeSpec asks for a `local` pack's working tree to be staged.
type WorkingTreeSpec struct {
	// Name is the pack's handle, the key of its launch record; Clone is the `local` path.
	Name, Clone string
	// Addr is the pack's parsed git address: its ref names the branch, its Path the in-repo directory.
	Addr Addr
	// Subdir is the entry's `subdir`, relative to the address's directory; the file set is limited to it.
	Subdir string
	// LocalDirty opts into staging uncommitted working-tree changes; false stages only the committed
	// tree at refs/heads/<ref>.
	LocalDirty bool
	// RepoPaths are the repository-relative sources the pack reads outside its directory. Each stages at
	// stagedRepoSourcesDir/<path>, beside the pack's own files, as a launch's materialized checkout holds them.
	RepoPaths []string
	// Dir returns a new, empty directory to snapshot into. It is called only when there is something to stage.
	Dir func() (string, error)
}

// stagedRepoSourcesDir is the reserved directory of a staged tree holding the repo-relative sources. It
// mirrors packdecl.StagedRepoSourcesDir; packsrc cannot import packdecl, which imports it.
const stagedRepoSourcesDir = ".yolo-repo-sources"

// WorkingTree is a staged working-tree copy.
type WorkingTree struct {
	// Root is the snapshot, laid out like the address's directory of origin's tree.
	Root string
	// Files counts the files staged and Untracked the ones git does not track yet.
	Files, Untracked int
}

type wtFile struct {
	// rel is the slash path below the address's directory; abs the file in the clone.
	rel, abs  string
	link      string
	isLink    bool
	untracked bool
	mode      os.FileMode
}

// wtPlan is the file set and the links that leave the pack.
type wtPlan struct {
	files   []wtFile
	escapes []string
}

// stagedRel is where a clone's file at p lands in the staged tree: relative to the address's directory when
// it lies in the pack's scope, else a repository source at <pack dir>/stagedRepoSourcesDir/<p>. The pack dir
// is the scope below the address (the snapshot keeps the subdirectory), so a repository source sits in the
// tree packstage walks from the pack's directory.
func stagedRel(p, addrPath, scope string) string {
	ap := strings.Trim(addrPath, "/")
	if scope == "" || p == scope || strings.HasPrefix(p, scope+"/") {
		if ap != "" {
			return strings.TrimPrefix(p, ap+"/")
		}
		return p
	}
	packDir := strings.Trim(strings.TrimPrefix(strings.Trim(scope, "/"), ap), "/")
	return path.Join(packDir, stagedRepoSourcesDir, p)
}

// scopeOf is the in-repo directory the file set is limited to: the address's directory, then `subdir`.
func scopeOf(addrPath, subdir string) string {
	return strings.Trim(path.Join(addrPath, subdir), "/")
}

// ResolveWorkingTree stages the pack's working tree when its launch record says the clone runs. It returns
// (nil, "") when origin's copy runs (no record, another clone or branch, an origin decision), and (nil, why)
// when the clone was to run and could not be staged, so the caller falls to origin's held copy and says why.
func (s *Store) ResolveWorkingTree(spec WorkingTreeSpec) (*WorkingTree, string) {
	rec, err := s.LoadLocalCopyRecord(spec.Name)
	if err != nil {
		return nil, ""
	}
	ref := strings.TrimPrefix(spec.Addr.Ref, "refs/heads/")
	if rec == nil || rec.Copy != CopyWorkingTree || rec.Clone != spec.Clone || rec.Ref != ref || rec.LocalDirty != spec.LocalDirty {
		return nil, ""
	}
	origin := "origin " + ref
	if rec.OriginCommit != "" {
		origin += " " + shortCommit(rec.OriginCommit)
	}
	kind := "the committed branch tip of "
	if spec.LocalDirty {
		kind = "the working tree of "
	}
	fail := func(why string) (*WorkingTree, string) {
		return nil, "pack " + spec.Name + ": " + kind + spec.Clone + " was not staged (" + why + ") — " +
			origin + " runs instead"
	}
	b, cancel := s.localCopyBudget()
	defer cancel()
	if !spec.LocalDirty {
		plan, err := s.planCommittedTree(b, spec.Clone, spec.Addr.Path, spec.Subdir, ref, true, spec.RepoPaths)
		if err != nil {
			return fail(oneLine(err))
		}
		if len(plan.escapes) > 0 {
			return fail(strings.Join(plan.escapes, "; ") + " — remove the link or point it inside the pack")
		}
		dir, err := spec.Dir()
		if err != nil {
			return fail(oneLine(err))
		}
		wt, err := s.stageCommittedTree(b, plan, dir)
		if err != nil {
			return fail(oneLine(err))
		}
		return wt, ""
	}
	plan, err := s.planWorkingTree(b, spec.Clone, spec.Addr.Path, spec.Subdir, spec.RepoPaths)
	if err != nil {
		return fail(oneLine(err))
	}
	if len(plan.escapes) > 0 {
		return fail(strings.Join(plan.escapes, "; ") + " — remove the link or point it inside the pack")
	}
	dir, err := spec.Dir()
	if err != nil {
		return fail(oneLine(err))
	}
	wt := &WorkingTree{Root: dir}
	for _, f := range plan.files {
		if err := copyWorkingFile(dir, f); err != nil {
			return fail(oneLine(err))
		}
		wt.Files++
		if f.untracked {
			wt.Untracked++
		}
	}
	return wt, ""
}

// planWorkingTree reads the file set of the clone limited to addrPath/subdir plus repoPaths, each file checked on disk.
// A file under repoPaths but outside addrPath/subdir is a repo-relative source: a link in it may not leave the clone.
func (s *Store) planWorkingTree(b budget, clone, addrPath, subdir string, repoPaths []string) (wtPlan, error) {
	var plan wtPlan
	env := []string{"GIT_OPTIONAL_LOCKS=0"}
	topOut, err := s.runEnv(b, "", env, "-C", clone, "-c", "core.fsmonitor=false", "rev-parse", "--show-toplevel")
	top := strings.TrimSpace(topOut)
	if err != nil || top == "" {
		return plan, errors.New("it is no longer a git clone")
	}
	top = filepath.Clean(top)
	scope := scopeOf(addrPath, subdir)
	spec := pathspecArgs(scope, repoPaths)
	base := []string{"-C", top, "-c", "core.fsmonitor=false", "ls-files", "-z"}
	tracked, err := s.runEnv(b, "", env, append(append(append([]string{}, base...), "-s"), spec...)...)
	if err != nil {
		return plan, fmt.Errorf("its files could not be listed: %w", err)
	}
	others, err := s.runEnv(b, "", env, append(append(append([]string{}, base...), "--others", "--exclude-standard"), spec...)...)
	if err != nil {
		return plan, fmt.Errorf("its untracked files could not be listed: %w", err)
	}
	type cand struct {
		p         string
		untracked bool
	}
	var cands []cand
	var gitlinks []string
	for _, e := range strings.Split(tracked, "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		if !ok || hasSegment(p, skippedPathSegments...) {
			continue
		}
		if err := reservedSourcesErr(p, scope); err != nil {
			return plan, err
		}
		if strings.HasPrefix(meta, "160000 ") {
			gitlinks = append(gitlinks, p)
			continue
		}
		cands = append(cands, cand{p: p})
	}
	for _, p := range strings.Split(others, "\x00") {
		if p == "" || strings.HasSuffix(p, "/") || hasSegment(p, skippedPathSegments...) { // a nested repository is listed as "dir/": not this pack's files
			continue
		}
		if err := reservedSourcesErr(p, scope); err != nil {
			return plan, err
		}
		cands = append(cands, cand{p: p, untracked: true})
	}
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c.p] || underAny(c.p, gitlinks) {
			continue
		}
		seen[c.p] = true
		rel := stagedRel(c.p, addrPath, scope)
		abs := filepath.Join(top, filepath.FromSlash(c.p))
		fi, err := os.Lstat(abs)
		if err != nil {
			continue // a tracked file deleted on disk is absent
		}
		f := wtFile{rel: rel, abs: abs, untracked: c.untracked, mode: 0o644}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(abs)
			if err != nil {
				return plan, err
			}
			f.isLink, f.link = true, target
			if leavesPackOrRepo(c.p, scope, rel, target, subdir) {
				plan.escapes = append(plan.escapes, fmt.Sprintf("%s is a link that leaves the pack (-> %s)", rel, target))
				continue
			}
		case fi.Mode().IsRegular():
			if fi.Mode()&0o111 != 0 {
				f.mode = 0o755
			}
		default:
			continue // a socket or a device is not pack content
		}
		plan.files = append(plan.files, f)
	}
	return plan, nil
}

type committedFile struct {
	rel    string
	oid    string
	link   string
	isLink bool
	mode   os.FileMode
}

type committedPlan struct {
	top     string
	files   []committedFile
	escapes []string
}

// planCommittedTree reads the committed tree at refs/heads/<ref> limited to addrPath/subdir plus repoPaths,
// skipping submodules (160000) and checking symlinks when checkLinks is true.
func (s *Store) planCommittedTree(b budget, clone, addrPath, subdir, ref string, checkLinks bool, repoPaths []string) (committedPlan, error) {
	var plan committedPlan
	env := []string{"GIT_OPTIONAL_LOCKS=0"}
	topOut, err := s.runEnv(b, "", env, "-C", clone, "-c", "core.fsmonitor=false", "rev-parse", "--show-toplevel")
	top := strings.TrimSpace(topOut)
	if err != nil || top == "" {
		return plan, errors.New("it is no longer a git clone")
	}
	top = filepath.Clean(top)
	plan.top = top
	scope := scopeOf(addrPath, subdir)
	spec := pathspecArgs(scope, repoPaths)
	lsArgs := append([]string{"-C", top, "-c", "core.fsmonitor=false", "ls-tree", "-r", "-z", "refs/heads/" + ref}, spec...)
	lsOut, err := s.runEnv(b, "", env, lsArgs...)
	if err != nil {
		return plan, fmt.Errorf("its committed tree could not be listed: %w", err)
	}
	type cand struct {
		p    string
		file committedFile
	}
	var cands []cand
	var gitlinks []string
	var linkOids []string
	for _, e := range strings.Split(lsOut, "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		if !ok || p == "" || hasSegment(p, skippedPathSegments...) {
			continue
		}
		if err := reservedSourcesErr(p, scope); err != nil {
			return plan, err
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 {
			continue
		}
		mode, typ, oid := fields[0], fields[1], fields[2]
		if mode == "160000" {
			gitlinks = append(gitlinks, p)
			continue
		}
		if typ != "blob" {
			continue
		}
		rel := stagedRel(p, addrPath, scope)
		f := committedFile{rel: rel, oid: oid, mode: 0o644}
		switch mode {
		case "120000":
			f.isLink = true
			linkOids = append(linkOids, oid)
		case "100755":
			f.mode = 0o755
		}
		cands = append(cands, cand{p: p, file: f})
	}
	var linkTargets map[string]string
	if checkLinks && len(linkOids) > 0 {
		var err error
		linkTargets, err = s.readCommittedBlobs(b, top, linkOids)
		if err != nil {
			return plan, fmt.Errorf("its symlinks could not be read: %w", err)
		}
	}
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c.p] || underAny(c.p, gitlinks) {
			continue
		}
		seen[c.p] = true
		f := c.file
		if f.isLink && checkLinks {
			target := linkTargets[f.oid]
			f.link = target
			if leavesPackOrRepo(c.p, scope, f.rel, target, subdir) {
				plan.escapes = append(plan.escapes, fmt.Sprintf("%s is a link that leaves the pack (-> %s)", f.rel, target))
				continue
			}
		}
		plan.files = append(plan.files, f)
	}
	return plan, nil
}

// manifestNames are the pack manifests a pack's directory may hold, in the order they are read: the first one present wins.
var manifestNames = []string{"pack.toml", "pack.jsonc", "pack.json"}

// ReadCommittedManifest reads the pack manifest that the committed branch tip of clone declares for the pack at
// a, in the subdirectory subdir: the first of manifestNames present under the pack's directory at refs/heads/<ref>.
// It reads the committed tree only, so an uncommitted edit to the manifest never reaches it; a dirty clone's
// launch plans its files from the working tree (planWorkingTree) and this manifest is what it reads for them.
// ok is false, with no error, when the tip has no manifest.
func (s *Store) ReadCommittedManifest(clone string, a Addr, subdir string) (name string, data []byte, ok bool, err error) {
	b, cancel := s.localCopyBudget()
	defer cancel()
	env := []string{"GIT_OPTIONAL_LOCKS=0"}
	topOut, err := s.runEnv(b, "", env, "-C", clone, "-c", "core.fsmonitor=false", "rev-parse", "--show-toplevel")
	top := strings.TrimSpace(topOut)
	if err != nil || top == "" {
		return "", nil, false, errors.New("it is no longer a git clone")
	}
	top = filepath.Clean(top)
	ref := strings.TrimPrefix(a.Ref, "refs/heads/")
	scope := scopeOf(a.Path, subdir)
	specs := make([]string, 0, len(manifestNames))
	for _, n := range manifestNames {
		specs = append(specs, literalPathspec(path.Join(scope, n)))
	}
	lsArgs := append([]string{"-C", top, "-c", "core.fsmonitor=false", "ls-tree", "-z", "refs/heads/" + ref, "--"}, specs...)
	lsOut, err := s.runEnv(b, "", env, lsArgs...)
	if err != nil {
		return "", nil, false, fmt.Errorf("its committed tree could not be listed: %w", err)
	}
	blobs := map[string]string{} // repo-relative path -> blob oid
	for _, e := range strings.Split(lsOut, "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 || fields[1] != "blob" || fields[0] == "120000" {
			continue
		}
		blobs[p] = fields[2]
	}
	for _, n := range manifestNames {
		oid, found := blobs[path.Join(scope, n)]
		if !found {
			continue
		}
		contents, err := s.readCommittedBlobs(b, top, []string{oid})
		if err != nil {
			return "", nil, false, fmt.Errorf("its committed %s could not be read: %w", n, err)
		}
		return n, []byte(contents[oid]), true, nil
	}
	return "", nil, false, nil
}

// skippedPathSegments are path segments whose files a pack never stages: version-control metadata, yolo's own
// state, and dependency trees.
var skippedPathSegments = []string{".git", ".yolo", "node_modules"}

// hasSegment reports whether p has one of names as a whole path segment.
func hasSegment(p string, names ...string) bool {
	return slices.ContainsFunc(strings.Split(p, "/"), func(seg string) bool { return slices.Contains(names, seg) })
}

// reservedSourcesErr refuses a file a clone already holds at .yolo-repo-sources inside the pack's scope: a launch
// reserves that name for the repository sources it stages beside the pack's own files, so a file of the same name
// would be mistaken for one of them. The error names the path so the pack's fallback can say why.
func reservedSourcesErr(p, scope string) error {
	inScope := scope == "" || p == scope || strings.HasPrefix(p, scope+"/")
	if !inScope || !hasSegment(p, stagedRepoSourcesDir) {
		return nil
	}
	return fmt.Errorf("%s is a %s entry inside the pack; a launch reserves that name for the repository sources it stages, so remove it",
		p, stagedRepoSourcesDir)
}

func (s *Store) readCommittedBlobs(b budget, top string, oids []string) (map[string]string, error) {
	cmd := s.gitCmd(b.ctx, "", "-C", top, "-c", "core.fsmonitor=false", "cat-file", "--batch")
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(oids))
	r := bufio.NewReader(stdout)
	for _, oid := range oids {
		hdr, err := r.ReadString('\n')
		if err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		parts := strings.Fields(strings.TrimSpace(hdr))
		if len(parts) != 3 || parts[1] != "blob" {
			_ = cmd.Wait()
			return nil, fmt.Errorf("unexpected cat-file header for %s: %q", oid, strings.TrimSpace(hdr))
		}
		size, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || size < 0 {
			_ = cmd.Wait()
			return nil, fmt.Errorf("invalid blob size for %s: %q", oid, parts[2])
		}
		buf := make([]byte, size)
		if _, err := io.ReadFull(r, buf); err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		if lf, err := r.ReadByte(); err != nil || lf != '\n' {
			_ = cmd.Wait()
			return nil, fmt.Errorf("malformed cat-file trailing byte for %s", oid)
		}
		out[oid] = string(buf)
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) stageCommittedTree(b budget, plan committedPlan, dir string) (*WorkingTree, error) {
	wt := &WorkingTree{Root: dir}
	var regFiles []committedFile
	for _, f := range plan.files {
		if f.isLink {
			dst := filepath.Join(dir, filepath.FromSlash(f.rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return nil, err
			}
			if err := os.Symlink(f.link, dst); err != nil {
				return nil, err
			}
			wt.Files++
		} else {
			regFiles = append(regFiles, f)
		}
	}
	if len(regFiles) == 0 {
		return wt, nil
	}
	var stdin strings.Builder
	for _, f := range regFiles {
		stdin.WriteString(f.oid)
		stdin.WriteByte('\n')
	}
	cmd := s.gitCmd(b.ctx, "", "-C", plan.top, "-c", "core.fsmonitor=false", "cat-file", "--batch")
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = strings.NewReader(stdin.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	r := bufio.NewReader(stdout)
	for _, f := range regFiles {
		hdr, err := r.ReadString('\n')
		if err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		parts := strings.Fields(strings.TrimSpace(hdr))
		if len(parts) != 3 || parts[1] != "blob" {
			_ = cmd.Wait()
			return nil, fmt.Errorf("unexpected cat-file header for %s: %q", f.rel, strings.TrimSpace(hdr))
		}
		size, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || size < 0 {
			_ = cmd.Wait()
			return nil, fmt.Errorf("invalid blob size for %s: %q", f.rel, parts[2])
		}
		dst := filepath.Join(dir, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, f.mode)
		if err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		_, copyErr := io.CopyN(out, r, size)
		closeErr := out.Close()
		if copyErr != nil {
			_ = cmd.Wait()
			return nil, copyErr
		}
		if closeErr != nil {
			_ = cmd.Wait()
			return nil, closeErr
		}
		if lf, err := r.ReadByte(); err != nil || lf != '\n' {
			_ = cmd.Wait()
			return nil, fmt.Errorf("malformed cat-file trailing byte for %s", f.rel)
		}
		wt.Files++
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	return wt, nil
}

// underAny reports whether p is a gitlink's path or below one.
func underAny(p string, links []string) bool {
	for _, l := range links {
		if p == l || strings.HasPrefix(p, l+"/") {
			return true
		}
	}
	return false
}

// pathspecArgs are the git arguments limiting a listing to scope (the pack's own directory) plus repoPaths,
// each anchored at the clone's top. A scope of "" or a repo path of "." is the whole clone.
func pathspecArgs(scope string, repoPaths []string) []string {
	spec := []string{"--"}
	if scope == "" || slices.Contains(repoPaths, ".") {
		return spec
	}
	spec = append(spec, ":(literal)"+scope)
	for _, p := range repoPaths {
		spec = append(spec, ":(literal)"+p)
	}
	return spec
}

// leavesPackOrRepo reports whether the link at p (repo-relative, rel its path in the pack) pointing at target
// escapes its bound: the pack directory for a file under scope, the clone's top for a repo-relative source.
func leavesPackOrRepo(p, scope, rel, target, subdir string) bool {
	if scope == "" || p == scope || strings.HasPrefix(p, scope+"/") {
		return leavesPack(rel, target, subdir)
	}
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return true
	}
	resolved := path.Clean(path.Join(path.Dir(p), target))
	return resolved == ".." || strings.HasPrefix(resolved, "../")
}

// leavesPack reports whether the link at rel (below the address's directory) pointing at target leaves the pack
// directory, which is subdir below that: an absolute target, or one that climbs out of it.
func leavesPack(rel, target, subdir string) bool {
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return true
	}
	resolved := path.Clean(path.Join(path.Dir(rel), target))
	sd := strings.Trim(path.Clean("/"+subdir), "/")
	if sd == "" {
		return resolved == ".." || strings.HasPrefix(resolved, "../")
	}
	return resolved != sd && !strings.HasPrefix(resolved, sd+"/")
}

// copyWorkingFile writes f into dir: a link as a link, a file by its bytes with only its exec bit kept.
func copyWorkingFile(dir string, f wtFile) error {
	dst := filepath.Join(dir, filepath.FromSlash(f.rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if f.isLink {
		return os.Symlink(f.link, dst)
	}
	in, err := os.Open(f.abs)
	if err != nil {
		return err
	}
	defer in.Close()
	if fi, err := in.Stat(); err != nil || !fi.Mode().IsRegular() {
		return errors.New(f.rel + " changed while it was read")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, f.mode)
	if err != nil {
		return err
	}
	_, err = reflink.CloneOrCopyFile(in, out, nil)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// recordLocalCopy writes the outcome's decision as the pack's launch record (LPC-D14). A record that cannot be
// written must not leave an older one for the staging to trust, so the decision is DOWNGRADED to origin's copy,
// said on the warned line with the next step, and the old record removed when it can be. The lockfile step then
// pins origin's commit, which is what runs.
func (s *Store) recordLocalCopy(o *Outcome) {
	d := o.Local
	err := s.SaveLocalCopyRecord(*d)
	if err == nil {
		return
	}
	_ = os.Remove(s.localCopyRecordPath(d.Name))
	d.Copy, d.Relation, d.Warn = CopyOrigin, relUnusable, true
	d.Line = "origin " + d.Ref + " " + shortCommit(d.OriginCommit) + " (the launch record of the clone " + d.Clone +
		" could not be written: " + oneLine(err) + " — fix the permissions of " + filepath.Dir(s.localCopyRecordPath(d.Name)) + ")"
}
