package run

// packstageplan.go is the launch's PACK STAGING PLAN: what resolveRunPacks decided about every
// selected pack, kept so that a launch which then needs a tree (materializeRunPacks) copies files
// and does nothing else. It re-reads no manifest, walks no `needs`/`via` closure and repeats no
// pre-flight, since all three were answered over these same declarations a moment ago.
//
// THE PLAN NEVER DELIVERS WHAT WAS NOT RESOLVED. A local pack is a directory its user edits, so its
// plan notices a file that changed in between (config.StagePlan). Then, and on any other failure, THAT
// PACK is staged from its entry and the selection is decided and checked again, since the edit may
// have changed what the pack needs or claims. Every other pack keeps the copy its plan made
// (readyPacks), so one edited pack costs one pack's staging.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// packResolution is how one pack was resolved, carried beside its digest meta.
type packResolution struct {
	entry config.PackEntry
	// plan copies the pack's files. nil for a pack only a full resolution can stage (a `local`
	// clone, a scoped projection), which is resolved again and must declare the same things.
	plan *config.StagePlan
	// decl is the pack's own declaration, before any fork is applied to it.
	decl *packdecl.Manifest
	// content is the digest of what a planless pack was resolved over, "" for any other.
	content string
	// digest is what the pack's read-only snapshot recorded, empty when it has none.
	digest packTreeDigestEntry
}

func (o *Options) newPackResolution(entry config.PackEntry, res config.ResolvedPack) *packResolution {
	r := &packResolution{entry: entry, plan: res.Plan, decl: res.Pack.Decl, content: resolvedContent(res.Pack)}
	if r.plan != nil {
		r.digest = o.snapshotDigest(r.plan.Request(""))
	}
	return r
}

// packStagePlan is a resolved selection in its one precedence order (config.PackSelection.Packs).
type packStagePlan struct {
	packs []*packResolution
	metas []packStageMeta
}

// newPackStagePlan is the plan for packs, as a selection returned them. nil when a pack cannot be
// told apart by its key, which leaves the caller the full staging.
func newPackStagePlan(packs []*packload.Pack, meta map[string]packStageMeta) *packStagePlan {
	plan := &packStagePlan{}
	seen := map[string]bool{}
	for _, p := range packs {
		if p == nil {
			return nil
		}
		key := packDiffKey(p)
		m, ok := meta[key]
		if !ok || m.resolved == nil || seen[key] {
			return nil
		}
		seen[key] = true
		plan.packs = append(plan.packs, m.resolved)
		plan.metas = append(plan.metas, m)
	}
	return plan
}

// readyPacks are packs already staged in this launch's tree, by the directory each is staged at.
type readyPacks map[string]readyPack

type readyPack struct {
	pack *packload.Pack
	meta packStageMeta
}

// discardUnselected removes the staged copies of packs the selection no longer holds: a tree holds
// the packs its launch selected and nothing else.
func (r readyPacks) discardUnselected(selected []*packload.Pack) error {
	keep := map[string]bool{}
	for _, p := range selected {
		keep[p.Root] = true
	}
	for dest := range r {
		if !keep[dest] {
			if err := os.RemoveAll(dest); err != nil {
				return err
			}
		}
	}
	return nil
}

// errPackChanged is a planless pack that no longer resolves to what the selection was checked over.
var errPackChanged = errors.New("the pack changed since it was resolved")

// stageFromPlan fills tree from plan and returns what stagePacksIntoWithMeta would have. On an error
// the selection has to be decided again, over the packs it did stage, returned as ready.
func (o *Options) stageFromPlan(tree string, plan *packStagePlan) ([]*packload.Pack, []jailcontent.PackBriefing, map[string]packStageMeta, readyPacks, error) {
	official := filepath.Join(tree, officialStagingDir)
	staged := make([]readyPack, len(plan.packs))
	errs := make([]error, len(plan.packs))
	var wg sync.WaitGroup
	for i, r := range plan.packs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dest := stageEntryDest(tree, official, r.entry)
			if r.plan == nil {
				p, m, _, err := o.stagePackEntryCollectWithMeta(r.entry, dest)
				if err != nil {
					errs[i] = err
					return
				}
				staged[i] = readyPack{p, m}
				if resolvedContent(p) != r.content || !reflect.DeepEqual(p.Decl, r.decl) {
					errs[i] = errPackChanged
				}
				return
			}
			p, err := r.plan.Materialize(dest, o.snapshotStage)
			if err != nil {
				// No partial copy is left behind: the selection made again may not hold this pack.
				errs[i] = errors.Join(err, os.RemoveAll(dest))
				return
			}
			p.WorkspaceFile = r.entry.WorkspaceFile
			if r.digest.ContentDigest != "" {
				// The snapshot's digest is this pack's whichever way its files arrived, so a copy
				// made because a link failed is not hashed either.
				snapshotDigests.LoadOrStore(dest, r.digest)
			}
			staged[i] = readyPack{p, plan.metas[i]}
		}()
	}
	wg.Wait()
	ready := readyPacks{}
	meta := make(map[string]packStageMeta, len(staged))
	packs := make([]*packload.Pack, 0, len(staged))
	for _, s := range staged {
		if s.pack != nil {
			ready[s.pack.Root] = s
			meta[packDiffKey(s.pack)] = s.meta
			packs = append(packs, s.pack)
		}
	}
	for i, err := range errs {
		if err != nil {
			return nil, nil, nil, ready, fmt.Errorf("pack %s: %w", plan.packs[i].entry.Name, err)
		}
	}
	// The forks again, because a forked program names its fork pack's root, now in this tree.
	loaded, err := packload.ApplyForks(packs)
	if err != nil {
		return nil, nil, nil, ready, err
	}
	skills, briefings := o.collectPackContent(loaded, true)
	publishStagedPacks(loaded, skills)
	return loaded, briefings, meta, ready, nil
}

// resolvedContent is the content digest p's own resolution took: a scoped pack's projection, or a
// `local` clone's working tree. "" for a pack that took none.
func resolvedContent(p *packload.Pack) string {
	if p.Projection != nil {
		return p.Projection.Digest
	}
	return p.WorkingTreeDigest
}
