package packworktree

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// adminFileCap bounds every git admin file read here. A `gitdir` or `HEAD` is one line.
const adminFileCap = 4 << 10

// maxRegistrations bounds how many `.git/worktrees` entries one scan reads.
const maxRegistrations = 1000

// containerWorkspace is the jail's spelling of the workspace; a registration written inside a
// container is read against the host directory it names.
const containerWorkspace = "/workspace"

// Scan is what one resolved root holds in one workspace. It is read-only and never runs git.
type Scan struct {
	Root ResolvedRoot
	// Absent is set when the root's directory does not exist: there is nothing to report.
	Absent bool
	// Refusal names the link refused on the way to the root, when the root could not be opened
	// without following one. Nothing beneath it was measured.
	Refusal string
	// Err is any other reason the root could not be read.
	Err string
	// Children are the matched child directories, oldest idle first.
	Children []Child
	// Refused counts matched entries that are symlinks: never followed, never measured.
	Refused int
	// Measured counts the matched children that could be opened and sized. When it is zero but
	// Children is not, nothing was measured and Bytes is not a size at all.
	Measured int
	// Bytes is the apparent size of the matched children only. Partial means it is a lower bound
	// (the walk budget ran out, or a subtree could not be read; Unreadable counts those).
	Bytes      int64
	Partial    bool
	Unreadable int
	// NotGit is set when the workspace has no `.git` directory this package can read. Children
	// are then never marked Registered.
	NotGit bool
}

// Child is one matched child directory of a root.
type Child struct {
	Name string
	// Registered is set when `.git/worktrees` holds an admin entry for this directory. Its
	// LastActive is then the newest of the admin entry's HEAD and index mtimes.
	Registered bool
	// LastActive is the child directory's own mtime when unregistered.
	LastActive time.Time
}

// ScanWorkspace measures every root in workspace. budget bounds each root's walk (zero means
// unbounded) and now supplies the clock the budget is checked against. A workspace that does
// not exist yields absent scans, never an error.
func ScanWorkspace(workspace string, roots []ResolvedRoot, budget time.Duration, now func() time.Time) []Scan {
	if now == nil {
		now = time.Now
	}
	ws := workspace
	if real, err := filepath.EvalSymlinks(workspace); err == nil {
		ws = real
	}
	regs, notGit := readRegistrations(ws)
	out := make([]Scan, 0, len(roots))
	for _, r := range roots {
		out = append(out, scanRoot(ws, r, regs, notGit, budget, now))
	}
	return out
}

func scanRoot(ws string, r ResolvedRoot, regs map[string]time.Time, notGit bool, budget time.Duration, now func() time.Time) Scan {
	s := Scan{Root: r, NotGit: notGit}
	var deadline time.Time
	if budget > 0 {
		deadline = now().Add(budget)
	}

	dir, full, err := openRootDir(ws, r.Path)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			s.Absent = true
		case isLinkRefusal(err):
			s.Refusal = "a symlink on the way to " + r.Path + " was refused and not followed"
		default:
			s.Err = err.Error()
		}
		return s
	}
	defer dir.Close()

	f, err := dir.Open(".")
	if err != nil {
		s.Err = err.Error()
		return s
	}
	entries, _ := f.ReadDir(-1)
	f.Close()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, e := range entries {
		if ok, _ := filepath.Match(r.Pattern, e.Name()); !ok {
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			s.Refused++
			continue
		}
		if !e.IsDir() {
			continue
		}
		childFull := filepath.Join(full, e.Name())
		child := Child{Name: e.Name()}
		if info, err := e.Info(); err == nil {
			child.LastActive = info.ModTime()
		}
		if last, ok := regs[childFull]; ok {
			child.Registered = true
			// An admin entry with neither HEAD nor index has no activity time: keep the directory's.
			if !last.IsZero() {
				child.LastActive = last
			}
		}
		s.Children = append(s.Children, child)

		sub, err := paths.OpenStateSubdirRoot(dir, e.Name(), childFull)
		if err != nil {
			if isLinkRefusal(err) {
				s.Refused++
				s.Children = s.Children[:len(s.Children)-1]
			} else {
				s.Unreadable++
			}
			continue
		}
		s.Measured++
		b, partial, unreadable := sizeTree(sub, childFull, deadline, now)
		sub.Close()
		s.Bytes += b
		s.Partial = s.Partial || partial
		s.Unreadable += unreadable
	}
	sort.SliceStable(s.Children, func(i, j int) bool {
		return s.Children[i].LastActive.Before(s.Children[j].LastActive)
	})
	if s.Unreadable > 0 {
		s.Partial = true
	}
	return s
}

