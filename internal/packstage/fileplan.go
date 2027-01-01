package packstage

// fileplan.go stages a pack a second time from the FILE LIST its first walk recorded: Check (or
// Stage) decides which files a pack delivers, and FilePlan.Stage copies exactly those, reading no
// source directory, matching no filter and resolving no link again.
//
// A list goes stale when its source is edited. Spec.Identify is for a source that can be: the walk
// then records the identity of every file it kept and every directory it listed (adding, removing or
// renaming an entry moves its directory's modification time), and Stage refuses with ErrPlanStale
// unless each is the one the walk saw.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrPlanStale is FilePlan.Stage's refusal of a source that changed since the walk.
var ErrPlanStale = errors.New("the pack changed since it was read")

// racyWindow is how close to the walk a modification time may be and still tell a later edit apart.
// Two writes inside one timestamp granule carry one time, and the coarsest common granule is two
// seconds, so anything modified that recently is stale without asking.
const racyWindow = 2 * time.Second

// FilePlan is the files one walk kept, with where each is read from.
type FilePlan struct {
	files []plannedFile
	// dirs are the directories the walk listed, recorded only when identified.
	dirs []plannedFile
	// emptyDirs are staged directories that exist even when they hold no file (declaredDir).
	emptyDirs  []string
	repoRoot   string // what an inRepo file is read through, "" when there is none
	identified bool
	taken      time.Time
	result     Result
}

type plannedFile struct {
	rel string // the staged path, "" for a directory
	// src is the path to read, relative to the plan's repoRoot when inRepo, which confines the read
	// to the repository as the walk's own was.
	src    string
	inRepo bool
	info   os.FileInfo // nil when the walk did not need it
}

// PlanOf is the plan for a tree whose files are already listed: rels, slash-separated under root.
func PlanOf(root string, listed *Result) *FilePlan {
	p := &FilePlan{result: Result{Staged: listed.Staged, Excluded: listed.Excluded, Skipped: listed.Skipped}}
	for _, rel := range listed.Staged {
		p.files = append(p.files, plannedFile{rel: rel, src: filepath.Join(root, filepath.FromSlash(rel))})
	}
	return p
}

func (w *walker) sawFile(f plannedFile) {
	if w.res.plan != nil {
		w.res.plan.files = append(w.res.plan.files, f)
	}
}

func (w *walker) sawDir(path string, stat func() (os.FileInfo, error)) error {
	if w.res.plan == nil || !w.spec.Identify {
		return nil
	}
	info, err := stat()
	if err != nil {
		return err
	}
	w.res.plan.dirs = append(w.res.plan.dirs, plannedFile{src: path, info: info})
	return nil
}

// Stage copies the planned files into dest, whose contents it clears first, and returns what the
// walk reported. On an error dest may hold a partial copy.
func (p *FilePlan) Stage(dest string) (*Result, error) {
	// Before any copy, so a pack known to be stale costs its stats and nothing else.
	if err := p.unchanged(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	if err := clearContents(dest); err != nil {
		return nil, err
	}
	w := walker{createdDirs: map[string]bool{}}
	for _, rel := range p.emptyDirs {
		if err := w.ensureDir(filepath.Join(dest, filepath.FromSlash(rel))); err != nil {
			return nil, err
		}
	}
	var root *os.Root
	if p.repoRoot != "" {
		var err error
		if root, err = os.OpenRoot(p.repoRoot); err != nil {
			return nil, fmt.Errorf("repository root %s: %w", p.repoRoot, err)
		}
		defer root.Close()
	}
	pool := newCopyPool()
	err := p.copyInto(dest, root, &w, pool)
	if cerr := pool.finish(); cerr != nil {
		return nil, cerr
	}
	if err != nil {
		return nil, err
	}
	// And after: an edit during the copy moves an identity too.
	if err := p.unchanged(); err != nil {
		return nil, err
	}
	res := p.result
	return &res, nil
}

func (p *FilePlan) copyInto(dest string, root *os.Root, w *walker, pool *copyPool) error {
	for _, f := range p.files {
		dst := filepath.Join(dest, filepath.FromSlash(f.rel))
		if err := w.ensureDir(filepath.Dir(dst)); err != nil {
			return fmt.Errorf("staging %s: %w", f.rel, err)
		}
		job := copyJob{src: f.src, dst: dst, rel: f.rel}
		if f.inRepo {
			job.root = root
		}
		info := f.info
		if info == nil {
			var err error
			if info, err = os.Stat(f.src); err != nil {
				return fmt.Errorf("staging %s: %w", f.rel, err)
			}
		}
		job.mode = info.Mode()
		if !pool.add(job) {
			return nil // finish reports the failure
		}
	}
	return nil
}

// unchanged reports ErrPlanStale unless every recorded file and directory is the one the walk saw.
func (p *FilePlan) unchanged() error {
	if !p.identified {
		return nil
	}
	settled := p.taken.Add(-racyWindow)
	for _, list := range [][]plannedFile{p.dirs, p.files} {
		for _, f := range list {
			path := f.src
			if f.inRepo {
				path = filepath.Join(p.repoRoot, filepath.FromSlash(f.src))
			}
			now, err := os.Stat(path)
			if err != nil || !os.SameFile(f.info, now) || f.info.Size() != now.Size() || f.info.Mode() != now.Mode() ||
				!f.info.ModTime().Equal(now.ModTime()) || !now.ModTime().Before(settled) {
				return fmt.Errorf("%w (%s)", ErrPlanStale, path)
			}
		}
	}
	return nil
}
