package run

import (
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// resolveSelectedSkillPayloads resolves the packs' sourced skills. prior is the read pass's
// result for this invocation, which a write may reuse per group (packsrc.SkillResolveOptions.Prior).
func (o *Options) resolveSelectedSkillPayloads(packs []*packload.Pack, write bool, prior []packsrc.SkillPayloadResult) []packsrc.SkillPayloadResult {
	opts := packsrc.SkillResolveOptions{LockPath: packsrc.SkillsLockPath(paths.UserConfigPath()), Force: o.Update, Prior: prior}
	if o.skillPayloadResolver != nil {
		return o.skillPayloadResolver(packs, launchStore(), opts, write)
	}
	return packload.ResolveSelectedSkillPayloads(packs, launchStore(), opts, write)
}

func skillPayloadReadingRoot(cname, rt, hostRoot string) string {
	switch rt {
	case "container":
		return acPackRootInJail
	case "macos-user":
		return macosuser.StagedPackTreeRoot(cname, hostRoot, "")
	default:
		return paths.ContextPacksDir
	}
}

// Called only after the final attach decision and fresh config approval. Earlier
// staging is a validating reader and cannot advance a Git skill pair or stamp.
func (o *Options) prepareFreshSkillPayloads(cname, rt string, staged stagedPacks) bool {
	sp := o.Perf.Span("launch.prepare_fresh_skills")
	defer sp.End()
	hasRows := false
	for _, p := range staged.packs {
		hasRows = hasRows || len(p.SourcedSkillRows()) > 0
	}
	if !hasRows {
		return true
	}
	resolveSp := o.Perf.Span("launch.prepare_fresh_skills.resolve")
	results := o.resolveSelectedSkillPayloads(staged.packs, true, staged.skillRead)
	resolveSp.End()
	for _, result := range results {
		if result.Warning != "" {
			o.pr(o.Stderr).printf("[yellow]%s[/yellow]", result.Warning)
		}
		if result.State != packsrc.SkillReady {
			o.pr(o.Stderr).printf("Refusing fresh launch: %s", result.Diagnostic(packload.SkillPayloadRowLabels(staged.packs, result)))
			return false
		}
	}
	stageSp := o.Perf.Span("launch.prepare_fresh_skills.stage")
	err := packload.StageSkillPayloads(staged.packs, staged.root, skillPayloadReadingRoot(cname, rt, staged.root))
	stageSp.End()
	if err != nil {
		o.pr(o.Stderr).printf("Refusing fresh launch: %s — correct the sourced skill or pin a usable full commit", err)
		return false
	}
	recordSp := o.Perf.Span("launch.prepare_fresh_skills.write_record")
	err = packload.WritePackTreeRecordForWorkspace(staged.root, staged.packs, o.Workspace)
	recordSp.End()
	if err != nil {
		o.pr(o.Stderr).printf("Cannot record skill payloads: %s — retry a fresh launch", err)
		return false
	}
	packload.MapSkillPayloadTargets(staged.packs, skillPayloadReadingRoot(cname, rt, staged.root))
	adoptPackRecords(staged.packs)
	hostskills.PrintSourcedSkillLaunch(o.pr(o.Stderr).rt, staged.packs)
	return true
}