// openRootDir opens <ws>/<rel> one component at a time, refusing any link along the way. It
// returns the root and the host path it was opened at.
func openRootDir(ws, rel string) (*os.Root, string, error) {
	cur, err := paths.OpenStateDirRoot(ws)
	if err != nil {
		return nil, "", err
	}
	full := ws
	for _, seg := range strings.Split(rel, "/") {
		full = filepath.Join(full, seg)
		next, err := paths.OpenStateSubdirRoot(cur, seg, full)
		cur.Close()
		if err != nil {
			return nil, "", err
		}
		cur = next
	}
	return cur, full, nil
}

// isLinkRefusal reports whether err is the refusal to follow a symbolic link.
func isLinkRefusal(err error) bool {
	var lerr *paths.LinkedStateDirError
	return errors.As(err, &lerr)
}

// sizeTree sums the apparent size of the regular files beneath r without following any link.
// deadline zero means no budget. It returns how many bytes it saw, whether it stopped early, and
// how many entries it could not read.
func sizeTree(r *os.Root, full string, deadline time.Time, now func() time.Time) (int64, bool, int) {
	f, err := r.Open(".")
	if err != nil {
		return 0, false, 1
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	unreadable := 0
	if err != nil {
		unreadable++
	}
	var bytes int64
	partial := false
	for _, e := range entries {
		if !deadline.IsZero() && !now().Before(deadline) {
			return bytes, true, unreadable
		}
		mode := e.Type()
		switch {
		case mode&fs.ModeSymlink != 0:
			continue
		case e.IsDir():
			childFull := filepath.Join(full, e.Name())
			sub, err := paths.OpenStateSubdirRoot(r, e.Name(), childFull)
			if err != nil {
				unreadable++
				continue
			}
			b, p, u := sizeTree(sub, childFull, deadline, now)
			sub.Close()
			bytes += b
			partial = partial || p
			unreadable += u
		case mode.IsRegular():
			info, err := e.Info()
			if err != nil {
				unreadable++
				continue
			}
			bytes += info.Size()
		}
	}
	return bytes, partial, unreadable
}

// readRegistrations maps every `.git/worktrees/<id>` registration of ws, by the host path of the
// worktree it names, to its newest HEAD or index mtime. notGit is set when there is no `.git`
// directory to read, or when `.git/worktrees` is a link. A jail-written path spelled as
// /workspace is read against ws.
func readRegistrations(ws string) (map[string]time.Time, bool) {
	regs := map[string]time.Time{}
	gitDir := filepath.Join(ws, ".git")
	gr, err := paths.OpenStateDirRoot(gitDir)
	if err != nil {
		return regs, true
	}
	defer gr.Close()
	wr, err := paths.OpenStateSubdirRoot(gr, "worktrees", filepath.Join(gitDir, "worktrees"))
	if err != nil {
		if isLinkRefusal(err) {
			return regs, true
		}
		return regs, false // a repository with no linked worktree has no worktrees/ directory
	}
	defer wr.Close()
	f, err := wr.Open(".")
	if err != nil {
		return regs, false
	}
	ids, _ := f.Readdirnames(maxRegistrations)
	f.Close()
	sort.Strings(ids)
	for _, id := range ids {
		admin := filepath.Join(gitDir, "worktrees", id)
		ar, err := paths.OpenStateSubdirRoot(wr, id, admin)
		if err != nil {
			continue
		}
		gitdir, err := readAdminFile(ar, "gitdir")
		if err == nil && gitdir != "" {
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(admin, gitdir)
			}
			tree := filepath.Dir(applyContainerAlias(filepath.Clean(gitdir), ws))
			if resolved, rerr := filepath.EvalSymlinks(tree); rerr == nil {
				tree = resolved
			}
			regs[tree] = adminActivity(ar)
		}
		ar.Close()
	}
	return regs, false
}

// applyContainerAlias rewrites a path spelled in the jail's /workspace to the host workspace. A
// path already beneath ws is left alone: a host workspace may itself live under /workspace.
func applyContainerAlias(p, ws string) string {
	if p == ws || strings.HasPrefix(p, ws+string(filepath.Separator)) {
		return p
	}
	if p == containerWorkspace {
		return ws
	}
	if rest, ok := strings.CutPrefix(p, containerWorkspace+string(filepath.Separator)); ok {
		return filepath.Join(ws, rest)
	}
	return p
}

// adminActivity is the newer of an admin entry's HEAD and index mtimes.
func adminActivity(ar *os.Root) time.Time {
	var last time.Time
	for _, name := range []string{"HEAD", "index"} {
		if fi, err := ar.Lstat(name); err == nil && fi.ModTime().After(last) {
			last = fi.ModTime()
		}
	}
	return last
}

// readAdminFile reads the first line of a regular admin file beneath ar, at most adminFileCap
// bytes of it. A link at name is never read.
func readAdminFile(ar *os.Root, name string) (string, error) {
	f, err := paths.OpenRegularFileBeneath(ar, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, adminFileCap))
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line), nil
}
