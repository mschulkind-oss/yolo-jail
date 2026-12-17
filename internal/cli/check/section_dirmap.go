package check

import (
	"fmt"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// sectionAgentDirectories evaluates every selected pack's `directory` map at this notch — host
// or in-jail (docs/reference/agent-directory-map.md, Each verb, AM-D26) — and reports findings as WARN
// rows. It never changes the exit code (AM-D24), never opens files (P2), and never reads or
// writes the host seen record (Print-when-new).
func (o *Options) sectionAgentDirectories(r *reporter) {
	if !o.selectedPacksKnown || len(o.selectedPacks) == 0 {
		return
	}
	home := paths.Home()
	if home == "" {
		return
	}
	notch := dirmap.NotchHost
	hostMgmt := ""
	if o.inJail() {
		notch = dirmap.NotchJail
	} else {
		hostMgmt = string(config.HostManagementMode())
	}

	decls := dirmap.FromPacks(o.selectedPacks, notch, hostMgmt)
	if len(decls.Roots) == 0 && len(decls.RootCollisions) == 0 && len(decls.OrphanAdditions) == 0 {
		return
	}

	envMap := relocationEnvMap(decls, o.selectedPacks, o.Getenv)
	yoloSet := yoloSetRelocationVars(o.selectedPacks, envMap, o.inJail())
	rep := dirmap.Evaluate(decls, dirmap.Options{
		Home:       home,
		Env:        envMap,
		YoloSetEnv: yoloSet,
	})

	r.sectionHeader("Agent directories")
	for _, col := range rep.RootCollisions {
		r.warn(
			fmt.Sprintf("~/%s is claimed by multiple packs (%s) — directory map skipped",
				col.Root, strings.Join(col.Packs, ", ")),
			"Keep one pack owning the root and have the other use `adds_to` instead of `at`",
		)
	}
	for _, orph := range rep.OrphanAdditions {
		r.note(fmt.Sprintf("pack %s adds directory entries to ~/%s, which has no selected owner", orph.Pack, orph.AddsTo))
	}
	for _, rr := range rep.Roots {
		if len(rr.Findings) == 0 {
			r.ok(dirmap.FormatRootHeader(rr))
			continue
		}
		r.dim(dirmap.FormatRootHeader(rr))
		var unexplainedStart, unexplainedOther []string
		for _, f := range rr.Findings {
			if f.Kind == dirmap.FindingUnexplained && !o.Verbose {
				if f.Executes {
					unexplainedStart = append(unexplainedStart, "~/"+f.HomeRel)
				} else {
					unexplainedOther = append(unexplainedOther, "~/"+f.HomeRel)
				}
				continue
			}
			r.warn(f.Message, dirmapFindingRemedy(rr.Pack, f))
		}
		totalUnexplained := len(unexplainedStart) + len(unexplainedOther)
		if totalUnexplained == 0 {
			continue
		}
		if totalUnexplained <= 3 {
			// Few findings: print each individually so small/unit-test cases stay exact.
			for _, f := range rr.Findings {
				if f.Kind == dirmap.FindingUnexplained {
					r.warn(f.Message, dirmapFindingRemedy(rr.Pack, f))
				}
			}
			continue
		}
		remedy := fmt.Sprintf("Run `yolo pack map %s` to inspect (or `yolo check --verbose` to list all), or declare them in your local pack (`~/.config/yolo-jail/local`)", rr.Pack)
		if len(unexplainedStart) > 0 {
			r.warn(fmt.Sprintf("%d unexplained entry/entries in %s run at every %s start: %s",
				len(unexplainedStart), rr.At, rr.Pack, compactPreviewList(unexplainedStart, 6)),
				remedy)
		}
		if len(unexplainedOther) > 0 {
			r.warn(fmt.Sprintf("%d other unexplained entry/entries in %s: %s",
				len(unexplainedOther), rr.At, compactPreviewList(unexplainedOther, 6)),
				remedy)
		}
	}
	r.blank()
}

func compactPreviewList(items []string, limit int) string {
	if len(items) <= limit {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, … (+%d more)", strings.Join(items[:limit], ", "), len(items)-limit)
}

func dirmapFindingRemedy(pack string, f dirmap.Finding) string {
	switch f.Kind {
	case dirmap.FindingDanglingLink:
		return fmt.Sprintf("Restore %s or remove the dangling symlink, then run `yolo pack map %s` to inspect", f.Target, pack)
	case dirmap.FindingWrongType:
		return fmt.Sprintf("Inspect ~/%s and run `yolo pack map %s` for its expected shape", f.HomeRel, pack)
	case dirmap.FindingShadow:
		return fmt.Sprintf("Remove or rename ~/%s if you want yolo's composed file to take effect, or run `yolo pack map %s`", f.HomeRel, pack)
	case dirmap.FindingRelocated:
		return fmt.Sprintf("Unset %s if you want %s to read yolo's literal path, or run `yolo pack map %s`", f.Variable, pack, pack)
	case dirmap.FindingUnexplained:
		return fmt.Sprintf("Run `yolo pack map %s` to inspect, or declare it in your local pack (`~/.config/yolo-jail/local`)", pack)
	case dirmap.FindingRetired:
		return fmt.Sprintf("Run `yolo pack map %s` for details; yolo deletes retired files on boot", pack)
	default:
		return fmt.Sprintf("Run `yolo pack map %s` to inspect", pack)
	}
}

func relocationEnvMap(decls dirmap.Decls, packs []*packload.Pack, getenv func(string) string) map[string]string {
	if getenv == nil {
		getenv = os.Getenv
	}
	out := map[string]string{}
	for _, r := range decls.Roots {
		for _, e := range r.Entries {
			for _, v := range e.RelocatedBy {
				if val := getenv(v); val != "" {
					out[v] = val
				}
			}
		}
	}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, sh := range p.Decl.SessionHomes() {
			if sh.Env != "" {
				if val := getenv(sh.Env); val != "" {
					out[sh.Env] = val
				}
			}
		}
	}
	return out
}

// yoloSetRelocationVars returns the set of relocation env vars that yolo's own in-jail
// session_homes mechanism sets (AM-D6, AM-D13), so in-jail `yolo check` treats them as
// derived roots rather than user relocation warnings.
func yoloSetRelocationVars(packs []*packload.Pack, env map[string]string, inJail bool) map[string]bool {
	if !inJail {
		return nil
	}
	out := map[string]bool{}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, sh := range p.Decl.SessionHomes() {
			if sh.Env != "" && env[sh.Env] != "" {
				out[sh.Env] = true
			}
		}
	}
	return out
}
