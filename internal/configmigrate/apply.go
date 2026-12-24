package configmigrate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"golang.org/x/sys/unix"
)

// ApplyOptions tunes Apply. The zero value is the real migration.
type ApplyOptions struct {
	// StopAfter is a test seam for a kill: it runs after each commit step, numbered from 0, and
	// true stops the migration there exactly as a kill would, journal and all.
	StopAfter func(step int, name string) bool
	// Command names who ran the migration in the config-changes log: "yolo config migrate" for
	// the verb, "launch offer" for the launch's offer. Empty reads as the verb.
	Command string
}

// ErrInterrupted is Apply stopped part way by its test seam: the files are as a kill there would
// leave them, and Resume finishes the moves.
var ErrInterrupted = errors.New("the migration stopped part way")

// ApplyResult is what Apply did.
type ApplyResult struct {
	// Written are the new files; Backups the originals kept as <name>.pre-migrate.
	Written, Backups []string
	// Links are the user's symlinks moved to their backup names, each with the file it points at,
	// which was not changed, and the regular file written in its place (RC-D41).
	Links []LinkedFile
	// Records are the records only yolo reads, each with what was done to it.
	Records []Record
	// PackRecords name each record of a renamed pack moved to its new name.
	PackRecords []string
	// Ignores are the plan's Ignores: names git would not keep out of commits, each with the line
	// the user may add. Nothing is written for them.
	Ignores []Ignore
}

// Apply carries out a plan that proved equal and that the launch's config gate accepted (RC-D44).
// It never rewrites an original's bytes and never restores one (RC-D45; config-migration.md, the commit
// steps):
//
//  1. Under the lock `yolo config set` takes, it refuses a file that changed since the plan and
//     any collision, then writes every converted file beside its destination under a hidden
//     staged name, and adds the git ignore lines. A kill here leaves the old layout loading as
//     before, and the next run removes the staged files.
//  2. It writes the journal: the list of moves still to make, with the bytes each must carry.
//  3. It makes the moves, every one a rename, a hard link or a symlink: the converted files no
//     top-level file reads yet, then each respelled TOML file and each top-level file, then the
//     originals nothing reads any more, each kept as <name>.pre-migrate. While the journal exists
//     the launch and `yolo check` refuse, naming `yolo config migrate`, which finishes the moves
//     (Resume): forward, never back.
//  4. It removes the journal, reads the written files back through the launch's readers, and
//     respells the records only yolo reads.
func Apply(p *MigrationPlan, opts ApplyOptions) (*ApplyResult, error) {
	if p == nil || !p.Equal {
		return nil, errNotEqual
	}
	if p.Refused != nil {
		return nil, p.Refused
	}
	res := &ApplyResult{}
	if len(p.Targets) == 0 {
		return res, nil
	}
	journal := journalPathFor(p.Graph.Request)
	if _, err := os.Lstat(journal); err == nil {
		return nil, fmt.Errorf("yolo changed nothing, because an earlier `yolo config migrate` stopped part way (its list of moves is %s). Run `yolo config migrate` to finish it first", journal)
	}
	unlock, err := lockTargets(p.Targets)
	if err != nil {
		return nil, err
	}
	defer unlock()
	for _, t := range p.Targets {
		now, err := os.ReadFile(t.Old)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w; nothing was changed", t.Old, err)
		}
		if !bytes.Equal(now, t.File.Bytes) {
			return nil, fmt.Errorf("yolo changed nothing, because %s changed since the migration was planned. Run `yolo config migrate` again", t.Old)
		}
	}
	if err := p.preflight(); err != nil {
		return nil, err
	}

	// Step 1: stage. Nothing a reader reads changes.
	for _, t := range p.Targets {
		info, err := os.Stat(t.Old)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w; nothing was changed", t.Old, err)
		}
		staged := stagedPath(t.New)
		_ = os.Remove(staged) // one a run killed before its journal left
		if err := createExclusive(staged, t.Bytes, info.Mode().Perm()); err != nil {
			removeStaged(p.Targets)
			return nil, fmt.Errorf("stage %s: %w; nothing was changed", t.New, err)
		}
	}
	res.Ignores = p.Ignores

	for _, t := range p.Targets {
		syncDir(filepath.Dir(t.New))
	}
	backups := make([]string, len(p.Targets))
	for i, t := range p.Targets {
		backups[i] = t.Backup
	}
	if err := ensureWorkspaceBackupDirs(p.Graph.Request.Workspace, backups); err != nil {
		removeStaged(p.Targets)
		return nil, fmt.Errorf("prepare backup directory: %w; nothing was changed", err)
	}
	if p.Graph.Request.UserConfigDir == "" && p.Graph.Request.Workspace != "" {
		if _, err := paths.EnsureWorkspaceStateDir(p.Graph.Request.Workspace); err != nil {
			removeStaged(p.Targets)
			return nil, fmt.Errorf("prepare workspace state directory: %w; nothing was changed", err)
		}
	}

	// Step 2: the journal, with everything the commit still has to do: the moves, the renamed
	// packs' records, the approval records and the read-back, so Resume finishes all of it.
	j := &migrationJournal{Version: 1, Workspace: p.Graph.Request.Workspace, Steps: commitSteps(p.Targets),
		UserConfigDir: p.Graph.Request.UserConfigDir, Renames: p.Renames, Records: journalRecords(p.Records),
		UserTop: newUserTop(p.Graph), Canonical: hashCanonical(p.canonical), Carries: p.Carries}
	if g := p.Graph; g.layer != nil {
		j.UserTop, j.Layer = g.Request.baseUserTop(), twinPath(g.layer.Logical)
	}
	if err := j.write(journal); err != nil {
		removeStaged(p.Targets)
		return nil, fmt.Errorf("write the migration's journal %s: %w; nothing was changed", journal, err)
	}
	syncDir(filepath.Dir(journal))

	// Step 3: the moves.
	for i, s := range j.Steps {
		if err := s.do(); err != nil {
			return nil, partWay(journal, s, err)
		}
		for _, d := range s.dirs() {
			syncDir(d)
		}
		if opts.StopAfter != nil && opts.StopAfter(i, s.String()) {
			return nil, &PartWayError{Journal: journal, Step: s.String(), Err: ErrInterrupted}
		}
	}

	// Step 4: the renamed packs' records, then the journal goes, the read-back, the approvals.
	if err := j.finish(journal, res); err != nil {
		return res, err
	}
	recordChanges(opts.Command, res, time.Now())
	return res, nil
}

