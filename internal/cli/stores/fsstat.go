package stores

import (
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// FSObservation is one mounted filesystem's headroom reading: its free and total bytes as statfs
// reports them, and the device that identifies it. Known is false when statfs could not answer,
// which reads as unknown headroom, never as zero bytes free.
type FSObservation struct {
	Path      string
	DeviceID  uint64
	Available int64
	Capacity  int64
	Known     bool
}

// StatFilesystem combines one free-space reading with one device number into an observation. It
// is pure: the two effectful answers are passed in, so the caller (sb4's planner) never touches
// the disk to build one.
func StatFilesystem(path string, free storegc.FreeSpace, device uint64) FSObservation {
	if !free.Known {
		return FSObservation{Path: path, DeviceID: device}
	}
	return FSObservation{Path: path, DeviceID: device, Available: free.Available, Capacity: free.Capacity, Known: true}
}

// FilesystemHeadroom is one deduplicated filesystem's headroom in yolo.stores/1 (SB-D9).
type FilesystemHeadroom struct {
	Path           string `json:"path"`
	DeviceID       uint64 `json:"device_id"`
	Sizing         string `json:"sizing"` // "measured" or "unknown"
	AvailableBytes int64  `json:"available_bytes"`
	CapacityBytes  int64  `json:"capacity_bytes"`
	FloorBytes     int64  `json:"floor_bytes"`
	LowHeadroom    bool   `json:"low_headroom"`
}

// headroomRoots are the paths whose filesystems `yolo stores` reports on: the state dir, the
// shared cache, the configured mise store, and each host-aliased cache's own path (the
// hostcas rows). An alias row with no resolved host source carries placeholder text in Path
// instead of a directory, so only absolute alias paths are probed. Deduplication by device
// happens in probeHeadroom.
func headroomRoots(o Options, rep Report) []string {
	roots := []string{o.GlobalStorage(), o.GlobalCache(), o.MiseStore()}
	for _, s := range rep.Stores {
		if s.Section == SectionAlias && filepath.IsAbs(s.Path) {
			roots = append(roots, s.Path)
		}
	}
	return roots
}

// probeHeadroom reads each distinct filesystem once and says whether it is under its floor. The
// floor is [stores].headroom_floor when the user set one, else the capture store's own pressure
// threshold for that capacity (storegc.DefaultPolicy, SB-D8). A nil FreeSpace seam reads every
// filesystem as unknown.
func probeHeadroom(o Options, rep Report) ([]FilesystemHeadroom, bool) {
	var out []FilesystemHeadroom
	seenDevice := map[uint64]bool{}
	low := false
	for _, root := range headroomRoots(o, rep) {
		if root == "" {
			continue
		}
		dev := o.DeviceID(root)
		if dev != 0 {
			if seenDevice[dev] {
				continue
			}
			seenDevice[dev] = true
		}
		var free storegc.FreeSpace
		if o.FreeSpace != nil {
			free = o.FreeSpace(root)
		}
		obs := StatFilesystem(root, free, dev)
		h := FilesystemHeadroom{Path: obs.Path, DeviceID: obs.DeviceID, Sizing: "unknown"}
		if obs.Known {
			h.Sizing = "measured"
			h.AvailableBytes = obs.Available
			h.CapacityBytes = obs.Capacity
			h.FloorBytes = storegc.DefaultPolicy().FreeThreshold(obs.Capacity)
			if o.StoresConfig.HeadroomFloorSet {
				h.FloorBytes = o.StoresConfig.HeadroomFloor
			}
			h.LowHeadroom = obs.Available < h.FloorBytes
			low = low || h.LowHeadroom
		}
		out = append(out, h)
	}
	return out, low
}
