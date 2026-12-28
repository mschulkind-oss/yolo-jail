package brokerscope

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ReplacePolicyContext is the atomic apply of a complete policy snapshot to a running
// snapshot launch: under the source transaction it re-reads the live scope file, lets
// build prove the launch consumes snapshots and produce the replacement from the file as
// read under the lock, prepares the immutable sidecar (PreparePolicyLocked, which is not
// authority), and commits the sidecar locator and the mirrored roots in the one scope
// write. Nothing is written when build or preparation fails; the old snapshot then stays
// the only authority.
func ReplacePolicyContext(ctx context.Context, path string, expect File, build func(File) (PolicySnapshot, error)) error {
	return commitPolicy(ctx, path, expect, build, true, false, nil)
}

// ReplaceAccessPolicyContext replaces a snapshot while also committing the gate's approved remote
// names with the mirrored policy roots. This keeps live briefing facts aligned with snapshot scopes.
func ReplaceAccessPolicyContext(ctx context.Context, path string, expect File, remotes []ApprovedRemote, build func(File) (PolicySnapshot, error)) error {
	return commitPolicy(ctx, path, expect, build, true, true, remotes)
}

// CommitFirstPolicy gives a launch's scope file its first policy snapshot, sequence 1, in the
// same locked way: build returns the complete snapshot with Sequence 1, and the sidecar and the
// mirrored roots commit in one scope write. It refuses a scope file that already carries a
// snapshot, so a jail launched without one (or a snapshot that a replacement owns) is never
// first-committed over. Nothing is written when build or preparation fails.
func CommitFirstPolicy(ctx context.Context, path string, expect File, build func(File) (PolicySnapshot, error)) error {
	return commitPolicy(ctx, path, expect, build, false, false, nil)
}

// commitPolicy is the one locked commit both entry points share. replace is true for a
// replacement of an existing snapshot, false for the first commit of a file that has none.
func commitPolicy(ctx context.Context, path string, expect File, build func(File) (PolicySnapshot, error), replace bool, setRemotes bool, remotes []ApprovedRemote) error {
	if ctx == nil {
		return errors.New("policy replacement requires a context")
	}
	if expect.Source == "" || expect.LaunchID == "" || strings.ContainsAny(expect.Source+expect.LaunchID, "/\\.") {
		return errors.New("scope file: bad source or launch id")
	}
	if path != paths.BrokerScopeFile(expect.Source, expect.LaunchID) {
		return errors.New("scope path is not the host launch path")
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
		if replace && f.PolicySnapshot == nil {
			return policyFailure("scope file carries no policy snapshot to replace")
		}
		if !replace && f.PolicySnapshot != nil {
			return policyFailure("scope file already carries a policy snapshot; it is replaced, never first-committed")
		}
		p, err := build(f)
		if err != nil {
			return err
		}
		if !replace && p.Sequence != 1 {
			return policyFailure("first snapshot must arrive with sequence 1")
		}
		ref, err := PreparePolicyLocked(f, p)
		if err != nil {
			return err
		}
		f.PolicySnapshot, f.Repos, f.DefaultReadOnlyRoots = ref, policyRoots(p), slices.Clone(p.DefaultReadOnlyRoots)
		if setRemotes {
			f.ApprovedRemotes = remotesWithin(f.Form, remotes, f.Repos)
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
