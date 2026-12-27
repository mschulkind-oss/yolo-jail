package run

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// launchCaptureBuildStatuses resolves the host launch's fork and patched/captured-extension
// build statuses from the launch's own deliveries (o.forkDelivered, o.treeDelivered) and
// check records, for persisting to <workspace>/.yolo/capture-builds.json and surfacing in
// the YOLO Environment briefing.
func (o *Options) launchCaptureBuildStatuses() []jailcontent.CaptureBuildStatus {
	if config.InJail() || o.Sealed || (len(o.forkPinned) == 0 && len(o.patchedTrees) == 0) {
		return nil
	}
	var handedForks map[string]HandedFork
	if o.packTree != "" {
		handedForks, _ = readHandedForks(o.packTree)
	}
	store := patchedPacksStore()
	out := make([]jailcontent.CaptureBuildStatus, 0, len(o.forkPinned)+len(o.patchedTrees))

	for _, pin := range o.forkPinned {
		f := pin.Fork
		if f.IsPackTree() {
			continue
		}
		st := jailcontent.CaptureBuildStatus{
			Key:    f.Key(),
			Pack:   f.Pack,
			Name:   f.Bin,
			Source: f.Source,
		}
		d := o.forkDelivered[f.Bin]
		if !f.Patched() {
			st.Kind = "fork"
			st.RequestedSHA = pin.Commit
			if pin.Ref != "" && pin.Ref != pin.Commit {
				st.RequestedLabel = pin.Ref + " (" + shortCommitSHA(pin.Commit) + ")"
			} else if pin.Commit != "" {
				st.RequestedLabel = shortCommitSHA(pin.Commit)
			}
			if d.Key != "" {
				st.ActiveSHA = pin.Commit
				st.ActiveLabel = shortCommitSHA(pin.Commit)
				st.Status = "current"
			} else {
				st.Status = "not-built"
				if d.Reason != "" {
					st.BuildLogSummary = d.Reason
				} else if pin.Reason != "" {
					st.BuildLogSummary = pin.Reason
				}
			}
			st.BuildLog = findCaptureBuildLog(f.Key(), d.PatchFailure, o.Workspace)
			if st.BuildLog != "" && st.BuildLogSummary == "" {
				st.BuildLogSummary = lastCaptureBuildLogLine(st.BuildLog)
			}
			out = append(out, st)
			continue
		}

		st.Kind = "patched-fork"
		series, serr := f.ReadSeries()
		var rec *packsrc.CheckRecord
		var rerr error
		if store != nil {
			rec, rerr = LoadPatchedRecord(store, f, series)
		}
		var in packsrc.CheckInputs
		var recipe string
		if serr == nil {
			in, _, _, _ = f.CheckWant(series).Inputs()
			recipe = packdecl.ForkSourceRecipe(f.Source, f.Build, f.Produces, f.Inputs)
			if series.Replays() {
				recipe = packdecl.ForkSourcePatchedRecipe(f.Source, f.Build, f.Produces, series.Digest, f.Inputs)
			}
		}
		st.RequestedSHA, st.RequestedLabel = requestedFromRecord(f, rec, in, series, serr, d.PatchFailure)
		st.BuildLog = findCaptureBuildLog(f.Key(), d.PatchFailure, o.Workspace)

		subj := patchrecovery.Subject{Key: f.Key(), Pack: f.Pack, Name: f.Bin}
		skipPatches := patchrecovery.Read(o.Getenv, patchrecovery.SkipPatchesEnv).Covers(subj)
		useCachedGood := slices.Contains(o.cachedGoodForks, f.Key()) ||
			patchrecovery.Read(o.Getenv, patchrecovery.UseCachedGoodEnv).Covers(subj)
		allowPatchFail := patchrecovery.Read(o.Getenv, patchrecovery.AllowPatchFailuresEnv).Covers(subj)
		allowOlder := patchrecovery.Read(o.Getenv, patchrecovery.AllowOlderUpstreamEnv).Covers(subj)

		if d.Key != "" {
			if hf, ok := handedForks[f.Bin]; ok && hf.Commit != "" {
				st.ActiveSHA = hf.Commit
				st.ActiveLabel = WithPatches(goodLabelOf(hf.Commit, hf.Tag), hf.Patches)
			} else if rec != nil && rec.Good != nil {
				st.ActiveSHA = rec.Good.Commit
				st.ActiveLabel = GoodBuildLabel(rec.Good)
			}
		}

		switch {
		case skipPatches:
			st.Status = "skipped"
			st.Hatch = patchrecovery.SkipPatchesEnv
			st.BuildLogSummary = "patches skipped via " + patchrecovery.SkipPatchesEnv
		case serr != nil:
			st.Status = "failed"
			st.BuildLogSummary = serr.Error()
		case useCachedGood && d.Key != "":
			st.Status = "cached-good"
			st.Hatch = patchrecovery.UseCachedGoodEnv
			if d.PatchFailure != nil {
				st.BuildLogSummary = d.PatchFailure.Error()
			} else {
				st.BuildLogSummary = "using prior cached good build via " + patchrecovery.UseCachedGoodEnv
			}
		case d.PatchFailure != nil && d.Key != "" && allowPatchFail:
			st.Status = "cached-good"
			st.Hatch = patchrecovery.AllowPatchFailuresEnv
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.PatchFailure != nil && d.Key != "" && allowOlder:
			st.Status = "cached-good"
			st.Hatch = patchrecovery.AllowOlderUpstreamEnv
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.PatchFailure != nil && d.Key == "":
			st.Status = "failed"
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.PatchFailure != nil && d.Key != "":
			st.Status = "cached-good"
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.Key == "":
			if rerr != nil && !errors.Is(rerr, packsrc.ErrNoCheckRecord) {
				st.Status = "failed"
				st.BuildLogSummary = rerr.Error()
			} else if d.Reason != "" {
				st.Status = "failed"
				st.BuildLogSummary = d.Reason
			} else {
				st.Status = "not-built"
				st.BuildLogSummary = "no build on this machine yet"
			}
		case PatchedForkHold(f) != "":
			st.Status = "held"
			st.BuildLogSummary = PatchedForkHold(f)
		case rec != nil && serr == nil && rec.WalkBackHolds(in, series.Digest) != nil:
			st.Status = "held"
			st.BuildLogSummary = rec.WalkBackHolds(in, series.Digest).Line()
		case rec != nil && rec.Check != nil && rec.Check.FetchErr != "":
			st.Status = "held"
			st.BuildLogSummary = "upstream unreachable: " + rec.Check.FetchErr
		case rec != nil && rec.Good != nil && serr == nil && (rec.Good.Series != series.Digest || (recipe != "" && rec.Good.Recipe != recipe)):
			st.Status = "not-built"
			st.BuildLogSummary = "good build predates current series or recipe"
		case st.RequestedSHA != "" && st.ActiveSHA != "" && st.RequestedSHA != st.ActiveSHA:
			st.Status = "held"
		default:
			st.Status = "current"
		}
		if st.BuildLog != "" && st.BuildLogSummary == "" {
			st.BuildLogSummary = lastCaptureBuildLogLine(st.BuildLog)
		}
		out = append(out, st)
	}

	for _, f := range o.patchedTrees {
		st := jailcontent.CaptureBuildStatus{
			Key:    f.Key(),
			Pack:   f.Pack,
			Name:   f.Bin,
			Source: f.Source,
		}
		if f.Unmodified() {
			st.Kind = "captured-extension"
		} else {
			st.Kind = "patched-extension"
		}
		d := o.treeDelivered[f.Key()]
		series, serr := f.ReadSeries()
		var rec *packsrc.CheckRecord
		var rerr error
		if store != nil {
			rec, rerr = LoadPatchedRecord(store, f, series)
		}
		var in packsrc.CheckInputs
		if serr == nil {
			in, _, _, _ = f.CheckWant(series).Inputs()
		}
		st.RequestedSHA, st.RequestedLabel = requestedFromRecord(f, rec, in, series, serr, d.PatchFailure)
		st.BuildLog = findCaptureBuildLog(f.Key(), d.PatchFailure, o.Workspace)

		subj := TreeSubject(f)
		useCachedGood := slices.Contains(o.cachedGoodTrees, f.Key()) ||
			patchrecovery.Read(o.Getenv, patchrecovery.UseCachedGoodEnv).Covers(subj)
		allowPatchFail := !f.Unmodified() && patchrecovery.Read(o.Getenv, patchrecovery.AllowPatchFailuresEnv).Covers(subj)
		allowOlder := !f.Unmodified() && patchrecovery.Read(o.Getenv, patchrecovery.AllowOlderUpstreamEnv).Covers(subj)

		if d.Dir != "" {
			st.ActiveSHA = d.Commit
			st.ActiveLabel = d.label()
			if st.ActiveLabel == "" && d.Commit != "" {
				st.ActiveLabel = shortCommitSHA(d.Commit)
			}
		}

		switch {
		case d.Skipped:
			st.Status = "skipped"
			st.Hatch = patchrecovery.SkipExtensionsEnv
			st.BuildLogSummary = d.Reason
			if st.BuildLogSummary == "" {
				st.BuildLogSummary = "extension skipped via " + patchrecovery.SkipExtensionsEnv
			}
		case serr != nil:
			st.Status = "failed"
			st.BuildLogSummary = serr.Error()
		case useCachedGood && d.Dir != "":
			st.Status = "cached-good"
			st.Hatch = patchrecovery.UseCachedGoodEnv
			if d.PatchFailure != nil {
				st.BuildLogSummary = d.PatchFailure.Error()
			} else {
				st.BuildLogSummary = "using prior cached good build via " + patchrecovery.UseCachedGoodEnv
			}
		case d.PatchFailure != nil && d.Dir != "" && allowPatchFail:
			st.Status = "cached-good"
			st.Hatch = patchrecovery.AllowPatchFailuresEnv
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.PatchFailure != nil && d.Dir != "" && allowOlder:
			st.Status = "cached-good"
			st.Hatch = patchrecovery.AllowOlderUpstreamEnv
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.PatchFailure != nil && d.Dir == "":
			if f.Unmodified() && f.Fallback != "" {
				st.Status = "fallback"
				st.Fallback = f.Fallback
			} else {
				st.Status = "failed"
			}
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.PatchFailure != nil && d.Dir != "":
			st.Status = "cached-good"
			st.BuildLogSummary = d.PatchFailure.Error()
		case d.Dir == "":
			if f.Unmodified() && f.Fallback != "" {
				st.Status = "fallback"
				st.Fallback = f.Fallback
				st.BuildLogSummary = d.Reason
				if st.BuildLogSummary == "" {
					st.BuildLogSummary = "no built tree; fallback to " + f.Fallback
				}
			} else if rerr != nil && !errors.Is(rerr, packsrc.ErrNoCheckRecord) && d.Reason == "" {
				st.Status = "failed"
				st.BuildLogSummary = rerr.Error()
			} else if d.Reason != "" {
				st.Status = "failed"
				st.BuildLogSummary = d.Reason
			} else {
				st.Status = "not-built"
				st.BuildLogSummary = "no build on this machine yet"
			}
		case PatchedForkHold(f) != "":
			st.Status = "held"
			st.BuildLogSummary = PatchedForkHold(f)
		case rec != nil && serr == nil && rec.WalkBackHolds(in, series.Digest) != nil:
			st.Status = "held"
			st.BuildLogSummary = rec.WalkBackHolds(in, series.Digest).Line()
		case rec != nil && rec.Check != nil && rec.Check.FetchErr != "":
			st.Status = "held"
			st.BuildLogSummary = "upstream unreachable: " + rec.Check.FetchErr
		case st.RequestedSHA != "" && st.ActiveSHA != "" && st.RequestedSHA != st.ActiveSHA:
			st.Status = "held"
		default:
			st.Status = "current"
		}
		if st.BuildLog != "" && st.BuildLogSummary == "" {
			st.BuildLogSummary = lastCaptureBuildLogLine(st.BuildLog)
		}
		out = append(out, st)
	}
	return out
}

