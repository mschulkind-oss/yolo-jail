package prune

import (
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
)

// PruneHostFloor reclaims what an interrupted install left in the HOST AGENT FLOOR
// (paths.HostFloorDir, docs/reference/host-agent-environment.md): an install directory with no
// completion marker, and a Node download or unpack scratch tree, each only when no process holds
// the lock that would be writing it. Returns (bytesRemoved, itemsRemoved); apply=false reports
// without touching disk.
//
// THAT IS ITS WHOLE REACH, by design. A provisioned entry is never this sweep's: removing the
// agent a selected pack delivers is the job of `yolo host apply --assert`, the act that sees the
// selection (hostfloor.Floor.Reconcile), and a superseded version is bounded by the install that
// supersedes it (the current and the previous are kept). So the floor is self-bounded except for
// the one leftover nothing else revisits: a SIGKILLed install.
//
// Lock-gated rather than age-gated: the floor's installs hold a per-program flock, which the
// kernel releases when the installer dies, so "no holder" is a fact rather than a guess about how
// long an install takes.
func PruneHostFloor(dir string, apply bool) (bytesRemoved int64, itemsRemoved int) {
	return (&hostfloor.Floor{Dir: dir}).Sweep(apply)
}

// PruneHostFloorRetained reports and (when apply is true) deletes retained older host-floor
// program versions — complete install directories no record currently serves
// (hostfloor.Floor.RetainedVersions / RemoveRetainedVersions). Returns
// (bytesRemoved, itemsRemoved, names, err); apply=false reports without touching disk.
//
// Callers must warn that a running host session may still read these bytes: host sessions have
// no process-to-version liveness record, so deleting a retained version while a session is
// reading it can break that session.
func PruneHostFloorRetained(dir string, apply bool) (bytesRemoved int64, itemsRemoved int, names []string, err error) {
	f := &hostfloor.Floor{Dir: dir}
	var retained []hostfloor.RetainedVersion
	for _, v := range f.RetainedVersions() {
		if busy, _ := hostlease.Busy(v.Path); !busy { // a leased version is in use: never listed
			retained = append(retained, v)
		}
	}
	if len(retained) == 0 {
		return 0, 0, nil, nil
	}
	bytesByPath := make(map[string]int64, len(retained))
	for _, v := range retained {
		bytesByPath[v.Path] = dirSizeBytes(v.Path)
	}
	if !apply {
		for _, v := range retained {
			bytesRemoved += bytesByPath[v.Path]
			names = append(names, v.Bin+"/"+filepath.Base(v.Path))
		}
		return bytesRemoved, len(retained), names, nil
	}
	removed, rerr := f.RemoveRetainedVersions()
	for _, v := range removed {
		bytesRemoved += bytesByPath[v.Path]
		names = append(names, v.Bin+"/"+filepath.Base(v.Path))
	}
	return bytesRemoved, len(removed), names, rerr
}

// PruneHostFloorLeased is the AUTOMATIC, lease-gated reclaim of superseded host-floor program
// versions (BGC-D2), the sibling of PruneHostFloorRetained (the explicit cleanup that removes
// legacy pre-lease versions too). It keeps the served version, the HostSnapshotKeep-1 newest
// superseded ones, any version a host session holds a lease on, and every pre-lease directory
// (hostfloor.Floor.ReclaimSuperseded). An unreadable record declines with its error and removes
// nothing. apply=false reports without touching disk.
func PruneHostFloorLeased(dir string, apply bool) (bytesRemoved int64, itemsRemoved int, names []string, err error) {
	f := &hostfloor.Floor{Dir: dir}
	cands, err := f.ReclaimSuperseded(HostSnapshotKeep-1, false)
	if err != nil || len(cands) == 0 {
		return 0, 0, nil, err
	}
	sizes := make(map[string]int64, len(cands))
	for _, v := range cands {
		sizes[v.Path] = dirSizeBytes(v.Path)
	}
	removed := cands
	if apply {
		removed, err = f.ReclaimSuperseded(HostSnapshotKeep-1, true)
	}
	for _, v := range removed {
		bytesRemoved += sizes[v.Path]
		names = append(names, v.Bin+"/"+filepath.Base(v.Path))
	}
	return bytesRemoved, len(removed), names, err
}
