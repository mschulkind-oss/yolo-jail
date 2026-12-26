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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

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

// NewDevOverrideRecord is a version 1 record naming target as bin's dev override, bound to owner,
// the pack whose source launcher reads it.
func NewDevOverrideRecord(bin, owner, target string, setAt time.Time) DevOverrideRecord {
	return DevOverrideRecord{
		Version:   devOverrideRecordVersion,
		Bin:       bin,
		OwnerPack: owner,
		Target:    target,
		SetAt:     setAt.UTC().Format(time.RFC3339),
	}
}

// Exit codes of `yolo internal dev-override-resolve`, the source launcher's contract: a valid target
// on stdout, or why there is none. Any other status, or an empty target, is corrupt to the launcher.
const (
	DevOverrideResolveValid   = 0
	DevOverrideResolveAbsent  = 10
	DevOverrideResolveStale   = 11
	DevOverrideResolveCorrupt = 12
)

// DevOverrideFile is bin's record path under home.
func DevOverrideFile(home, bin string) string {
	return filepath.Join(DevOverrideDir(home), bin+devOverrideRecordSuffix)
}

// readDevOverrideRecordFile reads one record file, refusing anything that is not a regular file of
// at most devOverrideMaxRecordBytes (a symlink is refused, never followed).
func readDevOverrideRecordFile(path string) ([]byte, error) {
	// O_NOFOLLOW makes a symlink at path fail to open (ELOOP) rather than be followed, and O_NONBLOCK keeps
	// a FIFO from hanging the open. Checking the opened descriptor, not a prior Lstat, closes the window in
	// which the path could be swapped for a link between the check and the read.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, devOverrideMaxRecordBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > devOverrideMaxRecordBytes {
		return nil, fmt.Errorf("%s is over the %d-byte limit", path, devOverrideMaxRecordBytes)
	}
	return data, nil
}

// ReadDevOverrideFile reads and validates bin's record under home. A missing record is an error that
// satisfies errors.Is(err, fs.ErrNotExist).
func ReadDevOverrideFile(home, bin string) (DevOverrideRecord, error) {
	if !packdecl.ValidBinName(bin) {
		return DevOverrideRecord{}, fmt.Errorf("bin %q is not a valid binary name", bin)
	}
	data, err := readDevOverrideRecordFile(DevOverrideFile(home, bin))
	if err != nil {
		return DevOverrideRecord{}, err
	}
	return ParseDevOverrideRecord(data, bin)
}

// ReadDevOverrideEntries reads every file in DevOverrideDir(home) as a DevOverrideDiskEntry, for the
// reconcile and the status table. A missing directory is no entries.
func ReadDevOverrideEntries(home string) ([]DevOverrideDiskEntry, error) {
	dir := DevOverrideDir(home)
	dirEntries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []DevOverrideDiskEntry
	for _, de := range dirEntries {
		data, readErr := readDevOverrideRecordFile(filepath.Join(dir, de.Name()))
		entries = append(entries, DevOverrideDiskEntry{File: de.Name(), Data: data, ReadErr: readErr})
	}
	return entries, nil
}

// WriteDevOverrideAtomic writes rec as DevOverrideFile(home, rec.Bin), through a temporary file in the
// same directory and a rename, so a launcher never reads a half-written record.
func WriteDevOverrideAtomic(home string, rec DevOverrideRecord) error {
	dir := DevOverrideDir(home)
	// The directory is private to the setup (0700). Lstat, not Stat: a symlink in its place is refused, never
	// written through.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if fi, err := os.Lstat(dir); err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, rec.Bin+devOverrideRecordSuffix+".tmp*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), DevOverrideFile(home, rec.Bin))
}