func requestedFromRecord(f packload.Fork, rec *packsrc.CheckRecord, in packsrc.CheckInputs, series *packsrc.Series, serr error, pf *packsrc.PatchFailure) (sha, label string) {
	if rec != nil && serr == nil && rec.Answers(in) && rec.Check != nil {
		switch {
		case len(rec.Check.List) > 0:
			sha = rec.Check.List[0].Commit
			label = rec.Check.List[0].Label()
		case rec.Check.Tip != "":
			sha = rec.Check.Tip
			label = shortCommitSHA(rec.Check.Tip)
		case rec.Good == nil && rec.Check.BaseOnBranch && series != nil && series.Base != "":
			sha = series.Base
			label = shortCommitSHA(series.Base)
		}
	}
	if sha == "" && pf != nil && pf.Target.Commit != "" {
		sha = pf.Target.Commit
		label = pf.Target.Label()
	}
	if sha == "" {
		if a, err := packsrc.Parse(f.Source); err == nil && isHexCommitID(a.Ref) {
			sha = a.Ref
			label = shortCommitSHA(a.Ref)
		}
	}
	return sha, label
}

func isHexCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func shortCommitSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func findCaptureBuildLog(key string, pf *packsrc.PatchFailure, workspace string) string {
	if pf != nil && pf.Log != "" {
		return pf.Log
	}
	if workspace != "" {
		if p := paths.FindWorkspaceLog(workspace, paths.BuildLogName(key)); p != "" {
			return p
		}
	}
	return ""
}

func lastCaptureBuildLogLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() || fi.Size() == 0 {
		return ""
	}
	const maxTail = 4096
	size := fi.Size()
	if size > maxTail {
		if _, err := f.Seek(size-maxTail, io.SeekStart); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTail))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			line = packsrc.PrintableFailureText(line)
			if len(line) > 200 {
				line = line[:200] + "..."
			}
			return line
		}
	}
	return ""
}
