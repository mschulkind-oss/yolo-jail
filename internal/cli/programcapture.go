package cli

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// captureAdmissionSnapshot reads the store's state for admission control. A var so a test
// can hand admission any store state without writing gigabytes.
var captureAdmissionSnapshot = measureCaptureStore

// measureCaptureStore is the production snapshot: logical sizes with their partial/unknown
// labels, protection from obligations, pins and legacy placement, and the observed free space
// of the store's filesystem kept apart from them.
func measureCaptureStore(store *capture.Store) (storegc.Snapshot, error) {
	usage, err := store.Usage()
	if err != nil {
		return storegc.Snapshot{}, err
	}
	// Winners are the entries an identity currently selects; the rest are superseded. An
	// unreadable selection supersedes nothing (it only shortens what policy may take).
	winners := map[string]bool{}
	if selected, serr := capture.Select(store, capturerecords.Read); serr == nil {
		for _, w := range selected {
			winners[w.Key] = true
		}
	}
	sizeOf := func(t capture.TreeUsage) storegc.Size {
		if t.Unknown {
			return storegc.UnknownSize()
		}
		return storegc.Size{Bytes: t.Bytes, Known: true, Partial: t.Partial}
	}
	var snap storegc.Snapshot
	for _, e := range usage.Entries {
		entry := storegc.Entry{Key: e.Name, Kind: storegc.KindComplete, Size: sizeOf(e.TreeUsage),
			Protected: e.Protected, Pinned: e.Pinned, Reconstructible: !e.Legacy,
			LastUse: e.Use.Time, LastUseKnown: e.Use.Known, Superseded: !winners[e.Name]}
		if e.Legacy {
			entry.Kind = storegc.KindLegacy
		}
		snap.Entries = append(snap.Entries, entry)
	}
	for _, t := range usage.Staging {
		snap.Entries = append(snap.Entries, storegc.Entry{Key: t.Name, Kind: storegc.KindStaging, Size: sizeOf(t)})
	}
	snap.Metadata = sizeOf(usage.Metadata)
	snap.Free = observedFreeSpace(store.Dir)
	return snap, nil
}

// observedFreeSpace is the filesystem state under dir, or the zero (unknown) value.
func observedFreeSpace(dir string) storegc.FreeSpace {
	for d := dir; ; d = filepath.Dir(d) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(d, &st); err == nil {
			bsize := int64(st.Bsize)
			return storegc.FreeSpace{Known: true, Available: int64(st.Bavail) * bsize, Capacity: int64(st.Blocks) * bsize}
		}
		if filepath.Dir(d) == d {
			return storegc.FreeSpace{}
		}
	}
}

// admitCapture asks the store-GC admission policy whether a new capture may be produced. A
// Required build fails only when temporary capacity cannot be reserved; a Prewarm or Cache
// admission stops under protected overage. The error names the storage reason and a next
// step. An unmeasurable store refuses discretionary work and never a required build.
func admitCapture(store *capture.Store, class storegc.Class, expected storegc.Size) error {
	snap, err := captureAdmissionSnapshot(store)
	if err != nil {
		if class == storegc.Required {
			return nil
		}
		return (&storegc.Refusal{Decision: storegc.Decision{Reason: storegc.RefusalUnboundedSize,
			Message:  "the capture store could not be measured (" + err.Error() + ")",
			NextStep: "Run `yolo stores` to inspect it, then retry"}})
	}
	return storegc.New(time.Now).Admit(snap, storegc.Request{Class: class, Expected: expected}).Err()
}

