package configedit

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"golang.org/x/sys/unix"
)

type ApplyOptions struct {
	DryRun bool
	// HeldParentLock borrows a live WithDirectoryLock token only when the physical target
	// parent has that same inode. Apply never unlocks or closes a borrowed lock.
	HeldParentLock *DirectoryLock
	// Target binds an effective edit to its caller-declared reader scope and format.
	Target config.ExplicitEditTarget
	// OnValidated receives detached diagnostics from the validated planned graph. It is
	// observational only; its result cannot authorize or alter the transaction.
	OnValidated func(config.ValidatedExplicitEditResult)
	// ExpectedBytes, when non-nil, refuses to apply over a preimage that changed since planning.
	ExpectedBytes []byte
	// Verify compares caller-defined effective meaning after the write. An error restores the
	// exact preimage while the same physical-target lock is held. Dry runs and semantic
	// no-ops skip this callback.
	Verify func(before, after []byte) error
	// Then are further mutations planned over the first one's result, in order, and written with
	// it as ONE validated write: an edit that is only valid whole (a renamed key and every
	// reference to it) never lands half done. Their paths are authored paths, used as given.
	Then []Mutation

	validateTarget func(physical string, before, planned []byte) error
	verifyTarget   func(physical string, before, after []byte) error

	// onProspective* fields are package-local creation race-test seams.
	onProspectivePublished     func()
	onProspectiveBeforePublish func()
	onProspectiveLocked        func()
}

// Apply serializes edits on the held parent directory of the symlink-resolved target, re-reads
// under that lock, and atomically replaces only the named physical file. Dry runs and semantic
// no-ops never write. Every writer of a config file (this, creation, `yolo config migrate`) takes
// that directory lock first, so it is the one lock: no lock file is made beside the config, where
// it would litter the user's work tree and a planted symlink could redirect it (RC-D34).
func Apply(path string, format configdoc.Format, mutation Mutation, options ApplyOptions) (*Plan, error) {
	return applyWithOps(path, format, mutation, options, systemFileOps)
}

type fileOps struct {
	ReadFile    func(string) ([]byte, error)
	Stat        func(string) (os.FileInfo, error)
	WriteAtomic func(string, []byte, os.FileMode) error
}

var systemFileOps = fileOps{ReadFile: os.ReadFile, Stat: os.Stat, WriteAtomic: writeAtomic}

// lockParentDirectory serializes same-parent transactions without a pathname lock artifact.
func lockParentDirectory(parent *os.File) error {
	return unix.Flock(int(parent.Fd()), unix.LOCK_EX)
}

func unlockParentDirectory(parent *os.File) {
	_ = unix.Flock(int(parent.Fd()), unix.LOCK_UN)
}

func verifyParentDirectory(parent *os.File, parentPath string) error {
	fdInfo, err := parent.Stat()
	if err != nil {
		return fmt.Errorf("yolo could not check the folder that holds the config: %w", err)
	}
	pathInfo, err := os.Stat(parentPath)
	if err != nil || !pathInfo.IsDir() || !os.SameFile(fdInfo, pathInfo) {
		return fmt.Errorf("The folder %s changed while yolo waited for its lock. Keep it as it is and run the command again", parentPath)
	}
	return nil
}

