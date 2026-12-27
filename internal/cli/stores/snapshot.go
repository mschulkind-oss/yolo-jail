package stores

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SnapshotSchema names the latest-inventory companion file (SB-D4).
const SnapshotSchema = "yolo.stores.snapshot/1"

// snapshotFile is the companion file's name, beside the per-store .samples ledgers.
const snapshotFile = "latest.json"

// Snapshot is the compact record of the most recent yolo stores inventory: enough for the
// housekeeping slot to rank stores by filesystem without walking them again (sb4). The sample
// ledger carries only (time, sizing, bytes, count), so path, device, owner and aggregate status
// live here.
type Snapshot struct {
	Schema     string          `json:"schema"`
	MeasuredAt time.Time       `json:"measured_at"`
	Entries    []SnapshotEntry `json:"entries"`
}

// SnapshotEntry is one inventoried store as the last run measured it. DeviceID is 0 when the
// store is virtual or unreadable, and Aggregate rows (state.cache) are kept so a reader can skip
// them without double-counting.
type SnapshotEntry struct {
	Key            string    `json:"key"`
	Name           string    `json:"name"`
	Section        string    `json:"section"`
	Path           string    `json:"path"`
	DeviceID       uint64    `json:"device_id"`
	Aggregate      bool      `json:"aggregate"`
	Sizing         Sizing    `json:"sizing"`
	Bytes          int64     `json:"bytes"`
	MeasuredAt     time.Time `json:"measured_at"`
	Owner          string    `json:"owner"`
	ReclaimCommand string    `json:"reclaim_command,omitempty"`
}

// SnapshotPath is where the snapshot lives: <state>/stores/latest.json, beside the ledgers.
func SnapshotPath(samplesDir string) string {
	return filepath.Join(samplesDir, snapshotFile)
}

// BuildSnapshot turns one report into its snapshot. deviceOf is injected so the pure shaping
// stays free of the disk.
func BuildSnapshot(rep Report, deviceOf func(path string) uint64) Snapshot {
	snap := Snapshot{Schema: SnapshotSchema, MeasuredAt: rep.GeneratedAt}
	for _, s := range rep.Stores {
		var dev uint64
		if filepath.IsAbs(s.Path) {
			dev = deviceOf(s.Path)
		}
		snap.Entries = append(snap.Entries, SnapshotEntry{
			Key: s.Key, Name: s.Name, Section: s.Section, Path: s.Path, DeviceID: dev,
			Aggregate: s.Aggregate, Sizing: s.Sizing, Bytes: s.Bytes, MeasuredAt: rep.GeneratedAt,
			Owner: s.Owner, ReclaimCommand: s.ReclaimCommand,
		})
	}
	return snap
}

// WriteSnapshot replaces path atomically: the JSON goes to a temp file beside it, which is then
// renamed over the old one, so a concurrent reader sees the old snapshot or the new one, never a
// torn file. The temp file is removed on any failure.
func WriteSnapshot(path string, snap Snapshot) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+snapshotFile+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// ReadSnapshot reads a snapshot written by WriteSnapshot. A file of another schema is refused,
// so a future version cannot be misread as this one.
func ReadSnapshot(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return Snapshot{}, err
	}
	if snap.Schema != SnapshotSchema {
		return Snapshot{}, fmt.Errorf("%s has schema %q, want %q", path, snap.Schema, SnapshotSchema)
	}
	return snap, nil
}