// prepareProgramCapture is the ordinary admission adapter. It does no source checking,
// rendering or installation itself: the selected producer owns the sealed act, and guard
// revalidates its selected inputs at publication using the scheduler/request's guard.
// Until that producer is wired, supported launchers keep their legacy route.
func prepareProgramCapture(ctx context.Context, store *capture.Store, inputs capture.ProgramInputs,
	artifacts []string, produce func(context.Context, string) error, guard func(func() error) error) (*capture.Entry, error) {
	identity, err := inputs.Identity()
	if err != nil {
		return nil, err
	}
	if produce == nil || guard == nil {
		return nil, fmt.Errorf("yolo cannot save a copy of this program here. It installs the program the normal way when a jail starts")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lock, err := pidlock.Acquire(filepath.Join(store.Dir, "locks", "program-"+identity+".lock"), pidlock.Mode{Wait: true, Bound: 20 * time.Minute, Cancel: ctx.Done()}, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer lock.Release()
	// Always reread the winner after the keyed wait; unchanged resolved inputs do not install again.
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil {
		return nil, err
	}

	var winner *capture.Entry
	if best, ok := selected[capture.Program{Bin: inputs.Bin, Platform: inputs.Platform, Compatibility: identity}]; ok {
		winner, err = store.Resolve(best.Key)
		if err != nil {
			return nil, err
		}
		m, err := capture.ReadManifest(winner.Root)
		if err != nil {
			return nil, err
		}
		if err := validateProgramManifest(m, inputs.Platform, artifacts); err != nil {
			return nil, err
		}
	}
	var entry *capture.Entry
	err = guard(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry = winner
		return nil
	})
	if err != nil {
		return nil, err
	}
	if entry != nil {
		return entry, nil
	}
	// A new build is about to consume space: it is required, so only an unreservable
	// temporary capacity refuses it, with a storage reason and a next step.
	if err := admitCapture(store, storegc.Required, storegc.UnknownSize()); err != nil {
		return nil, err
	}
	stagingID := "program-" + identity
	staging := store.StagingDir(stagingID)
	cname := stagingJailName(staging)
	if captureWorkspaceArtifactsExist(staging, cname) {
		release, safe := forkBuildWorkspaceReclaimable(staging, cname)
		if !safe {
			return nil, forkBuildRetained{msg: "program capture workspace is not known gone — stop its owned jail, then retry preparation"}
		}
		cleanupForkBuildWorkspace(staging, cname)
		release()
	}
	staging, err = store.Stage(stagingID)
	if err != nil {
		return nil, err
	}
	// The producer's workspace remains under the store until its jail is known gone: an unknown
	// surviving runtime may still own it after cancellation. Admission reclaims it below.
	if err := produce(ctx, staging); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := writeForkBuildRunReturned(staging); err != nil {
		return nil, err
	}
	// The jail is the one the run recorded (stagingJailNameOr), not only the one predicted: the
	// known-gone proof and the reclaim below must name the same jail.
	cname = stagingJailNameOr(staging, cname)
	release, safe := forkBuildWorkspaceReclaimable(staging, cname)
	if !safe {
		return nil, forkBuildRetained{msg: "program capture jail is not known gone — wait for its teardown, then retry preparation"}
	}
	defer release()
	manifest, err := capture.ReadManifest(filepath.Join(staging, captureOutLeaf))
	if err != nil {
		return nil, err
	}
	if len(manifest.Entries) == 0 {
		return nil, fmt.Errorf("the install produced no files to save. Run the same command again with yolo -u")
	}
	if manifest.Platform != inputs.Platform {
		return nil, fmt.Errorf("the install ran on a different platform than the one requested. Run the same command again with yolo -u")
	}
	if err := validateProgramManifest(manifest, inputs.Platform, artifacts); err != nil {
		return nil, err
	}
	entry, pub, err := store.AdmitEntryWithPublication(ctx, filepath.Join(staging, captureOutLeaf), func(retained *capture.Manifest) error {
		if err := validateProgramManifest(retained, inputs.Platform, artifacts); err != nil {
			return err
		}
		if manifest.Relocatable != retained.Relocatable || !slices.Equal(sortedProgramRefs(manifest.AbsoluteRefs), sortedProgramRefs(retained.AbsoluteRefs)) {
			return fmt.Errorf("program capture: retained capture has a different relocation contract — use the supported installer route")
		}
		if !retained.Relocatable && retained.Home != manifest.Home {
			return fmt.Errorf("program capture: retained capture is tied to another home — use the supported installer route")
		}
		return nil
	}, func(commit func() error) error {
		return guard(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return commit()
		})
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = pub.Release() }()
	// Admitted: the producer workspace (staging, its jail home and tracking, its owner records)
	// is reclaimed under the known-gone proof still held above, as the fork-build path does.
	// A workspace whose jail was not known gone never reaches here: it is retained above.
	cleanupForkBuildWorkspace(staging, cname)
	receipt := entrypoint.CaptureReceipt{Bin: inputs.Bin, Declared: inputs.Declared, Key: entry.Key, Digest: capture.DigestHash(entry.Digest), Bytes: manifest.TotalBytes(), Path: entry.Root, Platform: inputs.Platform, Compatibility: identity, Time: time.Now()}
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), receipt.Line()); err != nil {
		return nil, err
	}
	return entry, nil
}

func validateProgramManifest(m *capture.Manifest, platform string, artifacts []string) error {
	if m.Platform != platform {
		return fmt.Errorf("program capture: canonical platform %q does not match %q — use the supported installer route", m.Platform, platform)
	}
	if m.RefScan != capture.RefScanFull {
		return fmt.Errorf("program capture: canonical capture lacks the full relocation scan — use the supported installer route")
	}
	return capture.ValidateArtifacts(m, artifacts)
}

func sortedProgramRefs(refs []capture.AbsoluteRef) []capture.AbsoluteRef {
	out := slices.Clone(refs)
	slices.SortFunc(out, func(a, b capture.AbsoluteRef) int {
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return cmp.Compare(a.Value, b.Value)
	})
	return out
}
