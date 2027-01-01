package config

// packstageplan.go is the PORTABLE STAGING PLAN of one resolved pack: what a DECLARATION-mode
// resolution already learned, kept so a launch that later needs the pack on disk copies the files
// that resolution listed. It resolves no address, parses no manifest, checks no filter and walks no
// source directory a second time.
//
// A plan never stands for content that moved underneath it. An embedded pack and a fetched commit
// are immutable, so their plan always holds. Any other source (a file:// pack, a delivered tree) is
// one the user edits in place, so its list carries the identity of everything the resolution read
// (packstage.Spec.Identify), and Materialize refuses with packstage.ErrPlanStale once any differs.

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

// StagePlan is one pack's staging, decided by a DECLARATION-mode ResolvePack.
type StagePlan struct {
	request StageRequest
	pack    packload.Pack
}

// Request is the copy this plan makes into dest, as ResolvePackSpec.Stage would be handed it.
func (p *StagePlan) Request(dest string) StageRequest {
	req := p.request
	req.Spec.Dest = dest
	return req
}

// Materialize copies the planned files into dest through stage (nil is StageRequest.Copy) and
// returns the pack as STAGE mode would have loaded it from there. On any error dest holds nothing
// the caller may use.
func (p *StagePlan) Materialize(dest string, stage func(StageRequest) (*packstage.Result, error)) (*packload.Pack, error) {
	if stage == nil {
		stage = StageRequest.Copy
	}
	req := p.Request(dest)
	if _, err := stage(req); err != nil {
		return nil, err
	}
	return p.pack.AtStagedRoot(dest, req.Spec.Root), nil
}

// newStagePlan is the plan for pack, whose files checked lists. A nil checked is an embedded pack
// read in place, whose list is the binary's own. Nil when the staged copy could declare something
// else: the home/ files a pack delivers are found by walking it, and one inside a tree staging
// leaves out (a node_modules) is in place and not in the copy.
func newStagePlan(req StageRequest, pack *packload.Pack, checked *packstage.Result) *StagePlan {
	if checked == nil {
		req.files = func(dest string) (*packstage.Result, error) { return stageEmbedded(req, dest) }
		return &StagePlan{request: req, pack: *pack}
	}
	files := checked.Plan()
	if files == nil {
		return nil // nothing says where the files are read from
	}
	if pack.Decl != nil {
		for _, c := range pack.Decl.Contributes {
			if c.Kind != packdecl.KindFiles || !strings.HasPrefix(c.From, "home/") {
				continue
			}
			from := filepath.ToSlash(filepath.Clean(c.From))
			if !slices.ContainsFunc(checked.Staged, func(rel string) bool {
				return rel == from || strings.HasPrefix(rel, from+"/")
			}) {
				return nil
			}
		}
	}
	req.files = files.Stage
	return &StagePlan{request: req, pack: *pack}
}

// stageEmbedded copies an unfiltered embedded pack from its materialization, whose files the
// binary's own listing names.
func stageEmbedded(req StageRequest, dest string) (*packstage.Result, error) {
	name := req.Entry.EmbeddedName
	if name == "" {
		name = req.Entry.Name
	}
	source, err := fs.Sub(packload.EmbeddedFS(), name)
	if err != nil {
		return nil, err
	}
	listed, err := packstage.CheckEmbedded(source, nil, nil)
	if err != nil {
		return nil, err
	}
	return packstage.PlanOf(req.Spec.Root, listed).Stage(dest)
}