// PartWayError is a commit stopped part way: nothing was put back, the journal lists the moves
// left, and `yolo config migrate` finishes them.
type PartWayError struct {
	Journal string
	Step    string
	Err     error
}

func (e *PartWayError) Error() string {
	return fmt.Sprintf("The migration stopped part way, at %s: %v. yolo put nothing back, so some of your files are converted and some are not. "+
		"Launches refuse until the migration is finished. Fix what the error names, then "+
		"run `yolo config migrate` to finish the moves listed in %s", e.Step, e.Err, e.Journal)
}

func (e *PartWayError) Unwrap() error { return e.Err }

// partWay is the error for a move that failed: nothing is put back, and the next run finishes.
func partWay(journal string, s commitStep, err error) error {
	return &PartWayError{Journal: journal, Step: s.String(), Err: err}
}

func removeStaged(targets []Target) {
	for _, t := range targets {
		_ = os.Remove(stagedPath(t.New))
	}
}

// stagedPath is the hidden name a converted file waits under, beside its destination.
func stagedPath(dest string) string {
	return filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+stagedSuffix)
}

// ensureWorkspaceBackupDirs creates <workspace>/.yolo/pre-migrate/... through
// paths.EnsureWorkspaceStateDir (enforcing workspace-scope and .gitignore) and refuses if .yolo or
// .yolo/pre-migrate is a symlink.
func ensureWorkspaceBackupDirs(workspace string, backupPaths []string) error {
	if workspace == "" {
		return nil
	}
	var wsBackups []string
	for _, b := range backupPaths {
		if IsWorkspaceBackup(workspace, b) {
			wsBackups = append(wsBackups, b)
		}
	}
	if len(wsBackups) == 0 {
		return nil
	}
	if _, err := paths.EnsureWorkspaceStateDir(workspace); err != nil {
		return err
	}
	stateRoot, err := paths.OpenStateDirRoot(paths.WorkspaceStateDir(workspace))
	if err != nil {
		return err
	}
	defer stateRoot.Close()
	if err := stateRoot.Mkdir("pre-migrate", 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	preRoot, err := paths.OpenStateSubdirRoot(stateRoot, "pre-migrate", filepath.Join(paths.WorkspaceStateDir(workspace), "pre-migrate"))
	if err != nil {
		return err
	}
	preRoot.Close()
	for _, b := range wsBackups {
		dir := filepath.Dir(b)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		syncDir(dir)
	}
	return nil
}

// journalPathFor is where a migration of req keeps its journal: the user config directory when
// it converts the user config, else the workspace's .yolo.
func journalPathFor(req Request) string {
	if req.UserConfigDir != "" {
		return filepath.Join(req.UserConfigDir, config.MigrationJournalName)
	}
	return filepath.Join(req.Workspace, ".yolo", config.MigrationJournalName)
}

// isTop is a target a top-level selector reads by its name: the user config or a workspace
// file, whose old and new names beside each other are refused.
func isTop(t Target) bool { return t.File.Via == "" && !t.File.fragment }

// commitSteps orders the moves so that the old layout keeps loading as long as it can: converted
// files nothing reads yet first, then the files the readers start from, then the originals
// nothing reads any more.
func commitSteps(targets []Target) []commitStep {
	var first, middle, last []commitStep
	for _, t := range targets {
		staged := stagedPath(t.New)
		switch {
		case t.New == t.Old:
			middle = append(middle, commitStep{Kind: stepReplace, From: staged, To: t.Old, Backup: t.Backup,
				Hash: hashOf(t.Bytes), OldHash: hashOf(t.File.Bytes), Text: t.LinkText})
		case isTop(t):
			middle = append(middle,
				commitStep{Kind: stepPlace, From: staged, To: t.New, Hash: hashOf(t.Bytes)},
				commitStep{Kind: stepBackup, From: t.Old, To: t.Backup, Hash: hashOf(t.File.Bytes), Text: t.LinkText})
		default:
			first = append(first, commitStep{Kind: stepPlace, From: staged, To: t.New, Hash: hashOf(t.Bytes)})
			last = append(last, commitStep{Kind: stepBackup, From: t.Old, To: t.Backup, Hash: hashOf(t.File.Bytes), Text: t.LinkText})
		}
	}
	return append(append(first, middle...), last...)
}

func newUserTop(g *Graph) string {
	if g.userTop == nil {
		return g.baseUser
	}
	if g.userTop.Role == RoleConvert {
		return twinPath(g.userTop.Logical)
	}
	return g.userTop.Logical
}

// respellRecords rewrites each record planned for respelling to what the launch computes from the
// new files, unless it changed since the plan. Respelling is not approval: a record that no
// longer holds what the old files said is left, and its workspace asks once.
func respellRecords(planned []Record, workspace string) []Record {
	out := make([]Record, 0, len(planned))
	for _, r := range planned {
		if r.State != RecordRespell {
			out = append(out, r)
			continue
		}
		read, current, write := config.ReadApprovalRecord, config.ApprovalRecordPart, config.WriteApprovalRecord
		if r.Kind == "boot baseline" {
			name := r.setup
			read = func(ws string) (string, bool, error) { return config.ReadBootBaseline(ws, name) }
			current = config.BootBaselinePart
			write = func(ws, part string) error { return config.WriteBootBaseline(ws, name, part) }
		}
		text, exists, err := read(workspace)
		if err != nil || !exists || text != r.before {
			r.State, r.Why = RecordLeft, "it changed while the migration ran, so the next launch asks you once"
			out = append(out, r)
			continue
		}
		now, err := current(workspace)
		if err != nil {
			r.State, r.Why = RecordLeft, "the new config could not be read the way a launch reads it ("+err.Error()+"), so the next launch asks you once"
			out = append(out, r)
			continue
		}
		if now != text {
			if err := write(workspace, now); err != nil {
				r.State, r.Why = RecordLeft, "it could not be written ("+err.Error()+"), so the next launch asks you once"
			}
		}
		out = append(out, r)
	}
	return out
}

// lockTargets takes the lock `yolo config set` takes for each file it replaces: its parent
// directory (flock on the directory itself, never on an inode a rename replaces), in a fixed
// order. No lock file is made beside a config file: the directory lock is the one every writer
// takes, and a file left there would outlive the old name it guarded (RC-D34).
func lockTargets(targets []Target) (func(), error) {
	dirSet := map[string]bool{}
	for _, t := range targets {
		dirSet[filepath.Dir(t.Old)] = true
	}
	return lockDirs(sortedKeys(dirSet))
}

// lockDirs takes the directory lock `yolo config set` takes on each of dirs, in the order given.
func lockDirs(dirs []string) (func(), error) {
	var release []func()
	unlock := func() {
		for i := len(release) - 1; i >= 0; i-- {
			release[i]()
		}
	}
	for _, dir := range dirs {
		f, err := os.Open(dir)
		if err != nil {
			unlock()
			return nil, fmt.Errorf("open %s: %w", dir, err)
		}
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
			f.Close()
			unlock()
			return nil, fmt.Errorf("lock %s: %w", dir, err)
		}
		release = append(release, func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() })
		held, err1 := f.Stat()
		named, err2 := os.Stat(dir)
		if err1 != nil || err2 != nil || !os.SameFile(held, named) {
			unlock()
			return nil, fmt.Errorf("%s changed while yolo waited for its lock. Run `yolo config migrate` again", dir)
		}
	}
	return unlock, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// createExclusive writes a new file that must not exist, complete or not at all: the bytes go to
