package brokerscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// live.go is the host side of a live scope change (docs/reference/live-config-apply.md "GitHub scope live"): `yolo
// config apply` finds the scope files of the brokers serving a running jail (LiveFiles) and
// rewrites only their repositories (ReplaceRepos), inside the source's lock transaction that
// every broker decision already takes, so a broker sees the old scope or the new one and never
// a torn file. The scope is still written only from a gate's approved result, never from
// re-reading the config.

// LiveFile is one scope file a running broker is bound to, as read.
type LiveFile struct {
	Path string
	File File // as read, identity fields included
}

// LiveFiles reads under the source's lock transaction. A missing scope directory is an empty set.
func LiveFiles(source, container, workspace string) ([]LiveFile, error) {
	return LiveFilesContext(context.Background(), source, container, workspace)
}

// LiveFilesContext is LiveFiles with context-bounded source lock acquisition.
func LiveFilesContext(ctx context.Context, source, container, workspace string) ([]LiveFile, error) {
	return liveFiles(ctx, source, func(f File) bool { return f.Container == container && f.Workspace == workspace }, false)
}

// EveryLiveFile is every scope file of source a running broker is bound to, whatever its
// container or workspace: `yolo approve` lists the working-set branches each one's approved
// grants declare (docs/reference/git-broker.md GB-D13).
func EveryLiveFile(ctx context.Context, source string) ([]LiveFile, error) {
	return liveFiles(ctx, source, func(File) bool { return true }, false)
}

// liveFiles reads, under the source's lock transaction, the scope files of source whose
// launch and broker are both alive and that match keeps.
// LiveApplyFilesContext refuses unclassified launch entries rather than treating
// a malformed/copy/unreadable snapshot locator as an absent consuming source.
func LiveApplyFilesContext(ctx context.Context, source, container, workspace string) ([]LiveFile, error) {
	return liveFiles(ctx, source, func(f File) bool { return f.Container == container && f.Workspace == workspace }, true)
}

func liveFiles(ctx context.Context, source string, keep func(File) bool, strict bool) ([]LiveFile, error) {
	if ctx == nil {
		return nil, errors.New("scope discovery requires a context")
	}
	if source == "" || strings.ContainsAny(source, "/\\.") {
		return nil, errors.New("scope file: bad source")
	}
	var out []LiveFile
	err := brokerlock.WithTransactionContext(ctx, paths.BrokerSourceDir(source), func() error {
		dir := filepath.Dir(paths.BrokerScopeFile(source, "x"))
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			if !e.Type().IsRegular() {
				if strict {
					return policyFailure("unclassified launch scope entry")
				}
				continue
			}
			p := filepath.Join(dir, e.Name())
			f, err := ReadFile(p)
			if strict && err != nil {
				return err
			}
			if err != nil || f.Source != source || !keep(f) {
				continue
			}
			if !processAlive(f.PID) || !processAlive(f.BrokerPID) {
				continue
			}
			out = append(out, LiveFile{Path: p, File: f})
		}
		return nil
	})
	return out, err
}

// UnreadableScopeError is a scope file that may be this jail's and could not be read, as
// distinct from scope discovery itself failing.
type UnreadableScopeError struct{ Err error }

func (e *UnreadableScopeError) Error() string { return e.Err.Error() }
func (e *UnreadableScopeError) Unwrap() error { return e.Err }

// ReadLiveScopesLocked is LiveFiles for a caller that ALREADY holds source's transaction
// lock: it acquires nothing. Unlike LiveFiles it does not silently drop a scope file it cannot
// read: the files it could read are returned together with an error naming the first one it
// could not (an *UnreadableScopeError), unless that file's own container and workspace say it
// belongs to another jail. Any other error is discovery failing, with no files.
func ReadLiveScopesLocked(source, container, workspace string) ([]LiveFile, error) {
	if source == "" || strings.ContainsAny(source, "/\\.") {
		return nil, errors.New("scope file: bad source")
	}
	dir := filepath.Dir(paths.BrokerScopeFile(source, "x"))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []LiveFile
	var unread error
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		var f File
		var err error
		if !e.Type().IsRegular() {
			err = fmt.Errorf("scope file %s is not a regular file", p)
		} else {
			f, err = ReadFile(p)
		}
		if err != nil {
			if unread == nil && !belongsElsewhere(p, container, workspace) {
				unread = &UnreadableScopeError{err}
			}
			continue
		}
		if f.Source != source || f.Container != container || f.Workspace != workspace ||
			!processAlive(f.PID) || !processAlive(f.BrokerPID) {
			continue
		}
		out = append(out, LiveFile{Path: p, File: f})
	}
	return out, unread
}

