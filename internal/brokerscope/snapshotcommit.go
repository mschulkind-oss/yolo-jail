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
		if f.PolicySnapshot == nil {
			return policyFailure("scope file carries no policy snapshot to replace")
		}
		p, err := build(f)
		if err != nil {
			return err
		}
		ref, err := PreparePolicyLocked(f, p)
		if err != nil {
			return err
		}
		f.PolicySnapshot, f.Repos, f.DefaultReadOnlyRoots = ref, policyRoots(p), slices.Clone(p.DefaultReadOnlyRoots)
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