// RemoveDevOverride deletes bin's record under home. A missing record is not an error.
func RemoveDevOverride(home, bin string) error {
	err := os.Remove(DevOverrideFile(home, bin))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// CheckDevOverrideTarget validates a record's target as the host sees the launch: the target's own
// file information, and its resolved path, against the generated bin directory.
func CheckDevOverrideTarget(e *Env, target string) error {
	return checkDevOverrideTargetIn(e.GeneratedBinDir(), target)
}

func checkDevOverrideTargetIn(generatedBinDir, target string) error {
	resolved, resolveErr := filepath.EvalSymlinks(target)
	if resolveErr != nil {
		resolved = ""
	}
	info, statErr := os.Stat(target)
	return ValidateDevOverrideTarget(target, generatedBinDir, resolved, info, statErr)
}

// ResolveDevOverride answers the source launcher for bin, whose owner pack is owner, in e's home. See
// ResolveDevOverrideIn.
func ResolveDevOverride(e *Env, bin, owner string) (string, int, error) {
	return ResolveDevOverrideIn(e.Home, e.GeneratedBinDir(), bin, owner)
}

// ResolveDevOverrideIn answers the source launcher for bin, whose owner pack is owner, for the home
// home whose generated bin directory is generatedBinDir. It returns the target and DevOverrideResolveValid,
// or DevOverrideResolveAbsent when no record exists, or a stale or corrupt code with the reason. A record
// that names another owner, or a target inside the generated bin directory (directly or through a
// symlink), is corrupt; a target that no longer validates is stale.
func ResolveDevOverrideIn(home, generatedBinDir, bin, owner string) (string, int, error) {
	rec, err := ReadDevOverrideFile(home, bin)
	if errors.Is(err, fs.ErrNotExist) {
		return "", DevOverrideResolveAbsent, nil
	}
	if err != nil {
		return "", DevOverrideResolveCorrupt, err
	}
	if rec.OwnerPack != owner {
		return "", DevOverrideResolveCorrupt, fmt.Errorf("the record names owner pack %s, but %s builds %s now", rec.OwnerPack, owner, bin)
	}
	if devOverridePathWithin(rec.Target, generatedBinDir) {
		return "", DevOverrideResolveCorrupt, fmt.Errorf("target %s is inside %s", rec.Target, generatedBinDir)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(rec.Target); resolveErr == nil && devOverridePathWithin(resolved, generatedBinDir) {
		return "", DevOverrideResolveCorrupt, fmt.Errorf("target %s resolves to %s, inside %s", rec.Target, resolved, generatedBinDir)
	}
	if err := checkDevOverrideTargetIn(generatedBinDir, rec.Target); err != nil {
		return "", DevOverrideResolveStale, err
	}
	return rec.Target, DevOverrideResolveValid, nil
}

// ReconcileDevOverrides runs at boot, after the source launchers are written. eligible maps each bin
// a source launcher was written for this boot to its owner pack. It removes a record whose bin is no
// longer eligible or whose owner pack changed, but only when the record's bytes still match what was
// planned. A corrupt record is warned about and left in place for the user to clear.
func ReconcileDevOverrides(e *Env, eligible map[string]string) error {
	return reconcileDevOverrides(e, eligible, nil)
}

// reconcileDevOverrides is ReconcileDevOverrides with a seam: afterPlan, when set, runs between planning
// and the pruning re-read, so a test can replace a record in that window.
func reconcileDevOverrides(e *Env, eligible map[string]string, afterPlan func()) error {
	entries, err := ReadDevOverrideEntries(e.Home)
	if err != nil {
		return err
	}
	plan := PlanDevOverrideReconcile(entries, eligible)
	for _, k := range plan.Keep {
		e.warn(fmt.Sprintf("Note: dev override for %s is set to %s (pack %s); run 'yolo programs override clear %s' to remove it.", k.Bin, k.Target, k.OwnerPack, k.Bin))
	}
	for _, c := range plan.Corrupt {
		bin := strings.TrimSuffix(c.File, devOverrideRecordSuffix)
		e.warn(fmt.Sprintf("Warning: dev override %s is corrupt (%v); it was left in place. Run 'yolo programs override clear %s' to remove it.", c.File, c.Err, bin))
	}
	if afterPlan != nil {
		afterPlan()
	}
	for _, p := range plan.Prune {
		path := DevOverrideFile(e.Home, p.Bin)
		planned := entryData(entries, p.Bin+devOverrideRecordSuffix)
		current, readErr := readDevOverrideRecordFile(path)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		if readErr != nil || !bytes.Equal(current, planned) {
			e.warn(fmt.Sprintf("Warning: dev override %s changed while yolo reconciled it, so it was left in place.", p.Bin))
			continue
		}
		if err := RemoveDevOverride(e.Home, p.Bin); err != nil {
			return err
		}
		e.warn(fmt.Sprintf("Note: dev override for %s was removed (%s); run 'yolo programs override set %s <path>' to set it again.", p.Bin, p.Reason, p.Bin))
	}
	return nil
}

// entryData is the bytes ReadDevOverrideEntries read for file, or nil when there is none.
func entryData(entries []DevOverrideDiskEntry, file string) []byte {
	for _, entry := range entries {
		if entry.File == file {
			return entry.Data
		}
	}
	return nil
}