// belongsElsewhere reports whether a scope file that failed to read still says, legibly, that
// it is another jail's. A file that says nothing legible may be this jail's.
func belongsElsewhere(path, container, workspace string) bool {
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	data, err := readCapped(path, 1<<20)
	if err != nil {
		return false
	}
	var id struct{ Container, Workspace string }
	if json.Unmarshal(data, &id) != nil || id.Container == "" || id.Workspace == "" {
		return false
	}
	return id.Container != container || id.Workspace != workspace
}

// processAlive is kill(pid, 0) answering anything but ESRCH: a process this user may not
// signal still exists.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// ReplaceRepos rewrites the Repos of the scope file at path and nothing else, under the
// source's transaction. It refuses a path that is not expect's launch path, a symlink, an
// entry the file's form rejects (ValidPattern, or ValidRemoteURL for FormRemoteURL), and a file
// whose identity differs from expect.
func ReplaceRepos(path string, expect File, repos []string) error {
	return ReplaceReposContext(context.Background(), path, expect, repos)
}

// ReplaceReposContext is ReplaceRepos with context-bounded source lock acquisition. The file's
// grants are left as they are.
func ReplaceReposContext(ctx context.Context, path string, expect File, repos []string) error {
	return replaceScope(ctx, path, expect, repos, nil, false, nil, nil, false, false, nil)
}

// ReplaceScopeContext is ReplaceReposContext that also replaces the file's grants
// (docs/reference/git-broker.md ID-10): `yolo config apply` hands a running broker the
// repositories and the grants its gate approved together. A grant ValidGrant refuses is refused
// with the file left as it was.
func ReplaceScopeContext(ctx context.Context, path string, expect File, repos []string, grants []Grant) error {
	return replaceScope(ctx, path, expect, repos, grants, true, nil, nil, false, false, nil)
}

// ReplaceAccessScopeContext is ReplaceScopeContext that also replaces the file's approved remote
// names, in the same source transaction. Live apply uses it so a newly approved remote reaches a
// running broker; the remote names are kept only where they still name a repository in repos.
func ReplaceAccessScopeContext(ctx context.Context, path string, expect File, repos []string, grants []Grant, remotes []ApprovedRemote) error {
	return replaceScope(ctx, path, expect, repos, grants, true, nil, nil, false, true, remotes)
}

// ReplaceAccessScopeRootsContext is ReplaceScopeRootsContext plus the gate's approved remote-name
// carrier. The roots, grants, repositories and remotes are committed under one source transaction.
func ReplaceAccessScopeRootsContext(ctx context.Context, path string, expect File, repos, defaultReadOnlyRoots []string, grants []Grant, remotes []ApprovedRemote) error {
	return replaceScope(ctx, path, expect, repos, grants, true, nil, defaultReadOnlyRoots, true, true, remotes)
}

// ReplaceScopeCheckedContext runs the apply's delivered-ask precheck under the
// existing source transaction, immediately before any legacy source write.
func ReplaceScopeCheckedContext(ctx context.Context, path string, expect File, repos []string, grants []Grant, precheck func(File) error) error {
	return replaceScope(ctx, path, expect, repos, grants, true, precheck, nil, false, false, nil)
}

// ReplaceScopeRootsContext is ReplaceScopeContext that also replaces the file's default
// read-only roots, atomically with Repos and grants under the source transaction. Empty
// defaults clear them. The composed result is validated (validateDefaultReadOnlyRoots) before
// the write, so a default never shadows or duplicates a workspace root.
func ReplaceScopeRootsContext(ctx context.Context, path string, expect File, repos, defaultReadOnlyRoots []string, grants []Grant) error {
	return replaceScope(ctx, path, expect, repos, grants, true, nil, defaultReadOnlyRoots, true, false, nil)
}

