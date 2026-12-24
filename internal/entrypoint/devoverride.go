package entrypoint

// Pure planning for in-jail dev-override records (YOLO-JAIL-105, SDO-D1, D2, D5, D6). Nothing here
// touches the filesystem: callers read the record bytes and stat the target, then hand the results
// in. That keeps every decision deterministic and fuzzable.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

const (
	devOverrideRecordVersion  = 1
	devOverrideMaxRecordBytes = 64 << 10
	devOverrideRecordSuffix   = ".json"
)

// DevOverrideDir is where a setup keeps its dev-override records, beside ForkKeyDir. It is never
// under ~/.cache, which every jail on the machine shares.
func DevOverrideDir(home string) string {
	return filepath.Join(home, ".local", "state", "yolo", "dev-overrides")
}

// DevOverrideRecord is the version 1 schema of ~/.local/state/yolo/dev-overrides/<bin>.json.
type DevOverrideRecord struct {
	Version   int    `json:"version"`
	Bin       string `json:"bin"`
	OwnerPack string `json:"owner_pack"`
	Target    string `json:"target"`
	SetAt     string `json:"set_at"`
}

// ParseDevOverrideRecord decodes and validates one record read from <expectedBin>.json. Unknown
// fields and trailing data are refused, so a record means exactly what its schema says.
func ParseDevOverrideRecord(data []byte, expectedBin string) (DevOverrideRecord, error) {
	if len(data) > devOverrideMaxRecordBytes {
		return DevOverrideRecord{}, fmt.Errorf("record is %d bytes, over the %d-byte limit", len(data), devOverrideMaxRecordBytes)
	}
	var rec DevOverrideRecord
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return DevOverrideRecord{}, fmt.Errorf("invalid JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return DevOverrideRecord{}, errors.New("trailing data after the record")
	}
	if rec.Version != devOverrideRecordVersion {
		return DevOverrideRecord{}, fmt.Errorf("version must be %d, got %d", devOverrideRecordVersion, rec.Version)
	}
	if !packdecl.ValidBinName(rec.Bin) {
		return DevOverrideRecord{}, fmt.Errorf("bin %q is not a valid binary name", rec.Bin)
	}
	if rec.Bin != expectedBin {
		return DevOverrideRecord{}, fmt.Errorf("bin %q does not match the file's bin %q", rec.Bin, expectedBin)
	}
	if rec.OwnerPack == "" {
		return DevOverrideRecord{}, errors.New("owner_pack is empty")
	}
	if !filepath.IsAbs(rec.Target) || rec.Target != filepath.Clean(rec.Target) {
		return DevOverrideRecord{}, fmt.Errorf("target %q must be a clean absolute path", rec.Target)
	}
	if rec.SetAt == "" {
		return DevOverrideRecord{}, errors.New("set_at is empty")
	}
	return rec, nil
}

// ValidateDevOverrideTarget refuses a target inside generatedBinDir (~/.yolo/bin), which would
// recurse through LaunchDir() or get around BlockDir()/LiveDir(). It checks the lexical target and,
// when the caller resolved symlinks, resolvedTarget ("" when it did not). info and statErr are the
// os.Stat result for target, which follows symlinks. A missing target, a directory, and a file with
// no execute bit are all refused.
func ValidateDevOverrideTarget(target, generatedBinDir, resolvedTarget string, info fs.FileInfo, statErr error) error {
	if generatedBinDir == "" {
		return errors.New("generated bin directory is unknown")
	}
	if devOverridePathWithin(target, generatedBinDir) {
		return fmt.Errorf("target %s is inside %s", target, generatedBinDir)
	}
	if resolvedTarget != "" && devOverridePathWithin(resolvedTarget, generatedBinDir) {
		return fmt.Errorf("target %s resolves to %s, inside %s", target, resolvedTarget, generatedBinDir)
	}
	if statErr != nil {
		return fmt.Errorf("target %s: %w", target, statErr)
	}
	if info == nil {
		return fmt.Errorf("target %s has no file information", target)
	}
	if info.IsDir() {
		return fmt.Errorf("target %s is a directory", target)
	}
	if info.Mode()&0o111 == 0 {
		return fmt.Errorf("target %s is not executable", target)
	}
	return nil
}