func applyWithOps(path string, format configdoc.Format, mutation Mutation, options ApplyOptions, ops fileOps) (*Plan, error) {
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fmt.Errorf("yolo could not find %s: %w", path, err)
	}
	physical, err = filepath.Abs(physical)
	if err != nil {
		return nil, fmt.Errorf("yolo could not find %s: %w", path, err)
	}
	parentPath := filepath.Dir(physical)
	parent, release, err := openLockedParentDirectory(parentPath, options.HeldParentLock)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := verifyParentDirectory(parent, parentPath); err != nil {
		return nil, err
	}
	before, err := ops.ReadFile(physical)
	if err != nil {
		return nil, fmt.Errorf("yolo could not read %s: %w", physical, err)
	}
	if options.ExpectedBytes != nil && !bytes.Equal(before, options.ExpectedBytes) {
		return nil, fmt.Errorf("%s changed since yolo planned the edit. Run the command again", physical)
	}
	plan, err := PlanEdit(before, format, mutation)
	if err != nil {
		return nil, fmt.Errorf("yolo could not plan this edit: %w", err)
	}
	for _, next := range options.Then {
		more, err := PlanEdit(plan.Updated, format, next)
		if err != nil {
			return nil, fmt.Errorf("yolo could not plan this edit: %w", err)
		}
		plan = joinedPlan(before, more)
	}
	if options.validateTarget != nil {
		if err := options.validateTarget(physical, before, plan.Updated); err != nil {
			return nil, fmt.Errorf("yolo wrote nothing, because the edit would leave a config that yolo refuses: %w", err)
		}
	}
	if options.DryRun || plan.Noop {
		return plan, nil
	}
	info, err := ops.Stat(physical)
	if err != nil {
		return nil, fmt.Errorf("yolo could not check %s: %w", physical, err)
	}
	mode := info.Mode().Perm()
	if err := ops.WriteAtomic(physical, plan.Updated, mode); err != nil {
		return nil, fmt.Errorf("yolo could not write %s: %w", physical, err)
	}
	actual, readErr := ops.ReadFile(physical)
	if readErr != nil {
		return nil, restoreFailure(physical, before, fmt.Errorf("yolo could not read the file back after writing it: %w", readErr), ops, mode)
	}
	parsed, parseErr := configdoc.Parse(actual, format)
	if parseErr != nil {
		return nil, restoreFailure(physical, before, fmt.Errorf("the file yolo wrote does not parse: %w. This is a bug in yolo, so report it", parseErr), ops, mode)
	}
	if !semanticEqual(parsed.Values, plan.Expected) {
		return nil, restoreFailure(physical, before, fmt.Errorf("the file yolo wrote does not hold the expected values (expected %s; got %s). This is a bug in yolo, so report it", describe(plan.Expected), describe(parsed.Values)), ops, mode)
	}
	if options.verifyTarget != nil {
		if err := options.verifyTarget(physical, before, actual); err != nil {
			return nil, restoreFailure(physical, before, fmt.Errorf("the edited config failed verification (before: %s; after: %s): %w", describe(before), describe(actual), err), ops, mode)
		}
	}
	if options.Verify != nil {
		if err := options.Verify(before, actual); err != nil {
			return nil, restoreFailure(physical, before, fmt.Errorf("the edited config failed verification (before: %s; after: %s): %w", describe(before), describe(actual), err), ops, mode)
		}
	}
	return plan, nil
}

// joinedPlan is a chain of plans as one plan over before: last's result, with a single hunk
// spanning every changed byte (the chain's own hunks are offsets into intermediate documents).
func joinedPlan(before []byte, last *Plan) *Plan {
	after := last.Updated
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before)-prefix && suffix < len(after)-prefix &&
		before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	out := &Plan{Format: last.Format, Original: append([]byte(nil), before...), Updated: last.Updated,
		Expected: last.Expected, Noop: bytes.Equal(before, after)}
	if !out.Noop {
		out.Hunks = []Hunk{{Start: prefix, End: len(before) - suffix,
			Before: append([]byte(nil), before[prefix:len(before)-suffix]...),
			After:  append([]byte(nil), after[prefix:len(after)-suffix]...)}}
	}
	return out
}

func restoreFailure(path string, before []byte, cause error, ops fileOps, mode os.FileMode) error {
	if err := ops.WriteAtomic(path, before, mode); err != nil {
		return fmt.Errorf("%w. yolo could not put the original file back either: %v", cause, err)
	}
	return fmt.Errorf("%w. yolo put the original file back", cause)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".edit-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func describe(v any) string {
	if b, ok := v.([]byte); ok {
		return strings.TrimSpace(string(b))
	}
	if text, err := jsonx.DumpsCompact(v); err == nil {
		return text
	}
	return fmt.Sprintf("%#v", v)
}