// ReplaceScopeRootsCheckedContext is ReplaceScopeRootsContext with the delivered-ask precheck
// run under the same source transaction, before any write.
func ReplaceScopeRootsCheckedContext(ctx context.Context, path string, expect File, repos, defaultReadOnlyRoots []string, grants []Grant, precheck func(File) error) error {
	return replaceScope(ctx, path, expect, repos, grants, true, precheck, defaultReadOnlyRoots, true, false, nil)
}

// ReplaceAccessScopeRootsCheckedContext preserves the delivered-ask precheck while committing
// approved remotes with the rest of a legacy access scope replacement.
func ReplaceAccessScopeRootsCheckedContext(ctx context.Context, path string, expect File, repos, defaultReadOnlyRoots []string, grants []Grant, remotes []ApprovedRemote, precheck func(File) error) error {
	return replaceScope(ctx, path, expect, repos, grants, true, precheck, defaultReadOnlyRoots, true, true, remotes)
}

func replaceScope(ctx context.Context, path string, expect File, repos []string, grants []Grant, setGrants bool, precheck func(File) error, defaultReadOnlyRoots []string, setDefaults bool, setRemotes bool, remotes []ApprovedRemote) error {
	if ctx == nil {
		return errors.New("scope replacement requires a context")
	}
	if expect.Source == "" || expect.LaunchID == "" || strings.ContainsAny(expect.Source+expect.LaunchID, "/\\.") {
		return errors.New("scope file: bad source or launch id")
	}
	if path != paths.BrokerScopeFile(expect.Source, expect.LaunchID) {
		return errors.New("scope path is not the host launch path")
	}
	// The entries are checked against the form of the file as read under the lock, never the
	// caller's idea of it: the file is what its broker will read them as.
	checkEntries := func(form string) error {
		for _, r := range repos {
			if validEntry(form, r) {
				continue
			}
			if form == FormCallRoot {
				return errors.New("a project name in the scope is not valid, so nothing changed. This is a bug in the pack: report it to the pack's author")
			}
			if form == FormRemoteURL {
				return errors.New("scope file: an entry is not a remote URL the remote-url scope can hold " +
					"(empty, with a space or control character, or carrying a credential)")
			}
			return fmt.Errorf("scope file: %q is not an OWNER/REPO or a whole-segment wildcard", r)
		}
		return nil
	}
	if setGrants {
		if err := checkGrants(grants); err != nil {
			return err
		}
	}
	return brokerlock.WithTransactionContext(ctx, paths.BrokerSourceDir(expect.Source), func() error {
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return errors.New("scope file is not a regular file")
		}
		f, err := ReadFile(path)
		if err != nil {
			return err
		}
		if f.Source != expect.Source || f.LaunchID != expect.LaunchID || f.Container != expect.Container ||
			f.Workspace != expect.Workspace || f.PID != expect.PID {
			return errors.New("this scope was approved for a different jail from the one running, so nothing changed. Restart the jail")
		}
		if f.Form != "" && f.Form != FormRemoteURL && f.Form != FormCallRoot {
			return errors.New("the scope file for this jail is in a form this yolo does not know, so nothing changed." +
				" This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
		}
		if err := checkEntries(f.Form); err != nil {
			return err
		}
		if f.PolicySnapshot != nil {
			return policyFailure("legacy roots/grants replacement cannot replace complete snapshot authority")
		}
		if precheck != nil {
			if err := precheck(f); err != nil {
				return err
			}
		}
		f.Repos = append([]string{}, repos...)
		if setDefaults {
			f.DefaultReadOnlyRoots = nil
			if len(defaultReadOnlyRoots) > 0 {
				f.DefaultReadOnlyRoots = append([]string{}, defaultReadOnlyRoots...)
			}
			if err := validateDefaultReadOnlyRoots(f); err != nil {
				return err
			}
		}
		f.ApprovedRemotes = remotesWithin(f.Form, f.ApprovedRemotes, f.Repos)
		if setRemotes {
			f.ApprovedRemotes = remotesWithin(f.Form, remotes, f.Repos)
		}
		if setGrants {
			f.Grants = append([]Grant(nil), grants...)
		}
		got, err := write(f)
		if err != nil {
			return err
		}
		if got != path {
			return errors.New("scope path is not its host launch path")
		}
		return nil
	})
}