// devOverridePathWithin reports whether path is dir or lies beneath it, comparing cleaned paths lexically.
func devOverridePathWithin(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// DevOverrideDiskEntry is one file in DevOverrideDir as the caller read it. File is the file name,
// Data its bytes, and ReadErr why it could not be read (a symlink, an oversized file, an I/O error).
type DevOverrideDiskEntry struct {
	File    string
	Data    []byte
	ReadErr error
}

// DevOverridePruneReason says why a valid record is removed at boot.
type DevOverridePruneReason string

const (
	// DevOverridePruneNotEligible: no source launcher for bin was written this boot.
	DevOverridePruneNotEligible DevOverridePruneReason = "no longer eligible"
	// DevOverridePruneOwnerChanged: a different pack now declares bin as its source-built program.
	DevOverridePruneOwnerChanged DevOverridePruneReason = "owner pack changed"
)

// DevOverridePrune is a valid record the boot removes. NewOwnerPack is empty when bin is not eligible.
type DevOverridePrune struct {
	Bin          string
	OwnerPack    string
	NewOwnerPack string
	Reason       DevOverridePruneReason
}

// DevOverrideCorrupt is a record the boot warns about and never deletes.
type DevOverrideCorrupt struct {
	File string
	Err  error
}

// DevOverrideReconcilePlan partitions the on-disk records against this boot's eligible programs.
type DevOverrideReconcilePlan struct {
	Keep    []DevOverrideRecord
	Prune   []DevOverridePrune
	Corrupt []DevOverrideCorrupt
}

// PlanDevOverrideReconcile decides, for each entry sorted by file name, whether to keep, prune, or
// warn about it. eligible maps each source-built bin to its owner pack this boot.
func PlanDevOverrideReconcile(entries []DevOverrideDiskEntry, eligible map[string]string) DevOverrideReconcilePlan {
	var plan DevOverrideReconcilePlan
	for _, entry := range sortedDevOverrideEntries(entries) {
		rec, err := devOverrideEntryRecord(entry)
		if err != nil {
			plan.Corrupt = append(plan.Corrupt, DevOverrideCorrupt{File: entry.File, Err: err})
			continue
		}
		owner, ok := eligible[rec.Bin]
		switch {
		case !ok:
			plan.Prune = append(plan.Prune, DevOverridePrune{Bin: rec.Bin, OwnerPack: rec.OwnerPack, Reason: DevOverridePruneNotEligible})
		case owner != rec.OwnerPack:
			plan.Prune = append(plan.Prune, DevOverridePrune{Bin: rec.Bin, OwnerPack: rec.OwnerPack, NewOwnerPack: owner, Reason: DevOverridePruneOwnerChanged})
		default:
			plan.Keep = append(plan.Keep, rec)
		}
	}
	return plan
}

// DevOverrideHealth is the health `yolo programs override ls` reports for one record.
type DevOverrideHealth string

const (
	DevOverrideHealthOK             DevOverrideHealth = "ok"
	DevOverrideHealthStale          DevOverrideHealth = "stale"
	DevOverrideHealthShadowedByLive DevOverrideHealth = "shadowed-by-live"
	DevOverrideHealthOwnerMismatch  DevOverrideHealth = "owner-mismatch"
	DevOverrideHealthCorrupt        DevOverrideHealth = "corrupt"
)

// TargetCheck is the ValidateDevOverrideTarget result for one record's target; nil Err means valid.
type TargetCheck struct {
	Err error
}

// DevOverrideStatus is one row of the override status table.
type DevOverrideStatus struct {
	File      string
	Bin       string
	Health    DevOverrideHealth
	OwnerPack string
	Target    string
	Detail    string
}

// PlanDevOverrideStatus classifies each entry, sorted by file name. A record is corrupt when it
// cannot be read or parsed, owner-mismatch when its owner pack is no longer the eligible one,
// shadowed-by-live when a host live upgrade for bin sits ahead on PATH, and stale when its target
// fails validation. Checks are applied in that order, and the first match wins. liveBins and
// targetChecks are keyed by bin.
func PlanDevOverrideStatus(entries []DevOverrideDiskEntry, eligible map[string]string, liveBins map[string]bool, targetChecks map[string]TargetCheck) []DevOverrideStatus {
	var rows []DevOverrideStatus
	for _, entry := range sortedDevOverrideEntries(entries) {
		rec, err := devOverrideEntryRecord(entry)
		if err != nil {
			rows = append(rows, DevOverrideStatus{
				File:   entry.File,
				Bin:    strings.TrimSuffix(entry.File, devOverrideRecordSuffix),
				Health: DevOverrideHealthCorrupt,
				Detail: err.Error(),
			})
			continue
		}
		row := DevOverrideStatus{File: entry.File, Bin: rec.Bin, OwnerPack: rec.OwnerPack, Target: rec.Target, Health: DevOverrideHealthOK}
		owner, ok := eligible[rec.Bin]
		switch {
		case !ok:
			row.Health = DevOverrideHealthOwnerMismatch
			row.Detail = "no eligible source-built program declares " + rec.Bin
		case owner != rec.OwnerPack:
			row.Health = DevOverrideHealthOwnerMismatch
			row.Detail = "owner pack is now " + owner
		case liveBins[rec.Bin]:
			row.Health = DevOverrideHealthShadowedByLive
			row.Detail = "a host live upgrade of " + rec.Bin + " shadows the launcher"
		case targetChecks[rec.Bin].Err != nil:
			row.Health = DevOverrideHealthStale
			row.Detail = targetChecks[rec.Bin].Err.Error()
		}
		rows = append(rows, row)
	}
	return rows
}

func sortedDevOverrideEntries(entries []DevOverrideDiskEntry) []DevOverrideDiskEntry {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b DevOverrideDiskEntry) int { return strings.Compare(a.File, b.File) })
	return sorted
}

// devOverrideEntryRecord parses one disk entry. A file that is not <bin>.json is corrupt.
func devOverrideEntryRecord(entry DevOverrideDiskEntry) (DevOverrideRecord, error) {
	if entry.ReadErr != nil {
		return DevOverrideRecord{}, entry.ReadErr
	}
	bin, ok := strings.CutSuffix(entry.File, devOverrideRecordSuffix)
	if !ok {
		return DevOverrideRecord{}, fmt.Errorf("%s is not a <bin>.json record", entry.File)
	}
	return ParseDevOverrideRecord(entry.Data, bin)
}