// a temporary file first, which is then hard-linked to its name (a link never replaces).
func createExclusive(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".migrate-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return osLink(tmpPath, path)
}

// osLink is the hard-link primitive, overridable in tests to simulate EXDEV.
var osLink = os.Link

// linkNoReplace creates to as a copy/link of from without replacing an existing to.
// On a same-filesystem move it uses a hard link; across filesystems (EXDEV, such as
// a workspace on / backing up into .yolo/pre-migrate on /forge) it falls back to
// an atomic write + fsync + no-replace link inside filepath.Dir(to).
func linkNoReplace(from, to string) error {
	err := osLink(from, to)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
		return err
	}
	info, statErr := os.Stat(from)
	if statErr != nil {
		return statErr
	}
	data, readErr := os.ReadFile(from)
	if readErr != nil {
		return readErr
	}
	return createExclusive(to, data, info.Mode().Perm())
}

// renameNoReplace moves a file to a name that must not exist: a hard link (or
// cross-device atomic copy on EXDEV), then the old name removed.
func renameNoReplace(from, to string) error {
	if err := linkNoReplace(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}

// RemoveStaleStaged removes the converted files a migration of req staged and never moved into
// place: one killed after staging and before its journal, which leaves the old layout loading as
// before and a hidden copy of the converted bytes beside it. With a journal they are the
// migration's own, and Resume moves them; so nothing is removed then. It returns what it removed.
func RemoveStaleStaged(req Request) []string {
	if Interrupted(req) != "" {
		return nil
	}
	g, err := Discover(req)
	if err != nil {
		return nil
	}
	dirs := map[string]bool{}
	if req.UserConfigDir != "" {
		dirs[req.UserConfigDir] = true
	}
	if req.Workspace != "" {
		dirs[req.Workspace] = true
	}
	for _, f := range g.Files {
		for _, p := range []string{f.Logical, f.Physical} {
			if p != "" {
				dirs[filepath.Dir(p)] = true
			}
		}
	}
	var removed []string
	for _, dir := range sortedKeys(dirs) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			n := e.Name()
			if !e.Type().IsRegular() || !strings.HasPrefix(n, ".") || !strings.HasSuffix(n, stagedSuffix) {
				continue
			}
			if os.Remove(filepath.Join(dir, n)) == nil {
				removed = append(removed, filepath.Join(dir, n))
			}
		}
	}
	return removed
}

// stagedSuffix ends the hidden name a converted file waits under (stagedPath).
const stagedSuffix = ".migrate-staged"
