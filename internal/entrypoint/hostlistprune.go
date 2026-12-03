package entrypoint

// hostlistprune.go withdraws the `config-list` ENTRIES yolo inserted for a pack that has been
// dropped from config — PK-D2 in docs/reference/pack-system.md, the list-shaped twin of
// PruneHostOverlayKeys (ruling R3, pack drop).
//
// THE INSERT RECORD IS THE AUTHORITY (agentcfg.ListInsertRecord, <provenance dir>/<agent>-<name>
// .list-record.json): an inserted entry leaves no mark in the file, and a list path is never a
// whole key yolo owns, so only the record can say which entries are yolo's. An entry the user
// added themselves is never in it and is never touched.
//
// The surface's OWNER decides eligibility. While the owner is still configured, the ordinary
// render reconciles its lists on the next apply (agentcfg.ReconcileInsertedList removes an entry
// no longer contributed), so this pass skips such a surface. Only once the owner has left `packs`
// does nothing re-render the file, and the entries stay in it — pi keeps loading the dropped
// package. Non-shipped dropped owners are out of reach, as for `--revert`: candidates is the
// resolved ∪ shipped set, and only it can say where the file is.
//
// The same conservatisms as PruneHostOverlayKeys: a nil active set is refused, an unreadable
// file yields nothing, and observe writes nothing.

import (
	"fmt"
	"os"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// HostListOrphan is one config-list entry yolo inserted into a host surface whose owning pack is
// no longer configured.
type HostListOrphan struct {
	// Surface is the identity the entry lives in, "agent/name".
	Surface string
	// Path is the resolved real-home file.
	Path string
	// Pointer is the JSON pointer of the list holding the entry.
	Pointer string
	// Entry is the entry, on one line.
	Entry string
	// Pack is the surface's owning pack, no longer in `packs`.
	Pack string
	// Action is "removed" or "would remove" (observe posture).
	Action string
}

// PruneHostListEntries removes the inserted config-list entries of every surface whose owning
// pack has left `active`, and returns one entry per withdrawn list entry, grouped by surface in
// walk order. Arguments follow PruneHostOverlayKeys; observe reports and writes nothing.
//
// On a write the file keeps its other content and comments (encodeSurfaceObject), a top-level
// key only the list step created is deleted once empty and leaves the provenance record, and the
// withdrawn entries leave the insert record, so a second run finds nothing.
func PruneHostListEntries(candidates []*packload.Pack, active map[string]bool, homeDir string,
	observe bool) ([]HostListOrphan, error) {
	if active == nil {
		return nil, fmt.Errorf("host config-list prune: refusing to prune with an " +
			"unknown active pack set")
	}
	e := &Env{Home: homeDir, Vars: map[string]string{}, hostTarget: true}

	var out []HostListOrphan
	for _, owned := range hostOwnedSurfaces(candidates, e.renderTarget().Profile()) {
		s := owned.surface
		if active[owned.owner] {
			continue
		}
		recs := readListRecord(e, s.Agent, s.Name)
		if len(recs) == 0 {
			continue
		}
		path := expandHomePath(e, s.Path)
		orig, obj, before, derr := readRMWSource(s, path)
		if derr != nil {
			continue // best-effort, as PruneHostOverlayKeys: the render loop reports it
		}
		var provenance map[string]string
		if recPath := prismProvenancePath(e, s.Agent, s.Name); recPath != "" {
			if data, err := os.ReadFile(recPath); err == nil {
				provenance = agentcfg.ParseProvenanceRecord(data)
			}
		}
		withdrawn, changed := withdrawListEntries(obj, recs, provenance)
		if len(withdrawn) == 0 {
			continue
		}
		id := s.Agent + "/" + s.Name
		action := "removed"
		if observe {
			action = "would remove"
		}
		for _, w := range withdrawn {
			out = append(out, HostListOrphan{Surface: id, Path: path, Pointer: w.Pointer,
				Entry: oneLineEntry(w.Entry), Pack: owned.owner, Action: action})
		}
		if observe || !changed {
			continue
		}
		text, eerr := encodeSurfaceObject(s, obj, orig, before)
		if eerr != nil {
			return out, fmt.Errorf("%s: %w", id, eerr)
		}
		if werr := writeInPlaceString(path, text); werr != nil {
			return out, fmt.Errorf("%s: %w", id, werr)
		}
		// A top-level key the list step created and this withdrawal deleted must stop being
		// attributed, as PruneHostOverlayKeys does for a removed key.
		if provenance != nil {
			dirty := false
			for k, layer := range provenance {
				if layer != agentcfg.LayerConfigList {
					continue
				}
				if _, present := obj.Get(k); !present {
					delete(provenance, k)
					dirty = true
				}
			}
			if dirty {
				writeProvenanceRecord(e, s.Agent, s.Name, provenance)
			}
		}
		// Clear the withdrawn entries from the insert record, so the next run has nothing to
		// prune.
		next := make(map[string]agentcfg.ListInsertRecord, len(recs))
		paths := make([]string, 0, len(recs))
		for p, r := range recs {
			paths = append(paths, p)
			var keep []any
			for _, ins := range r.Inserted {
				gone := false
				for _, w := range withdrawn {
					if w.Pointer == p && agentcfg.EntriesEqual(w.Entry, ins) {
						gone = true
						break
					}
				}
				if !gone {
					keep = append(keep, ins)
				}
			}
			r.Inserted = keep
			next[p] = r
		}
		sort.Strings(paths)
		writeListRecord(e, s, rmwListOutcome{paths: paths, record: next})
	}
	return out, nil
}
