package entrypoint

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// EligibleSourcePrograms maps each bin this jail's selected packs build from source to the owner pack
// that supplies its launcher (sourceOwner). Only these bins may take a dev override. It answers the
// question GenerateAgentLaunchers answers when it writes launchers, in the same order and with the same
// skips: an unusable bin name, a bin a bound private client takes, a kind with no launcher, a name the
// image or a mise tool provides, a platform the vendor does not publish for, and a name an earlier
// launcher already claimed. A bound private client and an npm, native, or brew launcher claim their name
// too, so a later source program of that name is not eligible. It does not look at launcher files on disk.
func EligibleSourcePrograms(e *Env) (map[string]string, error) {
	packs, err := LoadJailPacks(e)
	if err != nil {
		return nil, err
	}
	privateClients, err := privateClientBindings(e)
	if err != nil {
		return nil, err
	}
	probePath, miseBins := imageProbePath(e), declaredMiseBins(e)
	claimed := map[string]bool{}
	eligible := map[string]string{}
	for _, p := range packs {
		if p == nil {
			continue
		}
		installs, _ := p.HonoredInstalls()
		for i := range installs {
			inst := &installs[i]
			if !packdecl.ValidBinName(inst.Bin) {
				continue
			}
			if _, err := selectedProgramCompatibility(p, inst); err != nil {
				return nil, err
			}
			if _, bound := privateClients[inst.Bin]; bound {
				claimed[inst.Bin] = true
				continue
			}
			if launcherShadows(inst.Bin, probePath, miseBins) != "" {
				continue
			}
			if inst.UnpublishedReason(runtime.GOOS, runtime.GOARCH) != "" {
				continue
			}
			switch inst.Kind {
			case "npm", "native", packdecl.InstallKindSource, packdecl.InstallKindBrew:
			default:
				continue
			}
			if claimed[inst.Bin] {
				continue
			}
			claimed[inst.Bin] = true
			if inst.Kind == packdecl.InstallKindSource {
				eligible[inst.Bin] = sourceOwner(inst, ForkDelivery{Pack: p.Name})
			}
		}
	}
	return eligible, nil
}

// DevOverrideStatusFor is the status table `yolo programs override ls` and `yolo programs ls` print:
// every record under DevOverrideDir(e.Home), classified against this jail's eligible programs, its
// live host upgrades, and its targets.
func DevOverrideStatusFor(e *Env) ([]DevOverrideStatus, error) {
	entries, err := ReadDevOverrideEntries(e.Home)
	if err != nil {
		return nil, err
	}
	eligible, err := EligibleSourcePrograms(e)
	if err != nil {
		return nil, err
	}
	liveBins := map[string]bool{}
	targetChecks := map[string]TargetCheck{}
	for _, entry := range entries {
		rec, recErr := devOverrideEntryRecord(entry)
		if recErr != nil {
			continue
		}
		if _, statErr := os.Lstat(filepath.Join(e.LiveDir(), rec.Bin)); statErr == nil {
			liveBins[rec.Bin] = true
		}
		targetChecks[rec.Bin] = TargetCheck{Err: CheckDevOverrideTarget(e, rec.Target)}
	}
	return PlanDevOverrideStatus(entries, eligible, liveBins, targetChecks), nil
}
