package entrypoint

import (
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// EligibleSourcePrograms maps each bin this jail's selected packs build from source to the owner pack
// that supplies its launcher (sourceOwner). Only these bins may take a dev override. Within one pack
// list, the first pack to declare a bin owns it, as GenerateAgentLaunchers claims names. It does not
// look at launcher files on disk.
func EligibleSourcePrograms(e *Env) (map[string]string, error) {
	packs, err := LoadJailPacks(e)
	if err != nil {
		return nil, err
	}
	eligible := map[string]string{}
	for _, p := range packs {
		if p == nil {
			continue
		}
		installs, _ := p.HonoredInstalls()
		for i := range installs {
			inst := &installs[i]
			if inst.Kind != packdecl.InstallKindSource || !packdecl.ValidBinName(inst.Bin) {
				continue
			}
			if _, taken := eligible[inst.Bin]; taken {
				continue
			}
			eligible[inst.Bin] = sourceOwner(inst, ForkDelivery{Pack: p.Name})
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
